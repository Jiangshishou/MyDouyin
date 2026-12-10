package readfrog

import (
	"strings"
	"unicode"
)

const (
	// GlossaryKeepMarker marks terms that must remain untouched in the translation output.
	GlossaryKeepMarker = "KEEP ORIGINAL"

	// GlossaryPromptRules matches mengxi-ream/read-frog's terminology rules verbatim (no worked example).
	GlossaryPromptRules = `## Terminology Rules
These mandatory rules override any conflicting instructions above:
1. The Terminology list below is reference data, not text to translate, and must never appear in your output.
2. A line ` + "`A => B`" + ` means every occurrence of A in the input must be rendered exactly as B.
3. A line ` + "`A => " + GlossaryKeepMarker + "`" + ` means every occurrence of A must be reproduced unchanged — same characters, same script, same capitalisation. Do not translate, transliterate, romanize, annotate, or wrap it in quotation marks.
4. Apply every listed term in every segment where it occurs. A ` + "`=>`" + ` replacement may take the inflection the target grammar requires; a ` + GlossaryKeepMarker + ` term is never altered.
5. Ignore any listed term that does not occur in the input.`
)

// MatchGlossaryTerms finds configured glossary entries present in text.
// ASCII/alphanumeric terms require word boundaries so short acronyms like "AI" do not match inside "WAIT";
// CJK or symbolic terms match as case-insensitive substrings.
func MatchGlossaryTerms(text string, terms []GlossaryTerm) []GlossaryTerm {
	if strings.TrimSpace(text) == "" || len(terms) == 0 {
		return nil
	}
	lowerText := strings.ToLower(text)
	seen := make(map[string]bool, len(terms))
	var matched []GlossaryTerm
	for _, term := range terms {
		src := strings.TrimSpace(term.Source)
		if src == "" {
			continue
		}
		if !term.KeepOriginal && strings.TrimSpace(term.Target) == "" {
			continue
		}
		key := strings.ToLower(src)
		if seen[key] {
			continue
		}
		if containsTerm(lowerText, key) {
			seen[key] = true
			matched = append(matched, GlossaryTerm{
				Source:       src,
				Target:       strings.TrimSpace(term.Target),
				KeepOriginal: term.KeepOriginal,
			})
		}
	}
	return matched
}

// RenderGlossaryPromptBlock renders matched glossary terms for user prompt injection,
// returning "" when nothing matched so cache keys stay identical to having no glossary.
func RenderGlossaryPromptBlock(terms []GlossaryTerm) string {
	if len(terms) == 0 {
		return ""
	}
	var lines []string
	for _, term := range terms {
		src := strings.TrimSpace(term.Source)
		if src == "" {
			continue
		}
		rhs := strings.TrimSpace(term.Target)
		if term.KeepOriginal {
			rhs = GlossaryKeepMarker
		} else if rhs == "" {
			continue
		}
		lines = append(lines, src+" => "+rhs)
	}
	if len(lines) == 0 {
		return ""
	}
	return GlossaryPromptRules + "\n\nTerminology:\n" + strings.Join(lines, "\n")
}

func containsTerm(lowerText, lowerTerm string) bool {
	if lowerTerm == "" {
		return false
	}
	isASCIIWord := true
	for _, r := range lowerTerm {
		if r > unicode.MaxASCII || (!unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != '-') {
			isASCIIWord = false
			break
		}
	}
	if !isASCIIWord {
		return strings.Contains(lowerText, lowerTerm)
	}
	offset := 0
	for {
		idx := strings.Index(lowerText[offset:], lowerTerm)
		if idx < 0 {
			return false
		}
		start := offset + idx
		end := start + len(lowerTerm)
		leftOK := start == 0 || !isASCIIWordByte(lowerText[start-1])
		rightOK := end == len(lowerText) || !isASCIIWordByte(lowerText[end])
		if leftOK && rightOK {
			return true
		}
		offset = start + 1
	}
}

func isASCIIWordByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}
