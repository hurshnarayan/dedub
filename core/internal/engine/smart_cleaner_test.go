package engine

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

func attachTestServerToCleaner(t *testing.T, srv *httptest.Server) *SmartCleaner {
	t.Helper()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, portStr, err := net.SplitHostPort(u.Host)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatal(err)
	}
	return &SmartCleaner{
		binaryPath: "/usr/bin/true",
		modelPath:  "/tmp/v4d-2b-r16-c900-Q5_K_M.gguf",
		modelLabel: "v4d-2b-r16-c900-Q5_K_M",
		threads:    4,
		client:     srv.Client(),
		ready:      true,
		testReady:  true,
		port:       port,
	}
}

func TestSmartCleanerValidationFallbackAndCancellation(t *testing.T) {
	if got := NormalizeCleanupMode(""); got != CleanupModeDeterministic {
		t.Fatalf("empty mode normalized to %q, want deterministic", got)
	}
	if got := NormalizeCleanupMode("smart_local"); got != CleanupModeSmartLocal {
		t.Fatalf("smart_local normalized to %q", got)
	}
	if got := NormalizeCleanupMode("off"); got != CleanupModeOff {
		t.Fatalf("off normalized to %q", got)
	}

	prompt := BuildSmartCleanupPrompt("hello world", []string{"CoreBridge", "Dedub", "CoreBridge"})
	if !strings.Contains(prompt, "Vocab: CoreBridge, Dedub\nhello world") || !strings.Contains(prompt, "<think>\n\n</think>") {
		t.Fatalf("unexpected ChatML prompt: %q", prompt)
	}

	// Test unavailable fallback cleanly.
	unavail := NewSmartCleaner("/nonexistent-dir", 4)
	if unavail.binaryPath == "" && unavail.Available() {
		t.Fatalf("expected missing paths to report unavailable")
	}
	fbRes := (&SmartCleaner{}).Clean(context.Background(), "um hello world", "en", nil, func() string {
		return "Hello world."
	})
	if !fbRes.Fallback || fbRes.Text != "Hello world." {
		t.Fatalf("expected faithful fallback when unavailable, got %+v", fbRes)
	}

	// Spin up an offline mock llama-server returning controlled completion responses.
	var nextReply string
	var replyDelay time.Duration
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			w.WriteHeader(http.StatusOK)
			return
		}
		if replyDelay > 0 {
			select {
			case <-time.After(replyDelay):
			case <-r.Context().Done():
				return
			}
		}
		var req llamaCompletionReq
		_ = json.NewDecoder(r.Body).Decode(&req)
		_ = json.NewEncoder(w).Encode(llamaCompletionResp{Content: nextReply})
	}))
	defer srv.Close()

	// Note: ensureReady requires s.cmd != nil or we verify directly via server helper.
	cleaner := attachTestServerToCleaner(t, srv)
	if got := sanitizeSmartCleanupResponse("<think>ok</think>\"Cleaned output.\"", "cleaned output"); got != "Cleaned output." {
		t.Fatalf("sanitizeSmartCleanupResponse got %q", got)
	}

	// 1. Valid response passes validation and avoids fallback.
	nextReply = "Sounds good, let us meet Wednesday at 3 PM."
	okRes := cleaner.Clean(context.Background(), "um yeah sounds good let us meet Tuesday no wait Wednesday at 3 PM", "en", nil, func() string {
		return "FALLBACK"
	})
	if okRes.Fallback || !okRes.Used || okRes.Text != nextReply {
		t.Fatalf("expected clean pass without fallback, got %+v", okRes)
	}

	// 2. Hallucinated 200 -> 20 triggers validator rejection and faithful fallback.
	nextReply = "Bhai, agar latency 20 ms ke andar rahe, toh log daily use karenge."
	numRes := cleaner.Clean(context.Background(), "Bhai agar latency do sau ms ke andar rahe toh log daily use karenge.", "hinglish", nil, func() string {
		return "Bhai, agar latency 200 ms ke andar rahe toh log daily use karenge."
	})
	if !numRes.Fallback || len(numRes.RejectReasons) == 0 ||
		numRes.Text != "Bhai, agar latency 200 ms ke andar rahe toh log daily use karenge." ||
		numRes.DeterministicText != numRes.Text || numRes.ValidationMS <= 0 {
		t.Fatalf("expected validator fallback and timing/deterministic telemetry on 200->20, got %+v", numRes)
	}

	// 3. Dropped Hindi negation triggers validator rejection and faithful fallback.
	nextReply = "जब तक मौसम विभाग तूफान की चेतावनी वापस न ले ले, कोई भी नाव समुद्र में जाएगी।"
	negRes := cleaner.Clean(context.Background(), "जब तक मौसम विभाग तूफान की चेतावनी वापस न ले ले, कोई भी नाव समुद्र में नहीं जाएगी।", "hi", nil, func() string {
		return "जब तक मौसम विभाग तूफान की चेतावनी वापस न ले ले, कोई भी नाव समुद्र में नहीं जाएगी।"
	})
	if !negRes.Fallback || len(negRes.RejectReasons) == 0 {
		t.Fatalf("expected validator fallback on dropped Hindi negation, got %+v", negRes)
	}

	// 4. In-flight HTTP request cancellation aborts promptly.
	replyDelay = 2 * time.Second
	cancelledCtx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(30 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	resCancel := cleaner.Clean(cancelledCtx, "hello there", "en", nil, func() string { return "fallback" })
	if resCancel.Error == "" || time.Since(start) > time.Second {
		t.Fatalf("expected fast cancellation abort, got %+v in %v", resCancel, time.Since(start))
	}
}

func TestSmartCleanerTerminateNoDeadlock(t *testing.T) {
	// Ensure Unload/Close never double-Wait a child process started with a single wait watcher.
	cmd := exec.Command("/bin/sleep", "10")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start sleep: %v", err)
	}
	exitDone := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exitDone)
	}()
	sc := &SmartCleaner{
		cmd:      cmd,
		exitDone: exitDone,
		ready:    true,
		port:     12345,
		client:   &http.Client{Timeout: time.Second},
	}
	done := make(chan struct{})
	go func() {
		sc.Close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("SmartCleaner.Close deadlocked waiting on child process")
	}
}
