// dedub-eval runs language-pack WER/CER gates against real WAV fixtures
// (ARCHITECTURE.md §9) and exits non-zero when any tested pack exceeds its threshold.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"dedub/core/internal/engine"
	"dedub/core/internal/eval"
	"dedub/core/internal/packs"
	"dedub/core/internal/version"
)

func main() {
	packsDir := flag.String("packs", "packs", "directory containing language pack *.yaml files")
	modelsDir := flag.String("models", "models", "directory holding streaming/ and whisper/ model dirs")
	onlyPack := flag.String("pack", "", "run only a specific language pack")
	strict := flag.Bool("strict", false, "fail if any fixture WAV is missing")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("dedub-eval %s\n", version.Version)
		return
	}

	rootDir := filepath.Dir(*packsDir)
	if rootDir == "." {
		rootDir = "."
	}

	allPacks, err := packs.LoadDir(*packsDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "dedub-eval: %v\n", err)
		os.Exit(1)
	}
	if *onlyPack != "" {
		p, err := packs.FindByLanguage(*packsDir, *onlyPack)
		if err != nil {
			fmt.Fprintf(os.Stderr, "dedub-eval: %v\n", err)
			os.Exit(1)
		}
		allPacks = []*packs.Pack{p}
	}

	tr, err := engine.New(*modelsDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "dedub-eval: %v\n", err)
		os.Exit(1)
	}
	defer tr.Close()

	failed := false
	for _, p := range allPacks {
		if p.BoostingDict != "" {
			dictPath := p.BoostingDict
			if !filepath.IsAbs(dictPath) {
				dictPath = filepath.Join(rootDir, dictPath)
			}
			if words, err := packs.LoadDict(dictPath); err == nil {
				tr.SetVocabulary(words)
			} else {
				tr.SetVocabulary(nil)
			}
		} else {
			tr.SetVocabulary(nil)
		}

		res, err := eval.RunPack(p, rootDir, *strict, func(samples []float32, rate int) (string, error) {
			if err := tr.SetLanguage(p.Language); err != nil {
				return "", err
			}
			tr.Begin()
			chunk := rate / 20 // 50ms chunks
			if chunk <= 0 {
				chunk = 800
			}
			for i := 0; i < len(samples); i += chunk {
				end := i + chunk
				if end > len(samples) {
					end = len(samples)
				}
				_ = tr.Feed(samples[i:end], rate)
			}
			return tr.Stop(), nil
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "FAIL [%s] %v\n", p.Language, err)
			failed = true
			continue
		}
		if len(res.Fixtures) == 0 {
			fmt.Printf("SKIP [%s] (%s): 0 fixtures on disk (%d pending)\n", p.Language, p.DisplayName, res.Skipped)
			continue
		}
		status := "PASS"
		if !res.Passed {
			status = "FAIL"
			failed = true
		}
		scores := res.Scores
		fmt.Printf("%s [%s] (%s): WER=%.2f%% (normalized, threshold %.2f%%) CER=%.2f%% fixtures=%d skipped=%d\n",
			status, p.Language, p.DisplayName, scores.Normalized.WER()*100, p.WERThreshold*100,
			scores.Normalized.CER()*100, len(res.Fixtures), res.Skipped)
		fmt.Printf("  Strict WER=%.2f%% CER=%.2f%% | Legacy WER=%.2f%% CER=%.2f%%\n",
			scores.Strict.WER()*100, scores.Strict.CER()*100, scores.Legacy.WER()*100, scores.Legacy.CER()*100)
		for _, f := range res.Fixtures {
			normalized := f.Scores.Normalized
			fmt.Printf("  - %s: normalized WER=%.2f%% (%d/%d), CER=%.2f%% -> %q\n",
				f.Audio, normalized.WER()*100, normalized.WordEdits, normalized.RefWords, normalized.CER()*100, f.Actual)
		}
	}

	if failed {
		os.Exit(1)
	}
}
