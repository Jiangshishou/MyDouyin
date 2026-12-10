package readfrog

import (
	"context"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	schedulerBackwardBufferMs = 10_000
	maxLookAheadRate          = 4.0
	defaultSummaryWarmup      = 1200 * time.Millisecond
)

// EffectiveLookAheadMs scales the base look-ahead window by playback rate (clamped 1..4x).
func EffectiveLookAheadMs(baseMs int64, playbackRate float64) int64 {
	if baseMs <= 0 {
		baseMs = 60_000
	}
	rate := playbackRate
	if rate < 1.0 {
		rate = 1.0
	} else if rate > maxLookAheadRate {
		rate = maxLookAheadRate
	}
	return int64(math.Round(float64(baseMs) * rate))
}

type schedBatchState uint8

const (
	schedPending schedBatchState = iota
	schedInFlight
	schedDone
)

type schedBatch struct {
	startIdx int
	endIdx   int
	startMs  int64
	endMs    int64
	state    schedBatchState
}

// SubtitleScheduler translates video subtitle cues incrementally around the active playhead
// using a look-ahead window, seek-priority ordering, and a bounded concurrent rate-limited pool.
// Batches beyond the look-ahead window stay pending until the viewer seeks or plays closer to them.
type SubtitleScheduler struct {
	client         *Client
	opts           StreamOptions
	targetLang     string
	vctx           VideoContext
	cues           []RawCue
	cfg            SubtitleConfig
	onBatch        func(indices []int, translated []string)
	onError        func(error)
	SummaryWarmup  time.Duration
	OnSummaryReady func(summary string)

	mu         sync.Mutex
	batches    []schedBatch
	out        []string
	playheadMs int64
	rate       float64
	wakeCh     chan struct{}
	cancel     context.CancelFunc
	wg         sync.WaitGroup
	summaryMu  sync.Mutex
	summaryRan bool
}

// NewSubtitleScheduler builds a scheduler over cues, seeding any already-cached translations.
func NewSubtitleScheduler(
	client *Client,
	opts StreamOptions,
	targetLang string,
	vctx VideoContext,
	cues []RawCue,
	initialTranslations []string,
	cfg SubtitleConfig,
	onBatch func(indices []int, translated []string),
	onError func(error),
) *SubtitleScheduler {
	cfg = cfg.Normalized()
	if strings.TrimSpace(targetLang) == "" {
		targetLang = cfg.TargetLang
	}
	out := make([]string, len(cues))
	for i := range cues {
		if i < len(initialTranslations) && strings.TrimSpace(initialTranslations[i]) != "" {
			out[i] = initialTranslations[i]
		}
	}

	batches := buildSchedulerBatches(cues, out, cfg.BatchMaxItems, cfg.BatchMaxChars)
	return &SubtitleScheduler{
		client:     client,
		opts:       opts,
		targetLang: targetLang,
		vctx:       vctx,
		cues:       append([]RawCue(nil), cues...),
		cfg:        cfg,
		onBatch:    onBatch,
		onError:    onError,
		batches:    batches,
		out:        out,
		rate:       1.0,
		wakeCh:     make(chan struct{}, 1),
	}
}

func buildSchedulerBatches(cues []RawCue, initial []string, maxItems, maxChars int) []schedBatch {
	if maxItems <= 0 {
		maxItems = 4
	}
	if maxChars <= 0 {
		maxChars = 1000
	}
	adaptive := maxItems == 4 && maxChars == 1000 && len(cues) > 8
	sawFirstUncached := false

	var batches []schedBatch
	for i := 0; i < len(cues); {
		curMaxItems := maxItems
		curMaxChars := maxChars
		if adaptive && sawFirstUncached {
			curMaxItems = 12
			curMaxChars = 2400
		}
		allCached := true
		end := i
		chars := 0
		for end < len(cues) && end-i < curMaxItems {
			lineChars := utf8.RuneCountInString(cues[end].Text)
			if end > i && chars+lineChars > curMaxChars {
				break
			}
			chars += lineChars
			if strings.TrimSpace(cues[end].Text) != "" && (end >= len(initial) || strings.TrimSpace(initial[end]) == "") {
				allCached = false
			}
			end++
		}
		state := schedPending
		if allCached {
			state = schedDone
		} else {
			sawFirstUncached = true
		}
		startMs := cues[i].StartMs
		endMs := cues[end-1].EndMs
		if endMs < startMs {
			endMs = startMs
		}
		batches = append(batches, schedBatch{
			startIdx: i,
			endIdx:   end,
			startMs:  startMs,
			endMs:    endMs,
			state:    state,
		})
		i = end
	}
	return batches
}

// Start launches the concurrent look-ahead worker pool under ctx.
func (s *SubtitleScheduler) Start(ctx context.Context) {
	if s == nil || len(s.batches) == 0 {
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	s.mu.Lock()
	s.cancel = cancel
	s.mu.Unlock()

	workers := s.cfg.Concurrency
	if workers < 1 {
		workers = 1
	}
	if workers > len(s.batches) {
		workers = len(s.batches)
	}

	ratePerSec := s.cfg.RequestRate
	if ratePerSec <= 0 {
		ratePerSec = 15
	}
	burst := workers
	if ratePerSec < burst {
		burst = ratePerSec
	}
	if burst < 1 {
		burst = 1
	}
	minGap := time.Second / time.Duration(ratePerSec)
	var rateMu sync.Mutex
	var nextAllowed time.Time

	acquireRateSlot := func(c context.Context) error {
		rateMu.Lock()
		now := time.Now()
		minStart := now.Add(-time.Duration(burst-1) * minGap)
		if nextAllowed.Before(minStart) {
			nextAllowed = minStart
		}
		wait := time.Duration(0)
		if nextAllowed.After(now) {
			wait = nextAllowed.Sub(now)
		}
		nextAllowed = nextAllowed.Add(minGap)
		rateMu.Unlock()
		if wait <= 0 {
			return nil
		}
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-c.Done():
			return c.Err()
		case <-timer.C:
			return nil
		}
	}

	// Prepare context summary asynchronously with a short warmup window so slow summary calls
	// never stall first-screen translation; later arrival injects summary into subsequent batches.
	if s.cfg.ContextAware {
		s.mu.Lock()
		hasSummary := strings.TrimSpace(s.vctx.Summary) != ""
		s.mu.Unlock()
		if !hasSummary {
			sumDone := make(chan struct{})
			onReady := s.OnSummaryReady
			s.wg.Add(1)
			go func() {
				defer s.wg.Done()
				defer close(sumDone)
				if sum := s.ensureContextSummary(runCtx); sum != "" && onReady != nil && runCtx.Err() == nil {
					onReady(sum)
				}
			}()
			warmup := s.SummaryWarmup
			if warmup <= 0 {
				warmup = defaultSummaryWarmup
			}
			timer := time.NewTimer(warmup)
			select {
			case <-sumDone:
				timer.Stop()
			case <-timer.C:
			case <-runCtx.Done():
				timer.Stop()
				return
			}
		}
	}

	for w := 0; w < workers; w++ {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			for {
				if runCtx.Err() != nil {
					return
				}
				bIdx, ok := s.claimNextBatch()
				if !ok {
					select {
					case <-runCtx.Done():
						return
					case <-s.wakeCh:
						continue
					}
				}
				if err := acquireRateSlot(runCtx); err != nil {
					s.requeueBatch(bIdx)
					return
				}
				if err := s.runBatch(runCtx, bIdx); err != nil {
					if runCtx.Err() != nil {
						return
					}
					if isNonRetryableStreamErr(err) {
						if s.onError != nil {
							s.onError(err)
						}
						cancel()
						return
					}
					// Keep recoverable errors from killing the whole video unless fatal.
					if s.onError != nil {
						s.onError(err)
					}
				}
			}
		}()
	}
	s.signalWake()
}

// UpdatePlayhead advances the active playback window and prioritizes batches near atMs.
func (s *SubtitleScheduler) UpdatePlayhead(atMs int64, playbackRate float64) {
	if s == nil {
		return
	}
	if atMs < 0 {
		atMs = 0
	}
	if playbackRate <= 0 {
		playbackRate = 1.0
	}
	s.mu.Lock()
	s.playheadMs = atMs
	s.rate = playbackRate
	s.mu.Unlock()
	s.signalWake()
}

func (s *SubtitleScheduler) signalWake() {
	select {
	case s.wakeCh <- struct{}{}:
	default:
	}
}

func (s *SubtitleScheduler) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	cancel := s.cancel
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.wg.Wait()
}

func (s *SubtitleScheduler) PendingInWindow() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	winStart, winEnd := s.windowBoundsLocked()
	count := 0
	for _, b := range s.batches {
		if b.state == schedPending && b.endMs >= winStart && b.startMs <= winEnd {
			count++
		}
	}
	return count
}

func (s *SubtitleScheduler) windowBoundsLocked() (int64, int64) {
	winStart := s.playheadMs - schedulerBackwardBufferMs
	if winStart < 0 {
		winStart = 0
	}
	lookAheadMs := int64(s.cfg.LookAheadSec) * 1000
	if lookAheadMs <= 0 {
		lookAheadMs = 60_000
	}
	winEnd := s.playheadMs + EffectiveLookAheadMs(lookAheadMs, s.rate)
	return winStart, winEnd
}

func (s *SubtitleScheduler) claimNextBatch() (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	winStart, winEnd := s.windowBoundsLocked()
	type candidate struct {
		idx  int
		dist int64
	}
	var cands []candidate
	for i, b := range s.batches {
		if b.state != schedPending {
			continue
		}
		if b.endMs < winStart || b.startMs > winEnd {
			continue
		}
		var dist int64
		switch {
		case s.playheadMs >= b.startMs && s.playheadMs <= b.endMs:
			dist = 0
		case b.startMs > s.playheadMs:
			dist = b.startMs - s.playheadMs
		default:
			// Past lines inside back-buffer have lower priority than upcoming lines.
			dist = (s.playheadMs - b.endMs) + 1_000_000
		}
		cands = append(cands, candidate{idx: i, dist: dist})
	}
	if len(cands) == 0 {
		return -1, false
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].dist != cands[j].dist {
			return cands[i].dist < cands[j].dist
		}
		return cands[i].idx < cands[j].idx
	})
	picked := cands[0].idx
	s.batches[picked].state = schedInFlight
	return picked, true
}

func (s *SubtitleScheduler) requeueBatch(idx int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if idx >= 0 && idx < len(s.batches) && s.batches[idx].state == schedInFlight {
		s.batches[idx].state = schedPending
	}
}

func (s *SubtitleScheduler) ensureContextSummary(ctx context.Context) string {
	if !s.cfg.ContextAware {
		return ""
	}
	s.summaryMu.Lock()
	defer s.summaryMu.Unlock()
	s.mu.Lock()
	vctx := s.vctx
	s.mu.Unlock()
	if s.summaryRan || strings.TrimSpace(vctx.Summary) != "" {
		s.summaryRan = true
		return ""
	}
	s.summaryRan = true
	sumTimeout := time.Duration(s.cfg.RequestTimeoutSec) * time.Second
	if sumTimeout <= 0 {
		sumTimeout = 30 * time.Second
	}
	sctx, scancel := context.WithTimeout(ctx, sumTimeout)
	defer scancel()
	if sum, err := s.client.GenerateVideoSummary(sctx, s.opts, vctx, s.cues); err == nil {
		trimmed := strings.TrimSpace(sum)
		if trimmed != "" {
			s.mu.Lock()
			s.vctx.Summary = trimmed
			s.mu.Unlock()
			return trimmed
		}
	}
	return ""
}

func (s *SubtitleScheduler) runBatch(parent context.Context, bIdx int) error {
	s.mu.Lock()
	b := s.batches[bIdx]
	lines := make([]string, b.endIdx-b.startIdx)
	for i := b.startIdx; i < b.endIdx; i++ {
		lines[i-b.startIdx] = s.cues[i].Text
	}
	vctx := s.vctx
	s.mu.Unlock()

	timeout := time.Duration(s.cfg.RequestTimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()

	subCfg := s.cfg
	subCfg.ContextAware = false // summary already resolved once for the video
	subCfg.BatchMaxItems = len(lines)
	subCfg.BatchMaxChars = 1 << 20

	translated, err := s.client.TranslateVideoSubtitles(ctx, s.targetLang, s.opts, vctx, lines, subCfg, nil)
	if err != nil {
		if parent.Err() != nil {
			s.requeueBatch(bIdx)
			return parent.Err()
		}
		s.mu.Lock()
		s.batches[bIdx].state = schedDone
		s.mu.Unlock()
		return err
	}

	indices := make([]int, len(lines))
	s.mu.Lock()
	for i, tr := range translated {
		idx := b.startIdx + i
		indices[i] = idx
		s.out[idx] = tr
	}
	s.batches[bIdx].state = schedDone
	s.mu.Unlock()

	if s.onBatch != nil {
		cp := make([]string, len(translated))
		copy(cp, translated)
		s.onBatch(indices, cp)
	}
	return nil
}

// TranslationsSnapshot returns a copy of all currently translated strings.
func (s *SubtitleScheduler) TranslationsSnapshot() []string {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := make([]string, len(s.out))
	copy(cp, s.out)
	return cp
}
