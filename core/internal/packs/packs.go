// Package packs loads declarative language pack manifests (ARCHITECTURE.md §8)
// and their boosting dictionaries without hardcoding languages in engine code.
package packs

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Fixture defines one evaluation WAV and its expected reference transcript.
type Fixture struct {
	Audio    string
	Expected string
}

// Pack is the declarative manifest for one language.
type Pack struct {
	Language       string
	DisplayName    string
	StreamingModel string
	FinalModel     string
	BoostingDict   string
	TestFixtures   []Fixture
	WERThreshold   float64
	SourcePath     string
}

// LoadFile parses a single pack YAML manifest.
func LoadFile(path string) (*Pack, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	p := &Pack{
		SourcePath:   path,
		WERThreshold: 0.12,
	}
	inFixtures := false
	lines := strings.Split(string(raw), "\n")
	for i, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "- ") {
			if !inFixtures {
				return nil, fmt.Errorf("%s:%d: unexpected list item outside test_fixtures", path, i+1)
			}
			item := strings.TrimSpace(strings.TrimPrefix(line, "- "))
			fix := parseFixtureItem(item)
			if fix.Audio != "" {
				p.TestFixtures = append(p.TestFixtures, fix)
			}
			continue
		}
		inFixtures = false
		colon := strings.IndexByte(line, ':')
		if colon < 0 {
			return nil, fmt.Errorf("%s:%d: invalid line %q", path, i+1, line)
		}
		key := strings.TrimSpace(line[:colon])
		valPart := strings.TrimSpace(line[colon+1:])
		val, _ := splitInlineComment(valPart)
		val = unquote(val)

		switch key {
		case "language":
			p.Language = val
		case "display_name":
			p.DisplayName = val
		case "streaming_model":
			p.StreamingModel = val
		case "final_model":
			p.FinalModel = val
		case "boosting_dict":
			p.BoostingDict = val
		case "test_fixtures":
			inFixtures = true
		case "wer_threshold":
			if val != "" {
				f, err := strconv.ParseFloat(val, 64)
				if err != nil {
					return nil, fmt.Errorf("%s:%d: invalid wer_threshold %q: %w", path, i+1, val, err)
				}
				p.WERThreshold = f
			}
		}
	}
	if p.Language == "" {
		return nil, fmt.Errorf("%s: missing required field 'language'", path)
	}
	return p, nil
}

// LoadDir loads every *.yaml manifest in dir, ordered with "en" first and the
// rest sorted alphabetically by language tag.
func LoadDir(dir string) ([]*Pack, error) {
	matches, err := filepath.Glob(filepath.Join(dir, "*.yaml"))
	if err != nil {
		return nil, err
	}
	out := make([]*Pack, 0, len(matches))
	for _, m := range matches {
		p, err := LoadFile(m)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Language == "en" {
			return true
		}
		if out[j].Language == "en" {
			return false
		}
		return out[i].Language < out[j].Language
	})
	return out, nil
}

// FindByLanguage returns the matching pack in dir (case-insensitive).
func FindByLanguage(dir, lang string) (*Pack, error) {
	all, err := LoadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, p := range all {
		if strings.EqualFold(p.Language, lang) {
			return p, nil
		}
	}
	return nil, fmt.Errorf("language pack %q not found in %s", lang, dir)
}

// LoadDict reads non-empty, non-comment vocabulary terms from path.
func LoadDict(path string) ([]string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var words []string
	for _, line := range strings.Split(string(raw), "\n") {
		if idx := strings.IndexByte(line, '#'); idx >= 0 {
			line = line[:idx]
		}
		w := strings.TrimSpace(line)
		if w != "" {
			words = append(words, w)
		}
	}
	return words, nil
}

// ResolveExpected returns the fixture's expected transcript, reading a sibling
// .txt file when Expected was not specified inline.
func ResolveExpected(rootDir string, f Fixture) (string, error) {
	if f.Expected != "" {
		return f.Expected, nil
	}
	audioPath := f.Audio
	if !filepath.IsAbs(audioPath) {
		audioPath = filepath.Join(rootDir, audioPath)
	}
	ext := filepath.Ext(audioPath)
	txtPath := strings.TrimSuffix(audioPath, ext) + ".txt"
	raw, err := os.ReadFile(txtPath)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(raw)), nil
}

func parseFixtureItem(item string) Fixture {
	val, comment := splitInlineComment(item)
	audio := unquote(val)
	var expected string
	if strings.HasPrefix(strings.ToLower(comment), "expect:") {
		expected = unquote(strings.TrimSpace(comment[len("expect:"):]))
	}
	return Fixture{Audio: audio, Expected: expected}
}

func splitInlineComment(s string) (value, comment string) {
	inQuotes := false
	var quoteChar byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inQuotes {
			if c == quoteChar {
				inQuotes = false
			}
			continue
		}
		if c == '"' || c == '\'' {
			inQuotes = true
			quoteChar = c
			continue
		}
		if c == '#' {
			return strings.TrimSpace(s[:i]), strings.TrimSpace(s[i+1:])
		}
	}
	return strings.TrimSpace(s), ""
}

func unquote(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		return s[1 : len(s)-1]
	}
	return s
}
