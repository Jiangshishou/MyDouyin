package app

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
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
	app    *app
	gen    int
	cancel context.CancelFunc
	sched  *readfrog.SubtitleScheduler
	status string
}

var (
	rfTTMu        sync.Mutex
	rfTTJobs      = map[*slot]*rfSlotJob{}
	rfTTGen       int
	rfTTCache     = map[string][]rfTTSubtitleCache{}
	rfTestClients = map[*app]*readfrog.Client{}
)

func (a *app) rfCloudClient() *readfrog.Client {
	rfTTMu.Lock()
	cl := rfTestClients[a]
	rfTTMu.Unlock()
	if cl != nil {
		return cl
	}
	return a.rfClient()
}

func (a *app) rfSubClient() *readfrog.Client {
	rfTTMu.Lock()
	cl := rfTestClients[a]
	rfTTMu.Unlock()
	if cl != nil {
		return cl
	}
	if cp := a.rfActiveCustomProvider(); cp != nil {
		return readfrog.NewCustomClient(*cp, a.rfHTTPClient())
	}
	return a.rfClient()
}

func rfResetInMemoryCaches(a *app) {
	if a == nil {
		return
	}
	a.rf.ytCache = nil
	a.rf.biliCache = nil
	prefix := fmt.Sprintf("%p:", a)
	rfTTMu.Lock()
	for k := range rfTTCache {
		if strings.HasPrefix(k, prefix) {
			delete(rfTTCache, k)
		}
	}
	rfTTMu.Unlock()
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

func rfStartTTJob(a *app, s *slot, cancel context.CancelFunc, status string) int {
	rfTTMu.Lock()
	var prevCancel context.CancelFunc
	var prevSched *readfrog.SubtitleScheduler
	if prev := rfTTJobs[s]; prev != nil {
		prevCancel = prev.cancel
		prevSched = prev.sched
	}
	rfTTGen++
	gen := rfTTGen
	rfTTJobs[s] = &rfSlotJob{app: a, gen: gen, cancel: cancel, status: status}
	rfTTMu.Unlock()
	if prevCancel != nil {
		prevCancel()
	}
	if prevSched != nil {
		prevSched.Close()
	}
	return gen
}

func rfSetTTSched(s *slot, gen int, sched *readfrog.SubtitleScheduler) {
	rfTTMu.Lock()
	if job := rfTTJobs[s]; job != nil && job.gen == gen {
		job.sched = sched
	}
	rfTTMu.Unlock()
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
	var cancel context.CancelFunc
	var sched *readfrog.SubtitleScheduler
	rfTTMu.Lock()
	if job := rfTTJobs[s]; job != nil {
		cancel = job.cancel
		sched = job.sched
		delete(rfTTJobs, s)
	}
	rfTTMu.Unlock()
	if cancel != nil {
		cancel()
	}
	if sched != nil {
		sched.Close()
	}
	s.subTranslating = false
}

func (a *app) rfStopAllPlayerSessions() {
	if a == nil {
		return
	}
	if a.yt != nil && a.yt.player != nil {
		a.rfStopYTSession(a.yt.player)
	}
	if a.bili != nil && a.bili.player != nil {
		a.rfStopBiliSession(a.bili.player)
	}
	var slots []*slot
	rfTTMu.Lock()
	for s, job := range rfTTJobs {
		if job != nil && (job.app == nil || job.app == a) {
			slots = append(slots, s)
		}
	}
	rfTTMu.Unlock()
	for _, s := range slots {
		a.rfStopTTSession(s)
	}
}

func (a *app) rfUpdateYTPlayhead(yp *ytPlayer, at time.Duration) {
	if a == nil || yp == nil || yp.rfSched == nil {
		return
	}
	yp.rfSched.UpdatePlayhead(at.Milliseconds(), a.speedOf(modeYouTube))
}

func (a *app) rfUpdateBiliPlayhead(bp *biliPlayer, at time.Duration) {
	if a == nil || bp == nil || bp.rfSched == nil {
		return
	}
	bp.rfSched.UpdatePlayhead(at.Milliseconds(), a.speedOf(modeBili))
}

func (a *app) rfUpdateTTPlayhead(s *slot, at time.Duration) {
	if a == nil || s == nil {
		return
	}
	rfTTMu.Lock()
	var sched *readfrog.SubtitleScheduler
	if job := rfTTJobs[s]; job != nil {
		sched = job.sched
	}
	rfTTMu.Unlock()
	if sched != nil {
		sched.UpdatePlayhead(at.Milliseconds(), a.speedOf(modeTikTok))
	}
}

func (a *app) rfToggleActivePlayerSubtitles() {
	if a == nil || !a.rfPluginEnabled() {
		return
	}
	switch a.mode {
	case modeYouTube:
		if a.yt == nil || a.yt.player == nil {
			return
		}
		yp := a.yt.player
		if !a.subtitlesOff && (yp.rfActive || yp.activeSubIdx >= 0) {
			a.subtitlesOff = true
			a.toast = "字幕已隐藏"
			return
		}
		a.subtitlesOff = false
		if !yp.rfActive && yp.activeSubIdx < 0 && len(yp.subtitles) > 0 {
			if a.rfPluginActiveFor("youtube") {
				a.ytTranslateCurrentWithReadFrog(yp)
			} else {
				idx := pickYTSubtitleTrack(yp.subtitles)
				if idx < 0 {
					idx = 0
				}
				a.ytSelectSubtitle(yp, idx)
			}
			return
		}
		if !yp.rfActive && yp.activeSubIdx < 0 && len(yp.subtitles) == 0 && !yp.isLive() && a.rfLoggedIn() {
			a.rfTranscribeYT(yp)
			return
		}
		a.toast = "字幕已开启"
	case modeBili:
		if a.bili == nil || a.bili.player == nil {
			return
		}
		bp := a.bili.player
		if !a.subtitlesOff && (bp.rfActive || bp.activeSubIdx >= 0) {
			a.subtitlesOff = true
			a.toast = "字幕已隐藏"
			return
		}
		a.subtitlesOff = false
		if !bp.rfActive && bp.activeSubIdx < 0 && len(bp.subtitles) > 0 {
			if a.rfPluginActiveFor("bilibili") {
				a.biliTranslateCurrentWithReadFrog(bp)
			} else {
				a.biliSelectSubtitle(bp, 0)
			}
			return
		}
		if !bp.rfActive && bp.activeSubIdx < 0 && len(bp.subtitles) == 0 && a.rfLoggedIn() {
			a.rfTranscribeBili(bp)
			return
		}
		a.toast = "字幕已开启"
	default:
		if !a.isTikTok() || len(a.pages) == 0 {
			return
		}
		p := a.cur()
		if p == nil || p.idx < 0 || p.idx >= len(p.list) {
			return
		}
		s := p.list[p.idx]
		if !a.subtitlesOff && s != nil && len(s.subRawCues) > 0 {
			a.subtitlesOff = true
			a.toast = "字幕已隐藏"
			return
		}
		a.subtitlesOff = false
		if s != nil {
			a.ensureSubtitle(s)
		}
		a.toast = "字幕已开启"
	}
}

func (a *app) rfExportSRTMode(title, videoID string, cues []readfrog.SRTCue, mode string) string {
	if a == nil {
		return ""
	}
	if len(cues) == 0 {
		a.toast = "暂无可导出的字幕"
		return ""
	}
	dir, err := downloadsDir()
	if err != nil {
		a.toast = "导出字幕失败：" + err.Error()
		return ""
	}
	suffix := readfrog.SRTModeTranslated
	switch mode {
	case readfrog.SRTModeOriginal:
		suffix = readfrog.SRTModeOriginal
	case readfrog.SRTModeBilingual:
		suffix = readfrog.SRTModeBilingual
	default:
		mode = readfrog.SRTModeTranslated
		suffix = readfrog.SRTModeTranslated
	}
	name := readfrog.SanitizeSRTFilename(title, videoID, suffix)
	outPath := filepath.Join(dir, name)
	transAbove := a.rfConfig().Style.TranslationPosition == readfrog.PosAbove
	content := readfrog.BuildSRTWithMode(cues, mode, transAbove)
	if strings.TrimSpace(content) == "" {
		a.toast = "暂无可导出的字幕"
		return ""
	}
	if err := os.WriteFile(outPath, []byte(content), 0o644); err != nil {
		a.toast = "导出字幕失败：" + err.Error()
		return ""
	}
	a.toast = fmt.Sprintf("已导出字幕：%s", name)
	return outPath
}

func (a *app) rfExportSRT(title, videoID string, cues []readfrog.SRTCue, bilingual bool) string {
	mode := readfrog.SRTModeTranslated
	if bilingual {
		mode = readfrog.SRTModeBilingual
	}
	return a.rfExportSRTMode(title, videoID, cues, mode)
}

func ytCuesToSRT(cues []yt.SubtitleCue) []readfrog.SRTCue {
	out := make([]readfrog.SRTCue, 0, len(cues))
	for _, c := range cues {
		out = append(out, readfrog.SRTCue{
			Start:      c.Start,
			End:        c.End,
			Text:       c.Text,
			Translated: c.Translated,
		})
	}
	return out
}

func biliCuesToSRT(cues []bili.SubtitleCue, trans []string) []readfrog.SRTCue {
	out := make([]readfrog.SRTCue, 0, len(cues))
	for i, c := range cues {
		tr := ""
		if i < len(trans) {
			tr = trans[i]
		}
		out = append(out, readfrog.SRTCue{
			Start:      c.From,
			End:        c.To,
			Text:       c.Text,
			Translated: tr,
		})
	}
	return out
}

func ttCuesToSRT(raw, trans []tiktok.SubtitleCue) []readfrog.SRTCue {
	out := make([]readfrog.SRTCue, 0, len(raw))
	for i, c := range raw {
		tr := ""
		if i < len(trans) {
			tr = trans[i].Text
		}
		out = append(out, readfrog.SRTCue{
			Start:      c.Start,
			End:        c.End,
			Text:       c.Text,
			Translated: tr,
		})
	}
	return out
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
	if !a.rfHasTranslationEngine() {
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
	if cfg.IsFilterNoise() {
		work = readfrog.FilterNoiseCues(work)
		if len(work) == 0 {
			return nil, nil
		}
	}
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
	if len(cues) == 0 || !a.rfHasTranslationEngine() {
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
	if len(cues) == 0 || !a.rfHasTranslationEngine() {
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

type rfSchedReq struct {
	ctx              context.Context
	cancel           context.CancelFunc
	platform         string
	videoID          string
	trackKey         string
	targetLang       string
	vctx             readfrog.VideoContext
	cues             []readfrog.RawCue
	alreadySegmented bool
	playheadMs       int64
	playbackRate     float64
	isCurrent        func() bool
	onSched          func(*readfrog.SubtitleScheduler)
	onStatus         func(string)
	onCues           func([]rfBilingualCue)
	onFullDone       func([]rfBilingualCue)
	onError          func(error)
}

func rfBuildBilingual(cues []readfrog.RawCue, trans []string) []rfBilingualCue {
	out := make([]rfBilingualCue, len(cues))
	for i, c := range cues {
		tr := ""
		if i < len(trans) {
			tr = strings.TrimSpace(trans[i])
		}
		out[i] = rfBilingualCue{
			StartMs:    c.StartMs,
			EndMs:      c.EndMs,
			Text:       strings.TrimSpace(c.Text),
			Translated: tr,
		}
	}
	return out
}

func rfFillTargetSelf(cues []readfrog.RawCue, trans []string, targetLang string) []string {
	out := make([]string, len(cues))
	for i, c := range cues {
		if i < len(trans) && strings.TrimSpace(trans[i]) != "" {
			out[i] = strings.TrimSpace(trans[i])
			continue
		}
		txt := strings.TrimSpace(c.Text)
		if txt != "" && rfTextMostlyTarget(txt, targetLang) {
			out[i] = txt
		}
	}
	return out
}

func rfAllCuesTranslated(cues []readfrog.RawCue, trans []string) bool {
	for i, c := range cues {
		if strings.TrimSpace(c.Text) == "" {
			continue
		}
		if i >= len(trans) || strings.TrimSpace(trans[i]) == "" {
			return false
		}
	}
	return true
}

func (a *app) rfRunScheduledTranslation(req rfSchedReq) {
	cfg := a.rfConfig().Normalized()
	targetLang := strings.TrimSpace(req.targetLang)
	if targetLang == "" {
		targetLang = cfg.TargetLang
	}
	workCues := append([]readfrog.RawCue(nil), req.cues...)
	if cfg.IsFilterNoise() && !req.alreadySegmented {
		workCues = readfrog.FilterNoiseCues(workCues)
	}
	if len(workCues) == 0 {
		req.onStatus("")
		req.onFullDone(nil)
		return
	}

	engineID, model, reasoning := a.rfEngineIdentity()
	diskKey := readfrog.TranslationCacheKey(req.platform, req.videoID, req.trackKey, targetLang, engineID, model, reasoning, cfg, workCues)
	profileDir := a.rfProfileDir()

	var initialTrans []string
	alreadySeg := req.alreadySegmented
	if cached, ok := readfrog.LoadCachedTranslation(profileDir, diskKey); ok && len(cached.Cues) > 0 {
		workCues = cached.Cues
		initialTrans = rfFillTargetSelf(workCues, cached.Translations, targetLang)
		alreadySeg = true
		if rfAllCuesTranslated(workCues, initialTrans) {
			req.onStatus("")
			bi := rfBuildBilingual(workCues, initialTrans)
			req.onCues(bi)
			req.onFullDone(bi)
			return
		}
	}

	cl := a.rfSubClient()
	opts := a.rfStreamOptions()

	go func() {
		if cfg.AISegmentation && !alreadySeg {
			segKey := ""
			if profileDir != "" {
				segKey = readfrog.SegmentationCacheKey(req.platform, req.videoID, req.trackKey, req.vctx.Lang, workCues)
			}
			if segCached, ok := readfrog.LoadCachedSegmentation(profileDir, segKey); ok && len(segCached) > 0 {
				workCues = segCached
			} else if !readfrog.NeedsAISegmentation(workCues, req.vctx.Lang) {
				if optCues := readfrog.OptimizeSubtitles(workCues, req.vctx.Lang); len(optCues) > 0 {
					workCues = optCues
				}
				if profileDir != "" && segKey != "" {
					_ = readfrog.SaveCachedSegmentation(profileDir, segKey, workCues)
				}
			} else {
				if req.isCurrent() {
					req.onStatus("Read Frog 正在智能断句…")
				}
				seg, _ := cl.SegmentCues(req.ctx, opts, req.vctx.Lang, workCues, func(msg string) {
					if req.isCurrent() {
						req.onStatus(msg)
					}
				})
				if !req.isCurrent() || req.ctx.Err() != nil {
					return
				}
				if len(seg) > 0 {
					workCues = seg
					if profileDir != "" && segKey != "" {
						_ = readfrog.SaveCachedSegmentation(profileDir, segKey, workCues)
					}
				}
			}
		}

		translations := rfFillTargetSelf(workCues, initialTrans, targetLang)
		if !req.isCurrent() || req.ctx.Err() != nil {
			return
		}
		req.onCues(rfBuildBilingual(workCues, translations))

		if rfAllCuesTranslated(workCues, translations) {
			if profileDir != "" {
				_ = readfrog.SaveCachedTranslation(profileDir, diskKey, workCues, translations)
			}
			req.onStatus("")
			req.onFullDone(rfBuildBilingual(workCues, translations))
			return
		}

		vctx := req.vctx
		sumKey := ""
		if cfg.ContextAware && strings.TrimSpace(vctx.Summary) == "" && profileDir != "" {
			sumKey = readfrog.ContextSummaryCacheKey(req.platform, req.videoID, vctx.Title, workCues)
			if sumCached, ok := readfrog.LoadCachedContextSummary(profileDir, sumKey); ok && strings.TrimSpace(sumCached) != "" {
				vctx.Summary = sumCached
			}
		}

		if cfg.ContextAware && strings.TrimSpace(vctx.Summary) == "" {
			req.onStatus("Read Frog 正在分析视频上下文…")
		} else {
			req.onStatus("Read Frog 正在翻译字幕…")
		}

		var (
			sched        *readfrog.SubtitleScheduler
			errOnce      sync.Once
			saveMu       sync.Mutex
			lastSave     time.Time
			saveInFlight bool
		)
		sched = readfrog.NewSubtitleScheduler(cl, opts, targetLang, vctx, workCues, translations, cfg, func(_ []int, _ []string) {
			if !req.isCurrent() || req.ctx.Err() != nil {
				return
			}
			snap := rfFillTargetSelf(workCues, sched.TranslationsSnapshot(), targetLang)
			bi := rfBuildBilingual(workCues, snap)
			allDone := rfAllCuesTranslated(workCues, snap)
			if allDone {
				if profileDir != "" {
					saveMu.Lock()
					_ = readfrog.SaveCachedTranslation(profileDir, diskKey, workCues, snap)
					saveMu.Unlock()
				}
				req.onCues(bi)
				req.onStatus("")
				req.onFullDone(bi)
				return
			}
			if profileDir != "" {
				saveMu.Lock()
				shouldSave := !saveInFlight && time.Since(lastSave) >= 1500*time.Millisecond
				if shouldSave {
					saveInFlight = true
					lastSave = time.Now()
					cuesCopy := append([]readfrog.RawCue(nil), workCues...)
					snapCopy := append([]string(nil), snap...)
					go func() {
						_ = readfrog.SaveCachedTranslation(profileDir, diskKey, cuesCopy, snapCopy)
						saveMu.Lock()
						saveInFlight = false
						saveMu.Unlock()
					}()
				}
				saveMu.Unlock()
			}
			req.onCues(bi)
			if sched.PendingInWindow() == 0 {
				req.onStatus("")
			}
		}, func(err error) {
			if err == nil || req.ctx.Err() != nil || !req.isCurrent() {
				return
			}
			errOnce.Do(func() {
				req.onError(err)
			})
		})
		if cfg.ContextAware && profileDir != "" && sumKey != "" {
			sched.OnSummaryReady = func(summary string) {
				if strings.TrimSpace(summary) == "" {
					return
				}
				_ = readfrog.SaveCachedContextSummary(profileDir, sumKey, summary)
			}
		}
		req.onSched(sched)
		sched.UpdatePlayhead(req.playheadMs, req.playbackRate)
		sched.Start(req.ctx)
		if !req.isCurrent() || req.ctx.Err() != nil {
			sched.Close()
			return
		}
		if sched.PendingInWindow() == 0 {
			req.onStatus("")
		} else {
			req.onStatus("Read Frog 正在翻译字幕…")
		}
	}()
}

func (a *app) rfTranslateYTCuesAsync(yp *ytPlayer, cues []yt.SubtitleCue, trackLang string, gen int, force bool) {
	y := a.yt
	if y == nil || yp == nil || len(cues) == 0 || !a.rfHasTranslationEngine() {
		return
	}
	if !force && (!a.rfCanUseHostedTranslate() || !a.rfPluginActiveFor("youtube")) {
		return
	}
	if force && a.rfConfig().Style.DisplayMode == readfrog.DisplayOriginalOnly {
		a.rfTouchConfig()
		a.rf.cfg.Style.DisplayMode = readfrog.DisplayBilingual
	}
	a.rfStopYTSession(yp)
	ctx, cancel := context.WithCancel(context.Background())
	yp.rfCancel = cancel
	yp.rfStatus = "Read Frog 正在准备翻译…"
	yp.rfErr = ""

	targetLang := a.rfTargetLang()
	vctx := ytVideoContext(yp, trackLang)
	cfg := a.rfConfig().Normalized()
	engineID, model, reasoning := a.rfEngineIdentity()
	cacheKey := fmt.Sprintf("yt-tr:%s:%s:%s:%s:%s:%s:%s:%v:%v:%v:%s",
		yp.video.ID, trackLang, targetLang, engineID, model, reasoning, cfg.PromptPreset, cfg.AISegmentation, cfg.ContextAware, cfg.IsFilterNoise(), cfg.CustomSystemPrompt)
	if cached, ok := a.rf.ytCache[cacheKey]; ok && len(cached) > 0 {
		cancel()
		yp.rfCancel = nil
		yp.rfStatus = ""
		yp.subCues = append([]yt.SubtitleCue(nil), cached[0].cues...)
		return
	}

	rawCues := ytCuesToRaw(cues)
	playheadMs := yp.at().Milliseconds()
	rate := a.speedOf(modeYouTube)
	isCurrent := func() bool {
		return ctx.Err() == nil && a.yt == y && y.player == yp && yp.subGen == gen
	}

	a.rfRunScheduledTranslation(rfSchedReq{
		ctx:          ctx,
		cancel:       cancel,
		platform:     "youtube",
		videoID:      yp.video.ID,
		trackKey:     trackLang,
		targetLang:   targetLang,
		vctx:         vctx,
		cues:         rawCues,
		playheadMs:   playheadMs,
		playbackRate: rate,
		isCurrent:    isCurrent,
		onSched: func(sched *readfrog.SubtitleScheduler) {
			a.post(func() {
				if isCurrent() {
					yp.rfSched = sched
				} else {
					sched.Close()
				}
			})
		},
		onStatus: func(msg string) {
			a.post(func() {
				if isCurrent() {
					yp.rfStatus = msg
				}
			})
		},
		onCues: func(bi []rfBilingualCue) {
			converted := bilingualToYTCues(bi)
			a.post(func() {
				if isCurrent() {
					yp.subCues = converted
				}
			})
		},
		onFullDone: func(bi []rfBilingualCue) {
			converted := bilingualToYTCues(bi)
			a.post(func() {
				if !isCurrent() {
					return
				}
				yp.rfStatus = ""
				yp.rfLoading = false
				if len(converted) > 0 {
					yp.subCues = converted
					rfPutYTCache(&a.rf.ytCache, cacheKey, converted)
				}
			})
		},
		onError: func(terr error) {
			a.post(func() {
				if !isCurrent() {
					return
				}
				yp.rfStatus = ""
				yp.rfLoading = false
				yp.rfErr = terr.Error()
				a.toast = "Read Frog 翻译失败：" + terr.Error()
			})
		},
	})
}

func (a *app) rfTranslateBiliCuesAsync(bp *biliPlayer, cues []bili.SubtitleCue, trackLang string, gen int, force bool) {
	b := a.bili
	if b == nil || bp == nil || len(cues) == 0 || !a.rfHasTranslationEngine() {
		return
	}
	if !force && (!a.rfCanUseHostedTranslate() || !a.rfPluginActiveFor("bilibili")) {
		return
	}
	if force && a.rfConfig().Style.DisplayMode == readfrog.DisplayOriginalOnly {
		a.rfTouchConfig()
		a.rf.cfg.Style.DisplayMode = readfrog.DisplayBilingual
	}
	a.rfStopBiliSession(bp)
	ctx, cancel := context.WithCancel(context.Background())
	bp.rfCancel = cancel
	bp.rfStatus = "Read Frog 正在准备翻译…"
	bp.rfErr = ""

	targetLang := a.rfTargetLang()
	vctx := biliVideoContext(bp, trackLang)
	cfg := a.rfConfig().Normalized()
	engineID, model, reasoning := a.rfEngineIdentity()
	cacheKey := fmt.Sprintf("bili-tr:%s:%d:%s:%s:%s:%s:%s:%s:%v:%v:%v:%s",
		bp.video.BVID, bp.currentCID(), trackLang, targetLang, engineID, model, reasoning, cfg.PromptPreset, cfg.AISegmentation, cfg.ContextAware, cfg.IsFilterNoise(), cfg.CustomSystemPrompt)
	if cached, ok := a.rf.biliCache[cacheKey]; ok && len(cached) > 0 {
		cancel()
		bp.rfCancel = nil
		bp.rfStatus = ""
		bp.subCues = append([]bili.SubtitleCue(nil), cached[0].cues...)
		bp.subTrans = append([]string(nil), cached[0].trans...)
		return
	}

	rawCues := biliCuesToRaw(cues)
	playheadMs := bp.at().Milliseconds()
	rate := a.speedOf(modeBili)
	isCurrent := func() bool {
		return ctx.Err() == nil && a.bili == b && b.player == bp && bp.subGen == gen
	}

	a.rfRunScheduledTranslation(rfSchedReq{
		ctx:          ctx,
		cancel:       cancel,
		platform:     "bilibili",
		videoID:      bp.video.BVID,
		trackKey:     fmt.Sprintf("%d:%s", bp.currentCID(), trackLang),
		targetLang:   targetLang,
		vctx:         vctx,
		cues:         rawCues,
		playheadMs:   playheadMs,
		playbackRate: rate,
		isCurrent:    isCurrent,
		onSched: func(sched *readfrog.SubtitleScheduler) {
			a.post(func() {
				if isCurrent() {
					bp.rfSched = sched
				} else {
					sched.Close()
				}
			})
		},
		onStatus: func(msg string) {
			a.post(func() {
				if isCurrent() {
					bp.rfStatus = msg
				}
			})
		},
		onCues: func(bi []rfBilingualCue) {
			outCues, outTrans := bilingualToBiliCues(bi)
			a.post(func() {
				if isCurrent() {
					bp.subCues = outCues
					bp.subTrans = outTrans
				}
			})
		},
		onFullDone: func(bi []rfBilingualCue) {
			outCues, outTrans := bilingualToBiliCues(bi)
			a.post(func() {
				if !isCurrent() {
					return
				}
				bp.rfStatus = ""
				bp.rfLoading = false
				if len(outCues) > 0 {
					bp.subCues = outCues
					bp.subTrans = outTrans
					rfPutBiliCache(&a.rf.biliCache, cacheKey, outCues, outTrans)
				}
			})
		},
		onError: func(terr error) {
			a.post(func() {
				if !isCurrent() {
					return
				}
				bp.rfStatus = ""
				bp.rfLoading = false
				bp.rfErr = terr.Error()
				a.toast = "Read Frog 翻译失败：" + terr.Error()
			})
		},
	})
}

func (a *app) rfTranslateTTCues(s *slot, trackURL string, cues []tiktok.SubtitleCue, trackLang string, force bool) {
	if s == nil || len(cues) == 0 || !a.rfHasTranslationEngine() {
		return
	}
	if !force && (!a.rfCanUseHostedTranslate() || !a.rfPluginActiveFor("tiktok")) {
		return
	}
	if force && a.rfConfig().Style.DisplayMode == readfrog.DisplayOriginalOnly {
		a.rfTouchConfig()
		a.rf.cfg.Style.DisplayMode = readfrog.DisplayBilingual
	}

	targetLang := a.rfTargetLang()
	cfg := a.rfConfig().Normalized()
	engineID, model, reasoning := a.rfEngineIdentity()
	cacheKey := fmt.Sprintf("tt-tr:%s:%s:%s:%s:%s:%s:%s:%v:%v:%v:%s",
		s.v.ID, trackURL, targetLang, engineID, model, reasoning, cfg.PromptPreset, cfg.AISegmentation, cfg.ContextAware, cfg.IsFilterNoise(), cfg.CustomSystemPrompt)
	if raw, trans, ok := rfGetTTCache(a, cacheKey); ok {
		s.subRawCues = raw
		s.subTransCues = trans
		s.subTranslating = false
		s.subTransFailed = false
		return
	}

	a.rfStopTTSession(s)
	ctx, cancel := context.WithCancel(context.Background())
	gen := rfStartTTJob(a, s, cancel, "Read Frog 正在准备翻译…")
	s.subTranslating = true
	s.subTransFailed = false
	vctx := ttVideoContext(s, trackLang)
	rawCues := ttCuesToRaw(cues)
	playheadMs := s.at().Milliseconds()
	rate := a.speedOf(modeTikTok)
	isCurrent := func() bool {
		return ctx.Err() == nil && rfTTJobCurrent(s, gen) && s.subLoadedURL == trackURL
	}

	a.rfRunScheduledTranslation(rfSchedReq{
		ctx:          ctx,
		cancel:       cancel,
		platform:     "tiktok",
		videoID:      s.v.ID,
		trackKey:     trackURL,
		targetLang:   targetLang,
		vctx:         vctx,
		cues:         rawCues,
		playheadMs:   playheadMs,
		playbackRate: rate,
		isCurrent:    isCurrent,
		onSched: func(sched *readfrog.SubtitleScheduler) {
			if rfTTJobCurrent(s, gen) {
				rfSetTTSched(s, gen, sched)
			} else {
				sched.Close()
			}
		},
		onStatus: func(msg string) {
			rfSetTTStatus(s, gen, msg)
			a.post(func() {})
		},
		onCues: func(bi []rfBilingualCue) {
			rawPart, transPart := bilingualToTTCues(bi)
			a.post(func() {
				if !isCurrent() {
					return
				}
				s.subRawCues = rawPart
				s.subTransCues = transPart
			})
		},
		onFullDone: func(bi []rfBilingualCue) {
			rawFinal, transFinal := bilingualToTTCues(bi)
			a.post(func() {
				if !isCurrent() {
					return
				}
				rfSetTTStatus(s, gen, "")
				s.subTranslating = false
				s.subTransFailed = false
				if len(rawFinal) > 0 {
					s.subRawCues = rawFinal
					s.subTransCues = transFinal
					rfPutTTCache(a, cacheKey, rawFinal, transFinal)
				}
			})
		},
		onError: func(terr error) {
			a.post(func() {
				if !isCurrent() {
					return
				}
				rfSetTTStatus(s, gen, "")
				s.subTranslating = false
				s.subTransFailed = true
				a.toast = "Read Frog 翻译失败：" + terr.Error()
			})
		},
	})
}

func (a *app) rfStopYTSession(yp *ytPlayer) {
	if yp == nil {
		return
	}
	if yp.rfCancel != nil {
		yp.rfCancel()
		yp.rfCancel = nil
	}
	if yp.rfSched != nil {
		yp.rfSched.Close()
		yp.rfSched = nil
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
	if !a.rfPluginEnabled() {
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
	wantTrans := !a.subTranslateOff && a.rfHasTranslationEngine()
	cfg := a.rfConfig().Normalized()
	engineID, model, reasoning := a.rfEngineIdentity()
	cacheKey := fmt.Sprintf("yt:%s:%s:%s:%s:%s:%v:%v:%v:%v",
		yp.video.ID, targetLang, engineID, model, reasoning, wantTrans, cfg.AISegmentation, cfg.ContextAware, cfg.IsFilterNoise())
	if cached, ok := a.rf.ytCache[cacheKey]; ok && len(cached) > 0 {
		yp.rfActive = true
		yp.subCues = append([]yt.SubtitleCue(nil), cached[0].cues...)
		a.toast = "已加载 Read Frog 缓存字幕"
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	yp.rfCancel = cancel
	yp.rfActive = true
	yp.rfLoading = true
	yp.rfStatus = "Read Frog 正在准备云端字幕…"
	yp.rfErr = ""

	videoID := yp.video.ID
	videoURL := readfrog.CanonicalYouTubeURL(videoID)
	durSec := int(math.Ceil(yp.duration().Seconds()))
	clCloud := a.rfCloudClient()
	profileDir := a.rfProfileDir()
	transcriptKey := readfrog.TranscriptCacheKey("youtube", videoID, "")

	go func() {
		var subs *readfrog.TranscriptSubtitles
		if cachedSub, ok := readfrog.LoadCachedTranscript(profileDir, transcriptKey); ok && cachedSub != nil && len(cachedSub.Segments) > 0 {
			subs = cachedSub
		} else {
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

			var err error
			subs, err = clCloud.RequestVideoSubtitles(ctx, videoURL, durSec, "", func(msg string) {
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
			if profileDir != "" && subs != nil && len(subs.Segments) > 0 {
				_ = readfrog.SaveCachedTranscript(profileDir, transcriptKey, subs)
			}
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
		var playheadMs int64
		var rate float64
		a.call(func() {
			if a.yt == y && y.player == yp && yp.subGen == gen {
				yp.subCues = cues
				vctx = ytVideoContext(yp, subs.DetectedLanguage)
				playheadMs = yp.at().Milliseconds()
				rate = a.speedOf(modeYouTube)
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
		isCurrent := func() bool {
			return ctx.Err() == nil && a.yt == y && y.player == yp && yp.subGen == gen
		}
		a.rfRunScheduledTranslation(rfSchedReq{
			ctx:          ctx,
			cancel:       cancel,
			platform:     "youtube",
			videoID:      videoID,
			trackKey:     "cloud-asr",
			targetLang:   targetLang,
			vctx:         vctx,
			cues:         ytCuesToRaw(cues),
			playheadMs:   playheadMs,
			playbackRate: rate,
			isCurrent:    isCurrent,
			onSched: func(sched *readfrog.SubtitleScheduler) {
				a.post(func() {
					if isCurrent() {
						yp.rfSched = sched
					} else {
						sched.Close()
					}
				})
			},
			onStatus: func(msg string) {
				a.post(func() {
					if isCurrent() {
						yp.rfStatus = msg
					}
				})
			},
			onCues: func(bi []rfBilingualCue) {
				converted := bilingualToYTCues(bi)
				a.post(func() {
					if isCurrent() {
						yp.subCues = converted
					}
				})
			},
			onFullDone: func(bi []rfBilingualCue) {
				converted := bilingualToYTCues(bi)
				a.post(func() {
					if !isCurrent() {
						return
					}
					yp.rfLoading = false
					yp.rfStatus = ""
					if len(converted) > 0 {
						yp.subCues = converted
						rfPutYTCache(&a.rf.ytCache, cacheKey, converted)
					}
				})
			},
			onError: func(terr error) {
				a.post(func() {
					if !isCurrent() {
						return
					}
					yp.rfLoading = false
					yp.rfStatus = ""
					yp.rfErr = terr.Error()
					a.toast = "Read Frog 翻译失败，已保留原文字幕：" + terr.Error()
				})
			},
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
	if bp.rfSched != nil {
		bp.rfSched.Close()
		bp.rfSched = nil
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
	if !a.rfPluginEnabled() {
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
	wantTrans := !a.subTranslateOff && a.rfHasTranslationEngine()
	cfg := a.rfConfig().Normalized()
	engineID, model, reasoning := a.rfEngineIdentity()
	cacheKey := fmt.Sprintf("bili:%s:%d:%s:%s:%s:%s:%v:%v:%v:%v",
		bp.video.BVID, cid, targetLang, engineID, model, reasoning, wantTrans, cfg.AISegmentation, cfg.ContextAware, cfg.IsFilterNoise())
	if cached, ok := a.rf.biliCache[cacheKey]; ok && len(cached) > 0 {
		bp.rfActive = true
		bp.subCues = append([]bili.SubtitleCue(nil), cached[0].cues...)
		bp.subTrans = append([]string(nil), cached[0].trans...)
		a.toast = "已加载 Read Frog 缓存字幕"
		return
	}

	ctx, cancel := context.WithCancel(context.Background())
	bp.rfCancel = cancel
	bp.rfActive = true
	bp.rfLoading = true
	bp.rfStatus = "Read Frog 正在准备云端字幕…"
	bp.rfErr = ""

	videoURL := readfrog.CanonicalBilibiliURL(bp.video.BVID, partNum)
	mediaID := strconv.FormatInt(cid, 10)
	durSec := int(math.Ceil(bp.duration().Seconds()))
	clCloud := a.rfCloudClient()
	profileDir := a.rfProfileDir()
	transcriptKey := readfrog.TranscriptCacheKey("bilibili", bp.video.BVID, mediaID)

	go func() {
		var subs *readfrog.TranscriptSubtitles
		if cachedSub, ok := readfrog.LoadCachedTranscript(profileDir, transcriptKey); ok && cachedSub != nil && len(cachedSub.Segments) > 0 {
			subs = cachedSub
		} else {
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

			var err error
			subs, err = clCloud.RequestVideoSubtitles(ctx, videoURL, durSec, mediaID, func(msg string) {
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
			if profileDir != "" && subs != nil && len(subs.Segments) > 0 {
				_ = readfrog.SaveCachedTranscript(profileDir, transcriptKey, subs)
			}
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
		var playheadMs int64
		var rate float64
		a.call(func() {
			if a.bili == b && b.player == bp && bp.subGen == gen {
				bp.subCues = cues
				bp.subTrans = nil
				vctx = biliVideoContext(bp, subs.DetectedLanguage)
				playheadMs = bp.at().Milliseconds()
				rate = a.speedOf(modeBili)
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
		isCurrent := func() bool {
			return ctx.Err() == nil && a.bili == b && b.player == bp && bp.subGen == gen
		}
		a.rfRunScheduledTranslation(rfSchedReq{
			ctx:          ctx,
			cancel:       cancel,
			platform:     "bilibili",
			videoID:      bp.video.BVID,
			trackKey:     mediaID + ":cloud-asr",
			targetLang:   targetLang,
			vctx:         vctx,
			cues:         biliCuesToRaw(cues),
			playheadMs:   playheadMs,
			playbackRate: rate,
			isCurrent:    isCurrent,
			onSched: func(sched *readfrog.SubtitleScheduler) {
				a.post(func() {
					if isCurrent() {
						bp.rfSched = sched
					} else {
						sched.Close()
					}
				})
			},
			onStatus: func(msg string) {
				a.post(func() {
					if isCurrent() {
						bp.rfStatus = msg
					}
				})
			},
			onCues: func(bi []rfBilingualCue) {
				outCues, outTrans := bilingualToBiliCues(bi)
				a.post(func() {
					if isCurrent() {
						bp.subCues = outCues
						bp.subTrans = outTrans
					}
				})
			},
			onFullDone: func(bi []rfBilingualCue) {
				outCues, outTrans := bilingualToBiliCues(bi)
				a.post(func() {
					if !isCurrent() {
						return
					}
					bp.rfLoading = false
					bp.rfStatus = ""
					if len(outCues) > 0 {
						bp.subCues = outCues
						bp.subTrans = outTrans
						rfPutBiliCache(&a.rf.biliCache, cacheKey, outCues, outTrans)
					}
				})
			},
			onError: func(terr error) {
				a.post(func() {
					if !isCurrent() {
						return
					}
					bp.rfLoading = false
					bp.rfStatus = ""
					bp.rfErr = terr.Error()
					a.toast = "Read Frog 翻译失败，已保留原文字幕：" + terr.Error()
				})
			},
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
	if !a.rfPluginEnabled() {
		return
	}
	if !a.rfHasTranslationEngine() {
		if canTranscribe && a.rfLoggedIn() {
			if choice(c.Key(keyPrefix+"-rf-gen"), "Read Frog AI 生成字幕", transcribeActive).Clicked() {
				if closeMenu != nil {
					closeMenu()
				}
				if onTranscribe != nil {
					onTranscribe()
				}
			}
		}
		if choice(c.Key(keyPrefix+"-rf-set"), "Read Frog 设置…", false).Clicked() {
			if closeMenu != nil {
				closeMenu()
			}
			a.openReadFrogSettings()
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
	if canTranscribe && onTranscribe != nil && a.rfLoggedIn() {
		if choice(c.Key(keyPrefix+"-rf-gen"), "Read Frog AI 生成字幕", transcribeActive).Clicked() {
			if closeMenu != nil {
				closeMenu()
			}
			onTranscribe()
		}
	}
}

func (a *app) rfPlayerExtraMenuItems(
	c *ui.Context,
	keyPrefix string,
	hasCues bool,
	closeMenu, onSummary func(),
	onExport func(bilingual bool),
) {
	if !a.rfPluginEnabled() {
		return
	}
	if hasCues && onSummary != nil && a.rfHasTranslationEngine() {
		if choice(c.Key(keyPrefix+"-rf-sum"), "Read Frog AI 视频总结", false).Clicked() {
			if closeMenu != nil {
				closeMenu()
			}
			onSummary()
		}
	}
	if hasCues && onExport != nil {
		if choice(c.Key(keyPrefix+"-rf-srt-bi"), "导出双语 SRT", false).Clicked() {
			if closeMenu != nil {
				closeMenu()
			}
			onExport(true)
		}
		if choice(c.Key(keyPrefix+"-rf-srt-tr"), "导出译文 SRT", false).Clicked() {
			if closeMenu != nil {
				closeMenu()
			}
			onExport(false)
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
	row := ui.Row(c.Key(keyPrefix + "-rf-status")).Absolute().Left(48).Right(48)
	if hasActiveCue {
		row.Top(18).AlignItems(ui.Start)
	} else {
		row.Bottom(baseBottom).AlignItems(ui.End)
	}
	row.Justify(ui.Center).PassThrough().ZIndex(18).Children(func() {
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
	if !a.rfPluginEnabled() {
		style = readfrog.DefaultSubtitleConfig().Style
	}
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
	if fam := resolveRFSubtitleFont(ts.FontFamily); fam != "" {
		el.Font(fam)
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
