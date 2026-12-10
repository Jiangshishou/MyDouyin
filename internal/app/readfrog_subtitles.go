package app

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/egoist/mygo/ui"

	"douyin/internal/bili"
	"douyin/internal/readfrog"
	"douyin/internal/tiktok"
	"douyin/internal/yt"
)

const (
	rfMaxSubCacheEntries = 32
	rfTranslateTimeout   = 3 * time.Minute
)

type rfYTSubtitleCache struct {
	cues []yt.SubtitleCue
}

type rfBiliSubtitleCache struct {
	cues  []bili.SubtitleCue
	trans []string
}

type rfTTSubtitleCache struct {
	raw   []tiktok.SubtitleCue
	trans []tiktok.SubtitleCue
}

type rfBilingualCue struct {
	StartMs    int64
	EndMs      int64
	Text       string
	Translated string
}

type rfSlotJob struct {
	gen    int
	cancel context.CancelFunc
	status string
}

var (
	rfTTMu        sync.Mutex
	rfTTJobs      = map[*slot]*rfSlotJob{}
	rfTTGen       int
	rfTTCache     = map[string][]rfTTSubtitleCache{}
	rfTestClients = map[*app]*readfrog.Client{}
)

func (a *app) rfSubClient() *readfrog.Client {
	rfTTMu.Lock()
	cl := rfTestClients[a]
	rfTTMu.Unlock()
	if cl != nil {
		return cl
	}
	return a.rfClient()
}

func rfIsChineseLang(lang string) bool {
	return isChineseSubtitleLang(lang)
}

func rfPrimaryLang(lang string) string {
	low := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(lang, "_", "-")))
	if low == "" {
		return ""
	}
	if i := strings.IndexByte(low, '-'); i >= 0 {
		low = low[:i]
	}
	switch low {
	case "cmn", "zho", "zh":
		return "zh"
	case "eng":
		return "en"
	case "jpn":
		return "ja"
	case "kor":
		return "ko"
	default:
		return low
	}
}

func rfLangMatchesTarget(trackLang, targetLang string) bool {
	t := strings.TrimSpace(targetLang)
	if t == "" {
		t = "zh-CN"
	}
	tPrim := rfPrimaryLang(t)
	sPrim := rfPrimaryLang(trackLang)
	if sPrim == "" || tPrim == "" {
		return false
	}
	return sPrim == tPrim
}

func rfTextMostlyTarget(text, targetLang string) bool {
	lang := strings.ToLower(strings.TrimSpace(targetLang))
	if lang == "" || strings.HasPrefix(lang, "zh") {
		var letters, han int
		for _, r := range text {
			if unicode.IsLetter(r) {
				letters++
				if unicode.In(r, unicode.Han) {
					han++
				} else if unicode.In(r, unicode.Hiragana, unicode.Katakana) {
					return false
				}
			}
		}
		return letters > 0 && han*2 > letters
	}
	return false
}

func rfPutYTCache(cache *map[string][]rfYTSubtitleCache, key string, cues []yt.SubtitleCue) {
	if *cache == nil {
		*cache = make(map[string][]rfYTSubtitleCache)
	}
	if len(*cache) >= rfMaxSubCacheEntries {
		for k := range *cache {
			delete(*cache, k)
			break
		}
	}
	cp := make([]yt.SubtitleCue, len(cues))
	copy(cp, cues)
	(*cache)[key] = []rfYTSubtitleCache{{cues: cp}}
}

func rfPutBiliCache(cache *map[string][]rfBiliSubtitleCache, key string, cues []bili.SubtitleCue, trans []string) {
	if *cache == nil {
		*cache = make(map[string][]rfBiliSubtitleCache)
	}
	if len(*cache) >= rfMaxSubCacheEntries {
		for k := range *cache {
			delete(*cache, k)
			break
		}
	}
	cpCues := make([]bili.SubtitleCue, len(cues))
	copy(cpCues, cues)
	cpTrans := make([]string, len(trans))
	copy(cpTrans, trans)
	(*cache)[key] = []rfBiliSubtitleCache{{cues: cpCues, trans: cpTrans}}
}

func rfGetTTCache(a *app, key string) ([]tiktok.SubtitleCue, []tiktok.SubtitleCue, bool) {
	fullKey := fmt.Sprintf("%p:%s", a, key)
	rfTTMu.Lock()
	defer rfTTMu.Unlock()
	cached, ok := rfTTCache[fullKey]
	if !ok || len(cached) == 0 {
		return nil, nil, false
	}
	raw := append([]tiktok.SubtitleCue(nil), cached[0].raw...)
	trans := append([]tiktok.SubtitleCue(nil), cached[0].trans...)
	return raw, trans, true
}

func rfPutTTCache(a *app, key string, raw, trans []tiktok.SubtitleCue) {
	fullKey := fmt.Sprintf("%p:%s", a, key)
	rfTTMu.Lock()
	defer rfTTMu.Unlock()
	if len(rfTTCache) >= rfMaxSubCacheEntries {
		for k := range rfTTCache {
			delete(rfTTCache, k)
			break
		}
	}
	rfTTCache[fullKey] = []rfTTSubtitleCache{{
		raw:   append([]tiktok.SubtitleCue(nil), raw...),
		trans: append([]tiktok.SubtitleCue(nil), trans...),
	}}
}

func rfStartTTJob(s *slot, cancel context.CancelFunc, status string) int {
	rfTTMu.Lock()
	defer rfTTMu.Unlock()
	if prev := rfTTJobs[s]; prev != nil && prev.cancel != nil {
		prev.cancel()
	}
	rfTTGen++
	gen := rfTTGen
	rfTTJobs[s] = &rfSlotJob{gen: gen, cancel: cancel, status: status}
	return gen
}

func rfSetTTStatus(s *slot, gen int, status string) {
	rfTTMu.Lock()
	defer rfTTMu.Unlock()
	if job := rfTTJobs[s]; job != nil && job.gen == gen {
		job.status = status
	}
}

func rfTTJobCurrent(s *slot, gen int) bool {
	rfTTMu.Lock()
	defer rfTTMu.Unlock()
	job := rfTTJobs[s]
	return job != nil && job.gen == gen
}

func rfFinishTTJob(s *slot, gen int) {
	rfTTMu.Lock()
	defer rfTTMu.Unlock()
	if job := rfTTJobs[s]; job != nil && job.gen == gen {
		delete(rfTTJobs, s)
	}
}

func rfGetTTStatus(s *slot) string {
	if s == nil {
		return ""
	}
	rfTTMu.Lock()
	defer rfTTMu.Unlock()
	if job := rfTTJobs[s]; job != nil {
		return job.status
	}
	return ""
}

func (a *app) rfStopTTSession(s *slot) {
	if s == nil {
		return
	}
	rfTTMu.Lock()
	if job := rfTTJobs[s]; job != nil {
		if job.cancel != nil {
			job.cancel()
		}
		delete(rfTTJobs, s)
	}
	rfTTMu.Unlock()
	s.subTranslating = false
}

func ytVideoContext(yp *ytPlayer, trackLang string) readfrog.VideoContext {
	if yp == nil {
		return readfrog.VideoContext{Lang: strings.TrimSpace(trackLang)}
	}
	return readfrog.VideoContext{
		Title:       ytFirstNonEmpty(yp.detail.Title, yp.video.Title),
		Description: ytFirstNonEmpty(yp.detail.FullDescription, yp.video.Description),
		Lang:        strings.TrimSpace(trackLang),
	}
}

func biliVideoContext(bp *biliPlayer, trackLang string) readfrog.VideoContext {
	if bp == nil {
		return readfrog.VideoContext{Lang: strings.TrimSpace(trackLang)}
	}
	title := biliFirstNonEmpty(bp.detail.Title, bp.video.Title)
	if bp.pgc != nil {
		ep, _ := bp.currentPGCEpisode()
		epTitle := biliFirstNonEmpty(ep.LongTitle, ep.Title)
		switch {
		case bp.pgc.Title != "" && epTitle != "":
			title = bp.pgc.Title + " - " + epTitle
		case bp.pgc.Title != "":
			title = biliFirstNonEmpty(title, bp.pgc.Title)
		}
	} else if part, ok := bp.currentPart(); ok && len(bp.detail.Pages) > 1 && part.Part != "" {
		title = title + " - " + part.Part
	}
	desc := biliFirstNonEmpty(bp.detail.Desc, bp.video.Desc)
	if desc == "" && bp.pgc != nil {
		desc = bp.pgc.Evaluate
	}
	return readfrog.VideoContext{
		Title:       title,
		Description: desc,
		Lang:        strings.TrimSpace(trackLang),
	}
}

func ttVideoContext(s *slot, trackLang string) readfrog.VideoContext {
	if s == nil {
		return readfrog.VideoContext{Lang: strings.TrimSpace(trackLang)}
	}
	desc := strings.TrimSpace(s.v.Desc)
	title := desc
	if mix := strings.TrimSpace(s.v.Mix.Name); mix != "" {
		if title != "" {
			title = mix + " - " + title
		} else {
			title = mix
		}
	}
	return readfrog.VideoContext{
		Title:       title,
		Description: desc,
		Lang:        strings.TrimSpace(trackLang),
	}
}

func (a *app) rfTranslateRawCues(
	ctx context.Context,
	cues []readfrog.RawCue,
	vctx readfrog.VideoContext,
	targetLang string,
	onStatus func(string),
	onProgress func([]rfBilingualCue),
) ([]rfBilingualCue, error) {
	if len(cues) == 0 {
		return nil, nil
	}
	toBilingual := func(in []readfrog.RawCue) []rfBilingualCue {
		out := make([]rfBilingualCue, len(in))
		for i, c := range in {
			out[i] = rfBilingualCue{
				StartMs: c.StartMs,
				EndMs:   c.EndMs,
				Text:    strings.TrimSpace(c.Text),
			}
		}
		return out
	}
	if !a.rfLoggedIn() {
		return toBilingual(cues), nil
	}

	cfg := a.rfConfig()
	targetLang = strings.TrimSpace(targetLang)
	if targetLang == "" {
		targetLang = cfg.TargetLang
	}
	opts := a.rfStreamOptions()
	cl := a.rfSubClient()

	work := cues
	if cfg.AISegmentation {
		if onStatus != nil {
			onStatus("Read Frog 正在智能断句…")
		}
		seg, _ := cl.SegmentCues(ctx, opts, vctx.Lang, cues, onStatus)
		if len(seg) > 0 {
			work = seg
		}
	}

	out := toBilingual(work)
	var indices []int
	var lines []string
	for i, c := range out {
		if c.Text == "" || rfTextMostlyTarget(c.Text, targetLang) {
			out[i].Translated = c.Text
			continue
		}
		indices = append(indices, i)
		lines = append(lines, c.Text)
	}
	if onProgress != nil && len(out) > 0 {
		snap := make([]rfBilingualCue, len(out))
		copy(snap, out)
		onProgress(snap)
	}
	if len(lines) == 0 {
		return out, nil
	}

	if onStatus != nil {
		onStatus("Read Frog 正在翻译字幕…")
	}
	allTranslated, err := cl.TranslateVideoSubtitles(ctx, targetLang, opts, vctx, lines, cfg, func(startIdx, _ int, translated []string) {
		for j, tr := range translated {
			pos := startIdx + j
			if pos < 0 || pos >= len(indices) {
				continue
			}
			out[indices[pos]].Translated = strings.TrimSpace(tr)
		}
		if onProgress != nil {
			snap := make([]rfBilingualCue, len(out))
			copy(snap, out)
			onProgress(snap)
		}
	})
	if err != nil {
		return out, err
	}
	for j, tr := range allTranslated {
		if j < len(indices) {
			out[indices[j]].Translated = strings.TrimSpace(tr)
		}
	}
	return out, nil
}

func ytCuesToRaw(cues []yt.SubtitleCue) []readfrog.RawCue {
	raw := make([]readfrog.RawCue, len(cues))
	for i, c := range cues {
		raw[i] = readfrog.RawCue{
			StartMs: c.Start.Milliseconds(),
			EndMs:   c.End.Milliseconds(),
			Text:    c.Text,
		}
	}
	return raw
}

func bilingualToYTCues(cues []rfBilingualCue) []yt.SubtitleCue {
	out := make([]yt.SubtitleCue, len(cues))
	for i, c := range cues {
		out[i] = yt.SubtitleCue{
			Start:      time.Duration(c.StartMs) * time.Millisecond,
			End:        time.Duration(c.EndMs) * time.Millisecond,
			Text:       c.Text,
			Translated: c.Translated,
		}
	}
	return out
}

func biliCuesToRaw(cues []bili.SubtitleCue) []readfrog.RawCue {
	raw := make([]readfrog.RawCue, len(cues))
	for i, c := range cues {
		raw[i] = readfrog.RawCue{
			StartMs: c.From.Milliseconds(),
			EndMs:   c.To.Milliseconds(),
			Text:    c.Text,
		}
	}
	return raw
}

func bilingualToBiliCues(cues []rfBilingualCue) ([]bili.SubtitleCue, []string) {
	out := make([]bili.SubtitleCue, len(cues))
	trans := make([]string, len(cues))
	for i, c := range cues {
		out[i] = bili.SubtitleCue{
			From: time.Duration(c.StartMs) * time.Millisecond,
			To:   time.Duration(c.EndMs) * time.Millisecond,
			Text: c.Text,
		}
		trans[i] = c.Translated
	}
	return out, trans
}

func ttCuesToRaw(cues []tiktok.SubtitleCue) []readfrog.RawCue {
	raw := make([]readfrog.RawCue, len(cues))
	for i, c := range cues {
		raw[i] = readfrog.RawCue{
			StartMs: c.Start.Milliseconds(),
			EndMs:   c.End.Milliseconds(),
			Text:    c.Text,
		}
	}
	return raw
}

func bilingualToTTCues(cues []rfBilingualCue) ([]tiktok.SubtitleCue, []tiktok.SubtitleCue) {
	raw := make([]tiktok.SubtitleCue, len(cues))
	trans := make([]tiktok.SubtitleCue, len(cues))
	for i, c := range cues {
		st := time.Duration(c.StartMs) * time.Millisecond
		en := time.Duration(c.EndMs) * time.Millisecond
		raw[i] = tiktok.SubtitleCue{Start: st, End: en, Text: c.Text}
		trans[i] = tiktok.SubtitleCue{Start: st, End: en, Text: c.Translated}
	}
	return raw, trans
}

func (a *app) rfTranslateYTCuesWithProgress(
	ctx context.Context,
	cues []yt.SubtitleCue,
	vctx readfrog.VideoContext,
	targetLang string,
	onStatus func(string),
	onProgress func([]yt.SubtitleCue),
) ([]yt.SubtitleCue, error) {
	if len(cues) == 0 || !a.rfLoggedIn() {
		return cues, nil
	}
	res, err := a.rfTranslateRawCues(ctx, ytCuesToRaw(cues), vctx, targetLang, onStatus, func(snap []rfBilingualCue) {
		if onProgress != nil {
			onProgress(bilingualToYTCues(snap))
		}
	})
	out := bilingualToYTCues(res)
	if len(out) == 0 {
		out = cues
	}
	return out, err
}

func (a *app) rfTranslateYTCues(ctx context.Context, cues []yt.SubtitleCue, targetLang string) ([]yt.SubtitleCue, error) {
	if len(cues) == 0 || !a.rfCanUseHostedTranslate() {
		return cues, nil
	}
	return a.rfTranslateYTCuesWithProgress(ctx, cues, readfrog.VideoContext{}, targetLang, nil, nil)
}

func (a *app) rfTranslateBiliCuesWithProgress(
	ctx context.Context,
	cues []bili.SubtitleCue,
	vctx readfrog.VideoContext,
	targetLang string,
	onStatus func(string),
	onProgress func([]bili.SubtitleCue, []string),
) ([]bili.SubtitleCue, []string, error) {
	if len(cues) == 0 || !a.rfLoggedIn() {
		return cues, nil, nil
	}
	res, err := a.rfTranslateRawCues(ctx, biliCuesToRaw(cues), vctx, targetLang, onStatus, func(snap []rfBilingualCue) {
		if onProgress != nil {
			c, tr := bilingualToBiliCues(snap)
			onProgress(c, tr)
		}
	})
	outCues, outTrans := bilingualToBiliCues(res)
	if len(outCues) == 0 {
		outCues = cues
	}
	return outCues, outTrans, err
}

func (a *app) rfTranslateBiliCues(ctx context.Context, cues []bili.SubtitleCue, targetLang string, bilingual bool) ([]bili.SubtitleCue, error) {
	if len(cues) == 0 || !a.rfCanUseHostedTranslate() {
		return cues, nil
	}
	outCues, outTrans, err := a.rfTranslateBiliCuesWithProgress(ctx, cues, readfrog.VideoContext{}, targetLang, nil, nil)
	if err != nil {
		return nil, err
	}
	for i := range outCues {
		tr := strings.TrimSpace(outTrans[i])
		orig := strings.TrimSpace(outCues[i].Text)
		if tr == "" || tr == orig {
			continue
		}
		if bilingual {
			outCues[i].Text = tr + "\n" + orig
		} else {
			outCues[i].Text = tr
		}
	}
	return outCues, nil
}

func (a *app) rfTranslateYTCuesAsync(yp *ytPlayer, cues []yt.SubtitleCue, trackLang string, gen int, force bool) {
	y := a.yt
	if y == nil || yp == nil || len(cues) == 0 || !a.rfLoggedIn() {
		return
	}
	if !force && !a.rfCanUseHostedTranslate() {
		return
	}
	if force && a.rfConfig().Style.DisplayMode == readfrog.DisplayOriginalOnly {
		a.rfTouchConfig()
		a.rf.cfg.Style.DisplayMode = readfrog.DisplayBilingual
	}
	if yp.rfCancel != nil {
		yp.rfCancel()
		yp.rfCancel = nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), rfTranslateTimeout)
	yp.rfCancel = cancel
	yp.rfStatus = "Read Frog 正在准备翻译…"
	yp.rfErr = ""

	targetLang := a.rfTargetLang()
	vctx := ytVideoContext(yp, trackLang)
	copied := append([]yt.SubtitleCue(nil), cues...)
	cfg := a.rfConfig()
	cacheKey := fmt.Sprintf("yt-tr:%s:%s:%s:%v:%v", yp.video.ID, trackLang, targetLang, cfg.AISegmentation, cfg.ContextAware)
	if cached, ok := a.rf.ytCache[cacheKey]; ok && len(cached) > 0 {
		cancel()
		yp.rfCancel = nil
		yp.rfStatus = ""
		yp.subCues = append([]yt.SubtitleCue(nil), cached[0].cues...)
		return
	}

	go func() {
		defer cancel()
		translated, terr := a.rfTranslateYTCuesWithProgress(ctx, copied, vctx, targetLang, func(msg string) {
			a.post(func() {
				if a.yt == y && y.player == yp && yp.subGen == gen {
					yp.rfStatus = msg
				}
			})
		}, func(partial []yt.SubtitleCue) {
			a.post(func() {
				if a.yt == y && y.player == yp && yp.subGen == gen {
					yp.subCues = partial
				}
			})
		})
		a.post(func() {
			if a.yt != y || y.player != yp || yp.subGen != gen {
				return
			}
			yp.rfStatus = ""
			yp.rfCancel = nil
			if terr != nil {
				if ctx.Err() == context.Canceled {
					return
				}
				yp.rfErr = terr.Error()
				a.toast = "Read Frog 翻译失败：" + terr.Error()
				return
			}
			yp.subCues = translated
			rfPutYTCache(&a.rf.ytCache, cacheKey, translated)
		})
	}()
}

func (a *app) rfTranslateBiliCuesAsync(bp *biliPlayer, cues []bili.SubtitleCue, trackLang string, gen int, force bool) {
	b := a.bili
	if b == nil || bp == nil || len(cues) == 0 || !a.rfLoggedIn() {
		return
	}
	if !force && !a.rfCanUseHostedTranslate() {
		return
	}
	if force && a.rfConfig().Style.DisplayMode == readfrog.DisplayOriginalOnly {
		a.rfTouchConfig()
		a.rf.cfg.Style.DisplayMode = readfrog.DisplayBilingual
	}
	if bp.rfCancel != nil {
		bp.rfCancel()
		bp.rfCancel = nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), rfTranslateTimeout)
	bp.rfCancel = cancel
	bp.rfStatus = "Read Frog 正在准备翻译…"
	bp.rfErr = ""

	targetLang := a.rfTargetLang()
	vctx := biliVideoContext(bp, trackLang)
	copied := append([]bili.SubtitleCue(nil), cues...)
	cfg := a.rfConfig()
	cacheKey := fmt.Sprintf("bili-tr:%s:%d:%s:%s:%v:%v", bp.video.BVID, bp.currentCID(), trackLang, targetLang, cfg.AISegmentation, cfg.ContextAware)
	if cached, ok := a.rf.biliCache[cacheKey]; ok && len(cached) > 0 {
		cancel()
		bp.rfCancel = nil
		bp.rfStatus = ""
		bp.subCues = append([]bili.SubtitleCue(nil), cached[0].cues...)
		bp.subTrans = append([]string(nil), cached[0].trans...)
		return
	}

	go func() {
		defer cancel()
		outCues, outTrans, terr := a.rfTranslateBiliCuesWithProgress(ctx, copied, vctx, targetLang, func(msg string) {
			a.post(func() {
				if a.bili == b && b.player == bp && bp.subGen == gen {
					bp.rfStatus = msg
				}
			})
		}, func(partialCues []bili.SubtitleCue, partialTrans []string) {
			a.post(func() {
				if a.bili == b && b.player == bp && bp.subGen == gen {
					bp.subCues = partialCues
					bp.subTrans = partialTrans
				}
			})
		})
		a.post(func() {
			if a.bili != b || b.player != bp || bp.subGen != gen {
				return
			}
			bp.rfStatus = ""
			bp.rfCancel = nil
			if terr != nil {
				if ctx.Err() == context.Canceled {
					return
				}
				bp.rfErr = terr.Error()
				a.toast = "Read Frog 翻译失败：" + terr.Error()
				return
			}
			bp.subCues = outCues
			bp.subTrans = outTrans
			rfPutBiliCache(&a.rf.biliCache, cacheKey, outCues, outTrans)
		})
	}()
}

func (a *app) rfTranslateTTCues(s *slot, trackURL string, cues []tiktok.SubtitleCue, trackLang string, force bool) {
	if s == nil || len(cues) == 0 || !a.rfLoggedIn() {
		return
	}
	if !force && !a.rfCanUseHostedTranslate() {
		return
	}
	if force && a.rfConfig().Style.DisplayMode == readfrog.DisplayOriginalOnly {
		a.rfTouchConfig()
		a.rf.cfg.Style.DisplayMode = readfrog.DisplayBilingual
	}

	targetLang := a.rfTargetLang()
	cfg := a.rfConfig()
	cacheKey := fmt.Sprintf("tt-tr:%s:%s:%s:%v:%v", s.v.ID, trackURL, targetLang, cfg.AISegmentation, cfg.ContextAware)
	if raw, trans, ok := rfGetTTCache(a, cacheKey); ok {
		s.subRawCues = raw
		s.subTransCues = trans
		s.subTranslating = false
		s.subTransFailed = false
		return
	}

	a.rfStopTTSession(s)
	ctx, cancel := context.WithTimeout(context.Background(), rfTranslateTimeout)
	gen := rfStartTTJob(s, cancel, "Read Frog 正在准备翻译…")
	s.subTranslating = true
	s.subTransFailed = false
	vctx := ttVideoContext(s, trackLang)
	copied := append([]tiktok.SubtitleCue(nil), cues...)

	go func() {
		defer cancel()
		res, terr := a.rfTranslateRawCues(ctx, ttCuesToRaw(copied), vctx, targetLang, func(msg string) {
			rfSetTTStatus(s, gen, msg)
			a.post(func() {})
		}, func(snap []rfBilingualCue) {
			rawPart, transPart := bilingualToTTCues(snap)
			a.post(func() {
				if !rfTTJobCurrent(s, gen) || s.subLoadedURL != trackURL {
					return
				}
				s.subRawCues = rawPart
				s.subTransCues = transPart
			})
		})
		rawFinal, transFinal := bilingualToTTCues(res)
		a.post(func() {
			wasCurrent := rfTTJobCurrent(s, gen)
			rfFinishTTJob(s, gen)
			if !wasCurrent || s.subLoadedURL != trackURL {
				return
			}
			s.subTranslating = false
			if terr != nil {
				if ctx.Err() == context.Canceled {
					return
				}
				s.subTransFailed = true
				a.toast = "Read Frog 翻译失败：" + terr.Error()
				return
			}
			s.subRawCues = rawFinal
			s.subTransCues = transFinal
			s.subTransFailed = false
			rfPutTTCache(a, cacheKey, rawFinal, transFinal)
		})
	}()
}

func (a *app) rfStopYTSession(yp *ytPlayer) {
	if yp == nil {
		return
	}
	if yp.rfCancel != nil {
		yp.rfCancel()
		yp.rfCancel = nil
	}
	yp.rfLoading = false
	yp.rfStatus = ""
	yp.rfErr = ""
	yp.rfActive = false
}

func (a *app) rfTranscribeYT(yp *ytPlayer) {
	y := a.yt
	if y == nil || yp == nil || yp.video.ID == "" {
		return
	}
	if !a.rfLoggedIn() {
		a.toast = "请先在设置中登录 Read Frog 账号"
		a.openReadFrogSettings()
		return
	}
	if yp.isLive() {
		a.toast = "直播暂不支持 Read Frog 云端转录，可使用通用 AI 实时字幕"
		return
	}
	yp.subtitleOpen = false
	a.setAISubEnabled(false, yp.aiSubKey())
	a.rfStopYTSession(yp)
	yp.activeSubIdx = -1
	yp.subCues = nil
	yp.subLoading = false
	yp.subGen++
	gen := yp.subGen

	targetLang := a.rfTargetLang()
	wantTrans := !a.subTranslateOff
	cfg := a.rfConfig()
	cacheKey := fmt.Sprintf("yt:%s:%s:%v:%v:%v", yp.video.ID, targetLang, wantTrans, cfg.AISegmentation, cfg.ContextAware)
	if cached, ok := a.rf.ytCache[cacheKey]; ok && len(cached) > 0 {
		yp.rfActive = true
		yp.subCues = append([]yt.SubtitleCue(nil), cached[0].cues...)
		a.toast = "已加载 Read Frog 缓存字幕"
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	yp.rfCancel = cancel
	yp.rfActive = true
	yp.rfLoading = true
	yp.rfStatus = "Read Frog 正在准备云端字幕…"
	yp.rfErr = ""

	videoID := yp.video.ID
	videoURL := readfrog.CanonicalYouTubeURL(videoID)
	durSec := int(math.Ceil(yp.duration().Seconds()))
	cl := a.rfSubClient()

	go func() {
		defer cancel()
		for i := 0; durSec <= 0 && i < 12; i++ {
			if ctx.Err() != nil {
				return
			}
			time.Sleep(500 * time.Millisecond)
			a.call(func() {
				if a.yt == y && y.player == yp && yp.subGen == gen {
					durSec = int(math.Ceil(yp.duration().Seconds()))
				}
			})
		}
		if durSec <= 0 {
			a.post(func() {
				if a.yt != y || y.player != yp || yp.subGen != gen {
					return
				}
				yp.rfLoading = false
				yp.rfStatus = ""
				yp.rfErr = "无法获取视频时长，暂不能启动 Read Frog 云端转录"
				a.toast = yp.rfErr
			})
			return
		}

		subs, err := cl.RequestVideoSubtitles(ctx, videoURL, durSec, "", func(msg string) {
			a.post(func() {
				if a.yt == y && y.player == yp && yp.subGen == gen {
					yp.rfStatus = msg
				}
			})
		})
		if err != nil {
			a.post(func() {
				if a.yt != y || y.player != yp || yp.subGen != gen {
					return
				}
				yp.rfLoading = false
				yp.rfStatus = ""
				if ctx.Err() == nil {
					yp.rfErr = err.Error()
					a.toast = yp.rfErr
				}
			})
			return
		}

		cues := make([]yt.SubtitleCue, 0, len(subs.Segments))
		for _, seg := range subs.Segments {
			txt := strings.TrimSpace(seg.Text)
			if txt == "" {
				continue
			}
			cues = append(cues, yt.SubtitleCue{
				Start: time.Duration(seg.Start * float64(time.Second)),
				End:   time.Duration(seg.End * float64(time.Second)),
				Text:  txt,
			})
		}

		skipTrans := !wantTrans || rfLangMatchesTarget(subs.DetectedLanguage, targetLang) || len(cues) == 0
		var vctx readfrog.VideoContext
		a.call(func() {
			if a.yt == y && y.player == yp && yp.subGen == gen {
				yp.subCues = cues
				vctx = ytVideoContext(yp, subs.DetectedLanguage)
				if skipTrans {
					yp.rfLoading = false
					yp.rfStatus = ""
					rfPutYTCache(&a.rf.ytCache, cacheKey, cues)
				} else {
					yp.rfStatus = "Read Frog 正在翻译生成双语字幕…"
				}
			}
		})

		if skipTrans {
			return
		}
		translated, terr := a.rfTranslateYTCuesWithProgress(ctx, cues, vctx, targetLang, func(msg string) {
			a.post(func() {
				if a.yt == y && y.player == yp && yp.subGen == gen {
					yp.rfStatus = msg
				}
			})
		}, func(partial []yt.SubtitleCue) {
			a.post(func() {
				if a.yt == y && y.player == yp && yp.subGen == gen {
					yp.subCues = partial
				}
			})
		})
		a.post(func() {
			if a.yt != y || y.player != yp || yp.subGen != gen {
				return
			}
			yp.rfLoading = false
			yp.rfStatus = ""
			if terr != nil {
				yp.rfErr = terr.Error()
				a.toast = "Read Frog 翻译失败，已保留原文字幕：" + terr.Error()
				return
			}
			yp.subCues = translated
			rfPutYTCache(&a.rf.ytCache, cacheKey, translated)
		})
	}()
}

func (a *app) rfStopBiliSession(bp *biliPlayer) {
	if bp == nil {
		return
	}
	if bp.rfCancel != nil {
		bp.rfCancel()
		bp.rfCancel = nil
	}
	bp.rfLoading = false
	bp.rfStatus = ""
	bp.rfErr = ""
	bp.rfActive = false
}

func (a *app) rfTranscribeBili(bp *biliPlayer) {
	b := a.bili
	if b == nil || bp == nil || bp.video.BVID == "" {
		return
	}
	if !a.rfLoggedIn() {
		a.toast = "请先在设置中登录 Read Frog 账号"
		a.openReadFrogSettings()
		return
	}
	cid := bp.currentCID()
	if cid <= 0 {
		a.toast = "视频分 P 信息尚未就绪"
		return
	}
	bp.subtitleOpen = false
	a.setAISubEnabled(false, bp.aiSubKey())
	a.rfStopBiliSession(bp)
	bp.activeSubIdx = -1
	bp.subCues = nil
	bp.subTrans = nil
	bp.subLoading = false
	bp.subGen++
	gen := bp.subGen

	partNum := max(1, bp.partIdx+1)
	targetLang := a.rfTargetLang()
	wantTrans := !a.subTranslateOff
	cfg := a.rfConfig()
	cacheKey := fmt.Sprintf("bili:%s:%d:%s:%v:%v:%v", bp.video.BVID, cid, targetLang, wantTrans, cfg.AISegmentation, cfg.ContextAware)
	if cached, ok := a.rf.biliCache[cacheKey]; ok && len(cached) > 0 {
		bp.rfActive = true
		bp.subCues = append([]bili.SubtitleCue(nil), cached[0].cues...)
		bp.subTrans = append([]string(nil), cached[0].trans...)
		a.toast = "已加载 Read Frog 缓存字幕"
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	bp.rfCancel = cancel
	bp.rfActive = true
	bp.rfLoading = true
	bp.rfStatus = "Read Frog 正在准备云端字幕…"
	bp.rfErr = ""

	videoURL := readfrog.CanonicalBilibiliURL(bp.video.BVID, partNum)
	mediaID := strconv.FormatInt(cid, 10)
	durSec := int(math.Ceil(bp.duration().Seconds()))
	cl := a.rfSubClient()

	go func() {
		defer cancel()
		for i := 0; durSec <= 0 && i < 12; i++ {
			if ctx.Err() != nil {
				return
			}
			time.Sleep(500 * time.Millisecond)
			a.call(func() {
				if a.bili == b && b.player == bp && bp.subGen == gen {
					durSec = int(math.Ceil(bp.duration().Seconds()))
				}
			})
		}
		if durSec <= 0 {
			a.post(func() {
				if a.bili != b || b.player != bp || bp.subGen != gen {
					return
				}
				bp.rfLoading = false
				bp.rfStatus = ""
				bp.rfErr = "无法获取视频时长，暂不能启动 Read Frog 云端转录"
				a.toast = bp.rfErr
			})
			return
		}

		subs, err := cl.RequestVideoSubtitles(ctx, videoURL, durSec, mediaID, func(msg string) {
			a.post(func() {
				if a.bili == b && b.player == bp && bp.subGen == gen {
					bp.rfStatus = msg
				}
			})
		})
		if err != nil {
			a.post(func() {
				if a.bili != b || b.player != bp || bp.subGen != gen {
					return
				}
				bp.rfLoading = false
				bp.rfStatus = ""
				if ctx.Err() == nil {
					bp.rfErr = err.Error()
					a.toast = bp.rfErr
				}
			})
			return
		}

		cues := make([]bili.SubtitleCue, 0, len(subs.Segments))
		for _, seg := range subs.Segments {
			txt := strings.TrimSpace(seg.Text)
			if txt == "" {
				continue
			}
			cues = append(cues, bili.SubtitleCue{
				From: time.Duration(seg.Start * float64(time.Second)),
				To:   time.Duration(seg.End * float64(time.Second)),
				Text: txt,
			})
		}

		skipTrans := !wantTrans || rfLangMatchesTarget(subs.DetectedLanguage, targetLang) || len(cues) == 0
		var vctx readfrog.VideoContext
		a.call(func() {
			if a.bili == b && b.player == bp && bp.subGen == gen {
				bp.subCues = cues
				bp.subTrans = nil
				vctx = biliVideoContext(bp, subs.DetectedLanguage)
				if skipTrans {
					bp.rfLoading = false
					bp.rfStatus = ""
					rfPutBiliCache(&a.rf.biliCache, cacheKey, cues, nil)
				} else {
					bp.rfStatus = "Read Frog 正在翻译生成双语字幕…"
				}
			}
		})

		if skipTrans {
			return
		}
		outCues, outTrans, terr := a.rfTranslateBiliCuesWithProgress(ctx, cues, vctx, targetLang, func(msg string) {
			a.post(func() {
				if a.bili == b && b.player == bp && bp.subGen == gen {
					bp.rfStatus = msg
				}
			})
		}, func(partialCues []bili.SubtitleCue, partialTrans []string) {
			a.post(func() {
				if a.bili == b && b.player == bp && bp.subGen == gen {
					bp.subCues = partialCues
					bp.subTrans = partialTrans
				}
			})
		})
		a.post(func() {
			if a.bili != b || b.player != bp || bp.subGen != gen {
				return
			}
			bp.rfLoading = false
			bp.rfStatus = ""
			if terr != nil {
				bp.rfErr = terr.Error()
				a.toast = "Read Frog 翻译失败，已保留原文字幕：" + terr.Error()
				return
			}
			bp.subCues = outCues
			bp.subTrans = outTrans
			rfPutBiliCache(&a.rf.biliCache, cacheKey, outCues, outTrans)
		})
	}()
}

// --- Shared Player HUD Pill/Chip, Popover Controls & Style-Aware Cue Renderer ---

func rfHudPill(c *ui.Context, key, label string, active bool) bool {
	btn := ui.ButtonBase(c.Key(key)).Height(26).PaddingX(9).Gap(5).Radius(6).Center().FocusRing(false).Label(tl(label))
	bg := ui.RGBA(255, 255, 255, 0.12)
	if active {
		bg = pal.accent.Alpha(0.85)
	} else if btn.Hovered() {
		bg = ui.RGBA(255, 255, 255, 0.22)
	}
	btn.Background(bg).Children(func() {
		if readFrogLogo != nil {
			ui.Image(c, readFrogLogo).Size(14, 14).Radius(3)
		}
		ui.Text(c, tl(label)).FontSize(12).FontWeight(600).TextColor(white).SingleLine()
	})
	return btn.Clicked()
}

func rfChip(c *ui.Context, label string, on bool) ui.Element {
	b := ui.ButtonBase(c).Height(28).PaddingX(9).Gap(5).Radius(8).Center().FocusRing(false).Label(tl(label))
	if b.Hovered() {
		b.Background(ui.RGBA(255, 255, 255, 0.12))
	}
	color := ui.RGBA(255, 255, 255, 0.55)
	if on {
		color = white
	}
	return b.Children(func() {
		if readFrogLogo != nil {
			ui.Image(c, readFrogLogo).Size(14, 14).Radius(3)
		}
		ui.Text(c, tl(label)).FontSize(12.5).FontWeight(600).TextColor(color).SingleLine()
	})
}

func (a *app) rfDisplayModeRow(c *ui.Context, key string) {
	modes := []struct {
		id          string
		label       string
		accessLabel string
	}{
		{readfrog.DisplayBilingual, "双语", "显示模式：双语"},
		{readfrog.DisplayTranslationOnly, "仅译文", "显示模式：仅译文"},
		{readfrog.DisplayOriginalOnly, "仅原文", "显示模式：仅原文"},
	}
	cur := a.rfConfig().Style.DisplayMode
	ui.Box(c).FillWidth().Height(1).Margin(3, 0, 3, 0).Background(ui.RGBA(255, 255, 255, 0.12))
	ui.Row(c.Key(key)).Gap(3).Justify(ui.Center).Role(ui.RoleRadioGroup).Label(tl("字幕显示模式")).Children(func() {
		for _, m := range modes {
			on := m.id == cur
			b := ui.ButtonBase(c.Key(key + ":" + m.id)).Role(ui.RoleRadio).Checked(on).Label(tl(m.accessLabel)).
				Height(26).PaddingX(8).Radius(6).Center().FocusRing(false)
			if on || b.Hovered() || b.FocusVisible() {
				b.Background(vid.press)
			}
			b.Children(func() {
				ui.Text(c, tl(m.label)).FontSize(12).FontWeight(onOff(on, 700, 500)).TextColor(onOff(on, vid.accent, vid.text)).SingleLine()
			})
			if b.Clicked() {
				a.rfTouchConfig()
				a.rf.cfg.Style.DisplayMode = m.id
			}
		}
	})
}

func (a *app) rfPlayerMenuItems(
	c *ui.Context,
	keyPrefix string,
	hasNative bool,
	canTranscribe, transcribeActive bool,
	closeMenu, onTranslateNow, onTranscribe func(),
) {
	if !a.rfLoggedIn() {
		if canTranscribe {
			if choice(c.Key(keyPrefix+"-rf-gen"), "Read Frog AI 生成字幕", transcribeActive).Clicked() {
				if closeMenu != nil {
					closeMenu()
				}
				if onTranscribe != nil {
					onTranscribe()
				}
			}
		}
		return
	}
	if hasNative && onTranslateNow != nil {
		if choice(c.Key(keyPrefix+"-rf-tr"), "Read Frog 翻译当前字幕", false).Clicked() {
			if closeMenu != nil {
				closeMenu()
			}
			onTranslateNow()
		}
	}
	if canTranscribe && onTranscribe != nil {
		if choice(c.Key(keyPrefix+"-rf-gen"), "Read Frog AI 生成字幕", transcribeActive).Clicked() {
			if closeMenu != nil {
				closeMenu()
			}
			onTranscribe()
		}
	}
	if choice(c.Key(keyPrefix+"-rf-set"), "Read Frog 设置…", false).Clicked() {
		if closeMenu != nil {
			closeMenu()
		}
		a.openReadFrogSettings()
	}
}

func (a *app) rfDrawStatusBadge(c *ui.Context, keyPrefix, msg string, baseBottom, stageH float32, hasActiveCue bool) {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return
	}
	bottom := baseBottom
	if hasActiveCue {
		bottom = baseBottom + max(float32(58), stageH*0.11)
	}
	ui.Row(c.Key(keyPrefix + "-rf-status")).Absolute().Left(48).Right(48).Bottom(bottom).
		Justify(ui.Center).AlignItems(ui.End).PassThrough().ZIndex(18).Children(func() {
		ui.Row(c).Padding(5, 11).Gap(6).Radius(8).AlignItems(ui.Center).
			Background(ui.RGBA(0, 0, 0, 0.68)).PassThrough().Children(func() {
			if readFrogLogo != nil {
				ui.Image(c, readFrogLogo).Size(13, 13).Radius(3)
			}
			ui.Text(c, tl(msg)).FontSize(12).FontWeight(500).TextColor(ui.RGBA(255, 255, 255, 0.9)).MaxLines(2).TextAlign(ui.Center).PassThrough()
		})
	})
}

type rfCueOverlayOpts struct {
	key               string
	pillKey           string
	orig              string
	trans             string
	sidePad           float32
	baseBottom        float32
	controlsVisible   bool
	controlsClearance float32
	stageH            float32
	zIndex            int
	radius            float32
	maxWidthMult      float32
	forceDisplayMode  string
}

type rfStyledLine struct {
	text string
	ts   readfrog.TextStyle
	dim  bool
	blur bool
}

func (a *app) rfDrawSubtitleCue(c *ui.Context, opt rfCueOverlayOpts) {
	orig := strings.TrimSpace(opt.orig)
	trans := strings.TrimSpace(opt.trans)
	if orig == "" && trans == "" {
		return
	}

	style := a.rfConfig().Style
	mode := style.DisplayMode
	if opt.forceDisplayMode != "" {
		mode = opt.forceDisplayMode
	}

	hasTrans := trans != "" && trans != orig
	var lines []rfStyledLine
	switch mode {
	case readfrog.DisplayOriginalOnly:
		if orig == "" {
			return
		}
		lines = []rfStyledLine{{text: orig, ts: style.Main}}
	case readfrog.DisplayTranslationOnly:
		if hasTrans {
			lines = []rfStyledLine{{text: trans, ts: style.Translation, blur: style.BlurTranslation}}
		} else if trans != "" {
			lines = []rfStyledLine{{text: trans, ts: style.Translation, blur: style.BlurTranslation}}
		} else {
			lines = []rfStyledLine{{text: orig, ts: style.Main}}
		}
	default: // DisplayBilingual
		if !hasTrans {
			if orig == "" {
				return
			}
			lines = []rfStyledLine{{text: orig, ts: style.Main}}
		} else if style.TranslationPosition == readfrog.PosAbove {
			lines = []rfStyledLine{
				{text: trans, ts: style.Translation, blur: style.BlurTranslation},
				{text: orig, ts: style.Main, dim: style.DimOriginal},
			}
		} else {
			lines = []rfStyledLine{
				{text: orig, ts: style.Main, dim: style.DimOriginal},
				{text: trans, ts: style.Translation, blur: style.BlurTranslation},
			}
		}
	}
	if len(lines) == 0 {
		return
	}

	baseSize := a.subtitleFont(opt.stageH)
	bottomOffset := opt.baseBottom
	if opt.stageH > 0 {
		pctOffset := opt.stageH * float32(style.BottomPercent) / 100.0
		var clearBase float32
		if opt.controlsVisible {
			clearBase = opt.controlsClearance
		}
		bottomOffset = max(opt.baseBottom, clearBase+pctOffset)
	}
	bgAlpha := float32(style.BgOpacity) / 100.0
	bg := ui.Transparent
	if bgAlpha > 0 {
		bg = ui.RGBA(0, 0, 0, bgAlpha)
	}
	radius := opt.radius
	if radius <= 0 {
		radius = 8
	}

	ui.Column(c.Key(opt.key)).Absolute().Left(opt.sidePad).Right(opt.sidePad).Bottom(bottomOffset).
		AlignItems(ui.Center).PassThrough().ZIndex(opt.zIndex).Children(func() {
		pillCtx := c
		if opt.pillKey != "" {
			pillCtx = c.Key(opt.pillKey)
		}
		pill := ui.Column(pillCtx).Padding(baseSize*0.38, baseSize*0.85).Gap(4).Radius(radius).
			AlignItems(ui.Center).Background(bg).PassThrough()
		if opt.maxWidthMult > 0 {
			pill.MaxWidth(baseSize * opt.maxWidthMult)
		}
		pill.Children(func() {
			for _, ln := range lines {
				rfDrawStyledLine(c, baseSize, ln.text, ln.ts, ln.dim, ln.blur)
			}
		})
	})
}

func rfDrawStyledLine(c *ui.Context, baseSize float32, text string, ts readfrog.TextStyle, dim, blur bool) {
	alpha := float32(1.0)
	if dim {
		alpha = 0.72
	}
	col := ui.RGBA(255, 255, 255, alpha)
	if r, g, b, ok := readfrog.ParseHexColor(ts.Color); ok {
		col = ui.RGBA(r, g, b, alpha)
	}
	scale := ts.FontScale
	if scale <= 0 {
		scale = 100
	}
	weight := ts.FontWeight
	if weight <= 0 {
		weight = 400
	}
	sz := baseSize * float32(scale) / 100.0
	el := ui.Text(c, tl(text)).FontSize(sz).FontWeight(weight).TextColor(col).TextAlign(ui.Center).MaxLines(3).PassThrough()
	switch ts.FontFamily {
	case "roboto":
		el.Font("Roboto")
	case "noto-sans":
		el.Font("Noto Sans")
	case "noto-serif":
		el.Font("Noto Serif")
	}
	if blur {
		el.Blur(3.2).Opacity(0.88)
	}
}

func biliActiveCue(cues []bili.SubtitleCue, trans []string, at time.Duration) (orig, tr string, ok bool) {
	if len(cues) == 0 || at < 0 {
		return "", "", false
	}
	idx := sort.Search(len(cues), func(i int) bool {
		return cues[i].From > at
	})
	for i := idx - 1; i >= 0 && i >= idx-4; i-- {
		if at >= cues[i].From && at <= cues[i].To {
			orig = cues[i].Text
			if i < len(trans) {
				tr = trans[i]
			}
			return orig, tr, true
		}
	}
	return "", "", false
}

func ttActiveSubtitleText(cues []tiktok.SubtitleCue, at time.Duration) string {
	if len(cues) == 0 || at < 0 {
		return ""
	}
	idx := sort.Search(len(cues), func(i int) bool { return cues[i].Start > at })
	var active []string
	for i := idx - 1; i >= 0; i-- {
		if cues[i].End > at && cues[i].Start <= at {
			if txt := strings.TrimSpace(cues[i].Text); txt != "" {
				active = append(active, txt)
			}
		}
		if at-cues[i].Start > 15*time.Second {
			break
		}
	}
	if len(active) == 0 {
		return ""
	}
	if len(active) == 1 {
		return active[0]
	}
	for l, r := 0, len(active)-1; l < r; l, r = l+1, r-1 {
		active[l], active[r] = active[r], active[l]
	}
	return strings.Join(active, "\n")
}
