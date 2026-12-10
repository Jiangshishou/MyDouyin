package readfrog

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	cacheDirName     = "readfrog-cache"
	maxCacheFiles    = 200
	cacheFormatVerV1 = "v1"
)

// CachedTranslation stores segmented source cues and incremental translated strings on disk.
type CachedTranslation struct {
	Version      string   `json:"version"`
	Key          string   `json:"key"`
	Cues         []RawCue `json:"cues"`
	Translations []string `json:"translations"`
	UpdatedAt    int64    `json:"updatedAt"`
}

// CachedTranscript stores cloud ASR segments for reuse without re-consuming transcript minutes.
type CachedTranscript struct {
	Version    string              `json:"version"`
	Key        string              `json:"key"`
	Transcript TranscriptSubtitles `json:"transcript"`
	UpdatedAt  int64               `json:"updatedAt"`
}

// CachedSummary stores an AI-generated full video summary on disk.
type CachedSummary struct {
	Version   string `json:"version"`
	Key       string `json:"key"`
	Summary   string `json:"summary"`
	UpdatedAt int64  `json:"updatedAt"`
}

// CachedSegmentation stores AI-segmented source cues on disk for reuse across translation configs.
type CachedSegmentation struct {
	Version   string   `json:"version"`
	Key       string   `json:"key"`
	Cues      []RawCue `json:"cues"`
	UpdatedAt int64    `json:"updatedAt"`
}

// CachedContextSummary stores the short context-aware summary on disk for translation reuse.
type CachedContextSummary struct {
	Version   string `json:"version"`
	Key       string `json:"key"`
	Summary   string `json:"summary"`
	UpdatedAt int64  `json:"updatedAt"`
}

// TranslationCacheKey builds a deterministic SHA-256 cache key matching Read Frog's key inputs
// (only changing on glossary terms when glossary is enabled).
func TranslationCacheKey(platform, videoID, trackKey, targetLang, engineID, model, reasoning string, cfg SubtitleConfig, cues []RawCue) string {
	cfg = cfg.Normalized()
	h := sha256.New()
	writePart := func(parts ...string) {
		for _, p := range parts {
			h.Write([]byte(p))
			h.Write([]byte{0})
		}
	}
	writePart(
		cacheFormatVerV1,
		"tr",
		platform,
		videoID,
		trackKey,
		targetLang,
		engineID,
		model,
		reasoning,
		cfg.PromptPreset,
		fmt.Sprintf("%t:%t:%t", cfg.AISegmentation, cfg.ContextAware, cfg.IsFilterNoise()),
	)
	if cfg.PromptPreset == PromptCustom {
		writePart(cfg.CustomSystemPrompt, cfg.CustomUserPrompt)
	}
	if cfg.GlossaryEnabled && len(cfg.Glossary) > 0 {
		for _, g := range cfg.Glossary {
			writePart(g.Source, g.Target, fmt.Sprintf("%t", g.KeepOriginal))
		}
	}
	for _, c := range cues {
		writePart(fmt.Sprintf("%d:%d:%s", c.StartMs, c.EndMs, c.Text))
	}
	return "tr-" + hex.EncodeToString(h.Sum(nil))[:24]
}

// TranscriptCacheKey builds a SHA-256 key for cloud audio transcription output.
func TranscriptCacheKey(platform, videoID, partKey string) string {
	h := sha256.New()
	h.Write([]byte(cacheFormatVerV1))
	h.Write([]byte{0})
	h.Write([]byte("asr"))
	h.Write([]byte{0})
	h.Write([]byte(platform))
	h.Write([]byte{0})
	h.Write([]byte(videoID))
	h.Write([]byte{0})
	h.Write([]byte(partKey))
	return "asr-" + hex.EncodeToString(h.Sum(nil))[:24]
}

// SummaryCacheKey builds a SHA-256 key for a full video summary.
func SummaryCacheKey(platform, videoID, targetLang, engineID, model, reasoning string, cues []RawCue) string {
	h := sha256.New()
	h.Write([]byte(cacheFormatVerV1))
	h.Write([]byte{0})
	h.Write([]byte("sum"))
	h.Write([]byte{0})
	for _, p := range []string{platform, videoID, targetLang, engineID, model, reasoning} {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	for _, c := range cues {
		h.Write([]byte(c.Text))
		h.Write([]byte{0})
	}
	return "sum-" + hex.EncodeToString(h.Sum(nil))[:24]
}

// SegmentationCacheKey builds a deterministic SHA-256 key for AI-segmented cues.
func SegmentationCacheKey(platform, videoID, trackKey, lang string, cues []RawCue) string {
	h := sha256.New()
	writePart := func(p string) {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	writePart(cacheFormatVerV1)
	writePart("seg")
	writePart(platform)
	writePart(videoID)
	writePart(trackKey)
	writePart(lang)
	for _, c := range cues {
		writePart(fmt.Sprintf("%d:%d:%s", c.StartMs, c.EndMs, c.Text))
	}
	return "seg-" + hex.EncodeToString(h.Sum(nil))[:24]
}

// ContextSummaryCacheKey builds a deterministic SHA-256 key for short context-aware summaries.
func ContextSummaryCacheKey(platform, videoID, title string, cues []RawCue) string {
	h := sha256.New()
	writePart := func(p string) {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	writePart(cacheFormatVerV1)
	writePart("ctxsum")
	writePart(platform)
	writePart(videoID)
	writePart(title)
	for _, c := range cues {
		writePart(c.Text)
	}
	return "ctxsum-" + hex.EncodeToString(h.Sum(nil))[:24]
}

func cacheFilePath(profileDir, key string) string {
	if strings.TrimSpace(profileDir) == "" || strings.TrimSpace(key) == "" {
		return ""
	}
	return filepath.Join(profileDir, cacheDirName, key+".json")
}

func LoadCachedTranslation(profileDir, key string) (*CachedTranslation, bool) {
	path := cacheFilePath(profileDir, key)
	if path == "" {
		return nil, false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	var entry CachedTranslation
	if err := json.Unmarshal(raw, &entry); err != nil || len(entry.Cues) == 0 {
		return nil, false
	}
	return &entry, true
}

func SaveCachedTranslation(profileDir, key string, cues []RawCue, translations []string) error {
	path := cacheFilePath(profileDir, key)
	if path == "" || len(cues) == 0 {
		return nil
	}
	entry := CachedTranslation{
		Version:      cacheFormatVerV1,
		Key:          key,
		Cues:         cues,
		Translations: translations,
		UpdatedAt:    time.Now().Unix(),
	}
	return writeCacheJSON(profileDir, path, entry)
}

func LoadCachedTranscript(profileDir, key string) (*TranscriptSubtitles, bool) {
	path := cacheFilePath(profileDir, key)
	if path == "" {
		return nil, false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	var entry CachedTranscript
	if err := json.Unmarshal(raw, &entry); err != nil || len(entry.Transcript.Segments) == 0 {
		return nil, false
	}
	return &entry.Transcript, true
}

func SaveCachedTranscript(profileDir, key string, sub *TranscriptSubtitles) error {
	path := cacheFilePath(profileDir, key)
	if path == "" || sub == nil || len(sub.Segments) == 0 {
		return nil
	}
	entry := CachedTranscript{
		Version:    cacheFormatVerV1,
		Key:        key,
		Transcript: *sub,
		UpdatedAt:  time.Now().Unix(),
	}
	return writeCacheJSON(profileDir, path, entry)
}

func LoadCachedSummary(profileDir, key string) (string, bool) {
	path := cacheFilePath(profileDir, key)
	if path == "" {
		return "", false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	var entry CachedSummary
	if err := json.Unmarshal(raw, &entry); err != nil || strings.TrimSpace(entry.Summary) == "" {
		return "", false
	}
	return entry.Summary, true
}

func SaveCachedSummary(profileDir, key, summary string) error {
	path := cacheFilePath(profileDir, key)
	if path == "" || strings.TrimSpace(summary) == "" {
		return nil
	}
	entry := CachedSummary{
		Version:   cacheFormatVerV1,
		Key:       key,
		Summary:   strings.TrimSpace(summary),
		UpdatedAt: time.Now().Unix(),
	}
	return writeCacheJSON(profileDir, path, entry)
}

// LoadCachedSegmentation loads previously persisted AI-segmented cues from readfrog-cache/seg-<hash>.json.
func LoadCachedSegmentation(profileDir, key string) ([]RawCue, bool) {
	path := cacheFilePath(profileDir, key)
	if path == "" {
		return nil, false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	var entry CachedSegmentation
	if err := json.Unmarshal(raw, &entry); err != nil || len(entry.Cues) == 0 {
		return nil, false
	}
	return entry.Cues, true
}

// SaveCachedSegmentation persists AI-segmented cues to readfrog-cache/seg-<hash>.json.
func SaveCachedSegmentation(profileDir, key string, cues []RawCue) error {
	path := cacheFilePath(profileDir, key)
	if path == "" || len(cues) == 0 {
		return nil
	}
	entry := CachedSegmentation{
		Version:   cacheFormatVerV1,
		Key:       key,
		Cues:      cues,
		UpdatedAt: time.Now().Unix(),
	}
	return writeCacheJSON(profileDir, path, entry)
}

// LoadCachedContextSummary loads a cached short context summary from readfrog-cache/ctxsum-<hash>.json.
func LoadCachedContextSummary(profileDir, key string) (string, bool) {
	path := cacheFilePath(profileDir, key)
	if path == "" {
		return "", false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	var entry CachedContextSummary
	if err := json.Unmarshal(raw, &entry); err != nil || strings.TrimSpace(entry.Summary) == "" {
		return "", false
	}
	return strings.TrimSpace(entry.Summary), true
}

// SaveCachedContextSummary persists a short context summary to readfrog-cache/ctxsum-<hash>.json.
func SaveCachedContextSummary(profileDir, key string, summary string) error {
	path := cacheFilePath(profileDir, key)
	if path == "" || strings.TrimSpace(summary) == "" {
		return nil
	}
	entry := CachedContextSummary{
		Version:   cacheFormatVerV1,
		Key:       key,
		Summary:   strings.TrimSpace(summary),
		UpdatedAt: time.Now().Unix(),
	}
	return writeCacheJSON(profileDir, path, entry)
}

func writeCacheJSON(profileDir, path string, v any) error {
	dir := filepath.Join(profileDir, cacheDirName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := writeFileAtomic(path, data, 0o600); err != nil {
		return err
	}
	pruneCacheDir(dir, maxCacheFiles)
	return nil
}

func pruneCacheDir(dir string, limit int) {
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) <= limit {
		return
	}
	type fileAge struct {
		path string
		mod  time.Time
	}
	var files []fileAge
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		files = append(files, fileAge{path: filepath.Join(dir, e.Name()), mod: info.ModTime()})
	}
	if len(files) <= limit {
		return
	}
	sort.Slice(files, func(i, j int) bool {
		return files[i].mod.Before(files[j].mod)
	})
	for i := 0; i < len(files)-limit; i++ {
		_ = os.Remove(files[i].path)
	}
}

// CacheStats returns the number of cached subtitle/summary files and total byte size.
func CacheStats(profileDir string) (entries int, totalBytes int64) {
	if strings.TrimSpace(profileDir) == "" {
		return 0, 0
	}
	dir := filepath.Join(profileDir, cacheDirName)
	items, err := os.ReadDir(dir)
	if err != nil {
		return 0, 0
	}
	for _, it := range items {
		if it.IsDir() || !strings.HasSuffix(it.Name(), ".json") {
			continue
		}
		if info, err := it.Info(); err == nil {
			entries++
			totalBytes += info.Size()
		}
	}
	return entries, totalBytes
}

// ClearCache removes all persisted Read Frog subtitle and summary cache files.
func ClearCache(profileDir string) error {
	if strings.TrimSpace(profileDir) == "" {
		return nil
	}
	dir := filepath.Join(profileDir, cacheDirName)
	if err := os.RemoveAll(dir); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
