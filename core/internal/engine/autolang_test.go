package engine

import "testing"

func TestAutoLanguageTrackerConstrainsAndFallsBack(t *testing.T) {
	tr := NewAutoLanguageTracker([]string{"en", "hi", "EN-us"})
	allowed := tr.Allowed()
	if len(allowed) != 2 || allowed[0] != "en" || allowed[1] != "hi" {
		t.Fatalf("unexpected normalized allowed: %v", allowed)
	}

	// Confident match in allowed list.
	lang, opt, fb := tr.Resolve("hi")
	if lang != "hi" || opt != "hi" || fb {
		t.Fatalf("expected (hi, hi, false), got (%q, %q, %v)", lang, opt, fb)
	}
	tr.Record(lang, fb)

	// Out-of-list guess falls back to lastPicked ("hi").
	lang, opt, fb = tr.Resolve("fr")
	if lang != "hi" || opt != "hi" || !fb {
		t.Fatalf("expected fallback to hi, got (%q, %q, %v)", lang, opt, fb)
	}

	// Fallback never overwrites lastPicked.
	tr.Record("fr", true)
	if got := tr.Fallback(); got != "hi" {
		t.Fatalf("expected fallback to stay hi, got %q", got)
	}

	// Close Hindustani/Urdu variants map to Hindi when Hindi is allowed,
	// whereas unrelated Indic languages fall back safely instead of overriding.
	for _, code := range []string{"ur", "hif", "bh", "bho"} {
		lang, opt, fb = tr.Resolve(code)
		if lang != "hi" || opt != "hi" || fb {
			t.Fatalf("expected %s -> hi, got (%q, %q, %v)", code, lang, opt, fb)
		}
	}
	lang, opt, fb = tr.Resolve("ta")
	if lang != "hi" || !fb {
		t.Fatalf("expected unrelated out-of-list Tamil to trigger fallback, got (%q, %q, %v)", lang, opt, fb)
	}
}

func TestAutoLanguageTrackerSingleAndEmpty(t *testing.T) {
	single := NewAutoLanguageTracker([]string{"es"})
	lang, opt, fb := single.Resolve("en")
	if lang != "es" || opt != "es" || fb {
		t.Fatalf("single language should pin to es, got (%q, %q, %v)", lang, opt, fb)
	}

	open := NewAutoLanguageTracker(nil)
	lang, opt, fb = open.Resolve("ja-JP")
	if lang != "ja" || opt != "ja" || fb {
		t.Fatalf("unconstrained should normalize ja-JP -> ja, got (%q, %q, %v)", lang, opt, fb)
	}
}

func TestUnexpectedCyrillicAndEuropeanHelpers(t *testing.T) {
	if !AllParakeetEuropean([]string{"en", "es", "fr"}) {
		t.Fatal("expected en,es,fr to be all Parakeet European")
	}
	if AllParakeetEuropean([]string{"en", "hi"}) {
		t.Fatal("expected en,hi not to be all Parakeet European")
	}
	if !hasUnexpectedCyrillic("Ачме Джапанджараху.", "en") {
		t.Fatal("expected Cyrillic in en to be flagged as unexpected")
	}
	if hasUnexpectedCyrillic("Привет мир", "ru") {
		t.Fatal("expected Cyrillic in ru to be allowed")
	}
	if hasUnexpectedCyrillic("Hello world", "en") {
		t.Fatal("expected ASCII English not to be flagged as Cyrillic")
	}
}
