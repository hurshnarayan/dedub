package engine

import "testing"

func TestSurfaceLockedAndNegations(t *testing.T) {
	locked := []string{
		"user@example.com", "core/internal/engine", "--dry-run", "camelCaseWord",
		"v0.8.0", "foo_bar", "नमस्ते", "30ms",
	}
	for _, w := range locked {
		if !IsSurfaceLocked(w) {
			t.Fatalf("expected %q to be surface-locked", w)
		}
	}
	for _, w := range []string{"hello", "world", "42", "Dedub"} {
		if IsSurfaceLocked(w) {
			t.Fatalf("expected %q NOT to be surface-locked", w)
		}
	}

	for _, neg := range []string{"no", "not", "never", "don't", "can’t", "without", "Not,"} {
		if !IsProtectedNegation(neg) {
			t.Fatalf("expected %q to be protected negation", neg)
		}
	}
}

func TestValidateCleanupEditGuards(t *testing.T) {
	if err := ValidateCleanupEdit("I do not want 42 apples from GitHub", "I do not want 42 apples from GitHub.", []string{"GitHub"}); err != nil {
		t.Fatalf("expected valid edit, got %v", err)
	}
	if err := ValidateCleanupEdit("Do not merge this PR", "Merge this PR", nil); err == nil {
		t.Fatal("expected dropped negation to be rejected")
	}
	if err := ValidateCleanupEdit("Meet at 4:30 pm", "Meet at 5:30 pm", nil); err == nil {
		t.Fatal("expected modified number to be rejected")
	}
	if err := ValidateCleanupEdit("Deploy DedubKit now", "Deploy toolkit now", []string{"DedubKit"}); err == nil {
		t.Fatal("expected dropped protected term to be rejected")
	}
	if err := ValidateCleanupEdit("What is for dinner today?", "Sure, you can eat pasta today!", nil); err == nil {
		t.Fatal("expected conversational LLM reply to question to be rejected")
	}
}
