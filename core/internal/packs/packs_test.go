package packs

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadPackAndDict(t *testing.T) {
	dir := t.TempDir()
	packPath := filepath.Join(dir, "hinglish.yaml")
	content := `# Hinglish pack
language: hinglish
display_name: "Hinglish (English + Hindi code-switch)"
streaming_model: whisper-small-chunked
final_model: whisper-small
boosting_dict: dicts/hinglish.txt
test_fixtures:
  - tests/hinglish/code-switch-01.wav    # expect: "mujhe 3 baje call karna hai"
  - tests/hinglish/pure-hindi-01.wav
wer_threshold: 0.12
`
	if err := os.WriteFile(packPath, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	p, err := LoadFile(packPath)
	if err != nil {
		t.Fatal(err)
	}
	if p.Language != "hinglish" || p.FinalModel != "whisper-small" || p.WERThreshold != 0.12 {
		t.Fatalf("unexpected pack fields: %+v", p)
	}
	if len(p.TestFixtures) != 2 {
		t.Fatalf("expected 2 fixtures, got %d", len(p.TestFixtures))
	}
	if p.TestFixtures[0].Expected != "mujhe 3 baje call karna hai" {
		t.Fatalf("unexpected inline expected: %q", p.TestFixtures[0].Expected)
	}

	dictPath := filepath.Join(dir, "dict.txt")
	if err := os.WriteFile(dictPath, []byte("# comment\ndedub\n\nHester Prynne # proper noun\n"), 0644); err != nil {
		t.Fatal(err)
	}
	words, err := LoadDict(dictPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(words) != 2 || words[0] != "dedub" || words[1] != "Hester Prynne" {
		t.Fatalf("unexpected dict words: %#v", words)
	}
}
