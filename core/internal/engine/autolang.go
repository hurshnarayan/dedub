package engine

import (
	"slices"
	"strings"
	"sync"
)

// AutoLanguageTracker constrains automatic language detection to the user's
// chosen spoken languages and falls back to the last confident pick when a
// short or noisy clip detects outside the allowed set.
type AutoLanguageTracker struct {
	mu         sync.Mutex
	allowed    []string
	lastPicked string
}

// NewAutoLanguageTracker returns a tracker initialized with allowed language codes.
func NewAutoLanguageTracker(allowed []string) *AutoLanguageTracker {
	t := &AutoLanguageTracker{}
	t.SetAllowed(allowed)
	return t
}

// SetAllowed updates the list of languages Auto is allowed to pick among.
// Passing an empty slice restores unconstrained auto-detection.
func (t *AutoLanguageTracker) SetAllowed(codes []string) {
	norm := normalizeLanguageList(codes)
	t.mu.Lock()
	defer t.mu.Unlock()
	t.allowed = norm
	if t.lastPicked != "" && len(norm) > 0 && !slices.Contains(norm, t.lastPicked) {
		t.lastPicked = ""
	}
}

// Allowed returns a copy of the configured allowed language codes.
func (t *AutoLanguageTracker) Allowed() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]string(nil), t.allowed...)
}

// LastPicked returns the most recent confident Auto language selection.
func (t *AutoLanguageTracker) LastPicked() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lastPicked
}

// Fallback returns the last confident pick still inside Allowed, or the first
// allowed language, or "" when unconstrained.
func (t *AutoLanguageTracker) Fallback() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.fallbackLocked()
}

func (t *AutoLanguageTracker) fallbackLocked() string {
	if len(t.allowed) == 0 {
		return ""
	}
	if t.lastPicked != "" && slices.Contains(t.allowed, t.lastPicked) {
		return t.lastPicked
	}
	return t.allowed[0]
}

// Resolve validates a raw detected language code against Allowed.
// Returns (resolvedLanguage, whisperOption, fellBack).
func (t *AutoLanguageTracker) Resolve(detected string) (string, string, bool) {
	norm := NormalizeLanguageCode(detected)
	t.mu.Lock()
	defer t.mu.Unlock()

	if len(t.allowed) == 0 {
		if norm == "" {
			return "", "", false
		}
		return norm, whisperLang(norm), false
	}

	if len(t.allowed) == 1 {
		only := t.allowed[0]
		return only, whisperLang(only), false
	}

	// Close Hindustani/Urdu variants share nearly identical spoken grammar and
	// phonology with Hindi; when Hindi (or Hinglish) is allowed and Urdu is not,
	// map them to Hindi without letting distant Indic guesses hijack English.
	if isIndicNeighbor(norm) && !slices.Contains(t.allowed, norm) {
		if slices.Contains(t.allowed, "hi") {
			norm = "hi"
		} else if slices.Contains(t.allowed, "hinglish") {
			norm = "hinglish"
		}
	}

	if norm != "" && slices.Contains(t.allowed, norm) {
		if slices.Contains(t.allowed, "hinglish") && (norm == "hi" || norm == "en") {
			// When the user explicitly enabled Hinglish alongside English/Hindi,
			// preserve Hinglish code-switch mode on Hindi/English hits if it was
			// already the active pick or primary choice.
			if t.lastPicked == "hinglish" || (t.lastPicked == "" && t.allowed[0] == "hinglish") {
				return "hinglish", "", false
			}
		}
		return norm, whisperLang(norm), false
	}

	fb := t.fallbackLocked()
	return fb, whisperLang(fb), true
}

// Record stores lang as the fallback for future ambiguous or short clips when
// it was a confident in-list pick rather than a fallback.
func (t *AutoLanguageTracker) Record(lang string, fellBack bool) {
	if fellBack {
		return
	}
	norm := NormalizeLanguageCode(lang)
	if norm == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.allowed) == 0 || slices.Contains(t.allowed, norm) {
		t.lastPicked = norm
	}
}

// NormalizeLanguageCode folds region subtags and legacy aliases into primary codes.
func NormalizeLanguageCode(code string) string {
	s := strings.ToLower(strings.TrimSpace(code))
	if s == "" || s == "auto" {
		return ""
	}
	if s == "hinglish" {
		return "hinglish"
	}
	if idx := strings.IndexAny(s, "-_"); idx >= 0 {
		s = s[:idx]
	}
	switch s {
	case "nb", "nn":
		return "no"
	case "fil":
		return "tl"
	case "iw":
		return "he"
	default:
		return s
	}
}

func normalizeLanguageList(codes []string) []string {
	out := make([]string, 0, len(codes))
	for _, raw := range codes {
		c := NormalizeLanguageCode(raw)
		if c == "" || slices.Contains(out, c) {
			continue
		}
		out = append(out, c)
	}
	return out
}

// IsParakeetEuropean reports whether lang is among the 25 European languages
// supported by Parakeet TDT 0.6b v3.
func IsParakeetEuropean(lang string) bool {
	switch NormalizeLanguageCode(lang) {
	case "bg", "hr", "cs", "da", "nl", "en", "et", "fi", "fr", "de",
		"el", "hu", "it", "lv", "lt", "mt", "pl", "pt", "ro", "ru",
		"sk", "sl", "es", "sv", "uk":
		return true
	default:
		return false
	}
}

// AllParakeetEuropean reports whether every code in langs is supported by
// Parakeet TDT 0.6b v3 (returns false when empty).
func AllParakeetEuropean(langs []string) bool {
	if len(langs) == 0 {
		return false
	}
	for _, l := range langs {
		if !IsParakeetEuropean(l) {
			return false
		}
	}
	return true
}

func isIndicNeighbor(code string) bool {
	switch code {
	case "ur", "hif", "bh", "bho", "mai", "mag":
		return true
	default:
		return false
	}
}
