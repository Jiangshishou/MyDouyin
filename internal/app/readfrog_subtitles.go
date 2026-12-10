package app

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"

	"douyin/internal/bili"
	"douyin/internal/readfrog"
	"douyin/internal/yt"
)

const (
	rfMaxSubCacheEntries = 32
	rfTranslateBatchSize = 30
)

type rfYTSubtitleCache struct {
	cues []yt.SubtitleCue
}

type rfBiliSubtitleCache struct {
	cues []bili.SubtitleCue
}

func rfIsChineseLang(lang string) bool {
	return isChineseSubtitleLang(lang)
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

func rfPutBiliCache(cache *map[string][]rfBiliSubtitleCache, key string, cues []bili.SubtitleCue) {
	if *cache == nil {
		*cache = make(map[string][]rfBiliSubtitleCache)
	}
	if len(*cache) >= rfMaxSubCacheEntries {
		for k := range *cache {
			delete(*cache, k)
			break
		}
	}
	cp := make([]bili.SubtitleCue, len(cues))
	copy(cp, cues)
	(*cache)[key] = []rfBiliSubtitleCache{{cues: cp}}
}

func (a *app) rfTranslateYTCues(ctx context.Context, cues []yt.SubtitleCue, targetLang string) ([]yt.SubtitleCue, error) {
	if len(cues) == 0 || !a.rfCanUseHostedTranslate() {
		return cues, nil
	}
	cl := a.rfClient()
	modelID := strings.TrimSpace(a.rf.session.SelectedModel)
	out := append([]yt.SubtitleCue(nil), cues...)

	var indices []int
	var lines []string
	for i, c := range out {
		txt := strings.TrimSpace(c.Text)
		if txt == "" || rfTextMostlyTarget(txt, targetLang) {
			out[i].Translated = txt
			continue
		}
		indices = append(indices, i)
		lines = append(lines, txt)
	}
	if len(lines) == 0 {
		return out, nil
	}

	for start := 0; start < len(lines); start += rfTranslateBatchSize {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		end := min(len(lines), start+rfTranslateBatchSize)
		var preceding []string
		if start > 0 {
			pStart := max(0, start-2)
			preceding = lines[pStart:start]
		}
		translated, err := cl.TranslateLines(ctx, targetLang, modelID, preceding, lines[start:end])
		if err != nil {
			return nil, err
		}
		for j, tr := range translated {
			out[indices[start+j]].Translated = strings.TrimSpace(tr)
		}
	}
	return out, nil
}

func (a *app) rfTranslateBiliCues(ctx context.Context, cues []bili.SubtitleCue, targetLang string, bilingual bool) ([]bili.SubtitleCue, error) {
	if len(cues) == 0 || !a.rfCanUseHostedTranslate() {
		return cues, nil
	}
	cl := a.rfClient()
	modelID := strings.TrimSpace(a.rf.session.SelectedModel)
	out := append([]bili.SubtitleCue(nil), cues...)

	var indices []int
	var lines []string
	for i, c := range out {
		txt := strings.TrimSpace(c.Text)
		if txt == "" || rfTextMostlyTarget(txt, targetLang) {
			continue
		}
		indices = append(indices, i)
		lines = append(lines, txt)
	}
	if len(lines) == 0 {
		return out, nil
	}

	for start := 0; start < len(lines); start += rfTranslateBatchSize {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		end := min(len(lines), start+rfTranslateBatchSize)
		var preceding []string
		if start > 0 {
			pStart := max(0, start-2)
			preceding = lines[pStart:start]
		}
		translated, err := cl.TranslateLines(ctx, targetLang, modelID, preceding, lines[start:end])
		if err != nil {
			return nil, err
		}
		for j, tr := range translated {
			idx := indices[start+j]
			tr = strings.TrimSpace(tr)
			orig := strings.TrimSpace(out[idx].Text)
			if tr == "" || tr == orig {
				continue
			}
			if bilingual {
				out[idx].Text = tr + "\n" + orig
			} else {
				out[idx].Text = tr
			}
		}
	}
	return out, nil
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
		a.openAISubSettings()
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

	targetLang := a.subtitleTranslateTarget()
	wantTrans := !a.subTranslateOff
	cacheKey := fmt.Sprintf("yt:%s:%s:%v", yp.video.ID, targetLang, wantTrans)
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
	cl := a.rfClient()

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

		a.post(func() {
			if a.yt != y || y.player != yp || yp.subGen != gen {
				return
			}
			yp.subCues = cues
			if !wantTrans || rfIsChineseLang(subs.DetectedLanguage) || len(cues) == 0 {
				yp.rfLoading = false
				yp.rfStatus = ""
				rfPutYTCache(&a.rf.ytCache, cacheKey, cues)
				return
			}
			yp.rfStatus = "Read Frog 正在翻译生成双语字幕…"
		})

		if !wantTrans || rfIsChineseLang(subs.DetectedLanguage) || len(cues) == 0 {
			return
		}
		translated, terr := a.rfTranslateYTCues(ctx, cues, targetLang)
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
		a.openAISubSettings()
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
	bp.subLoading = false
	bp.subGen++
	gen := bp.subGen

	partNum := max(1, bp.partIdx+1)
	targetLang := a.subtitleTranslateTarget()
	wantTrans := !a.subTranslateOff
	cacheKey := fmt.Sprintf("bili:%s:%d:%s:%v", bp.video.BVID, cid, targetLang, wantTrans)
	if cached, ok := a.rf.biliCache[cacheKey]; ok && len(cached) > 0 {
		bp.rfActive = true
		bp.subCues = append([]bili.SubtitleCue(nil), cached[0].cues...)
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
	cl := a.rfClient()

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

		a.post(func() {
			if a.bili != b || b.player != bp || bp.subGen != gen {
				return
			}
			bp.subCues = cues
			if !wantTrans || rfIsChineseLang(subs.DetectedLanguage) || len(cues) == 0 {
				bp.rfLoading = false
				bp.rfStatus = ""
				rfPutBiliCache(&a.rf.biliCache, cacheKey, cues)
				return
			}
			bp.rfStatus = "Read Frog 正在翻译生成双语字幕…"
		})

		if !wantTrans || rfIsChineseLang(subs.DetectedLanguage) || len(cues) == 0 {
			return
		}
		translated, terr := a.rfTranslateBiliCues(ctx, cues, targetLang, true)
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
			bp.subCues = translated
			rfPutBiliCache(&a.rf.biliCache, cacheKey, translated)
		})
	}()
}
