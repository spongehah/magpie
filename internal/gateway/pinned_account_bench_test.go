package gateway

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/testenv"
)

// BenchmarkPinnedAccount asks the last of n saved accounts by stable id.
// Run serial with -benchtime=1x for the first request on a fresh catalog.
func BenchmarkPinnedAccount(b *testing.B) {
	for _, n := range []int{100, 1000, 5000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			b.Run("serial", func(b *testing.B) {
				do := pinnedBenchRequest(b, n)
				b.ResetTimer()
				for range b.N {
					do()
				}
			})
			b.Run("parallel", func(b *testing.B) {
				do := pinnedBenchRequest(b, n)
				do() // warm the catalog before the requests arrive together
				b.ResetTimer()
				b.RunParallel(func(pb *testing.PB) {
					for pb.Next() {
						do()
					}
				})
			})
		})
	}
}

func pinnedBenchRequest(b *testing.B, n int) func() {
	testenv.SetHome(b, b.TempDir())
	b.Setenv("XDG_CONFIG_HOME", b.TempDir())
	b.Setenv("XDG_CACHE_HOME", b.TempDir())
	noRests()
	b.Cleanup(noRests)
	saved := make([]map[string]any, n)
	for i := range saved {
		saved[i] = map[string]any{
			"agent": "codex", "user": fmt.Sprintf("user%d@example.com", i), "id": fmt.Sprintf("%016x", i),
			"on": true, "accessOnly": true,
			"auth": map[string]any{"tokens": map[string]any{"access_token": "fake", "account_id": fmt.Sprintf("acct-%d", i)}},
		}
	}
	dir := filepath.Dir(provider.Path())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		b.Fatal(err)
	}
	path := filepath.Join(dir, "logins.json")
	if err := os.WriteFile(path, mustJSON(saved), 0o600); err != nil {
		b.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		b.Fatal(err)
	}
	provider.ForgetAccounts()
	b.Cleanup(provider.ForgetAccounts)

	want := fmt.Sprintf("acct-%d", n-1)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		if got := r.Header.Get("chatgpt-account-id"); got != want {
			b.Errorf("gateway asked %q, want %q", got, want)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(
			`data: {"type":"response.created","response":{"id":"r1","model":"gpt-5.5"}}`,
			`data: {"type":"response.output_text.delta","delta":"pong"}`,
			`data: {"type":"response.completed","response":{"id":"r1","usage":{"input_tokens":7,"output_tokens":1}}}`))
	}))
	b.Cleanup(up.Close)
	was := provider.CodexBase
	provider.CodexBase = up.URL + "/backend-api/codex"
	b.Cleanup(func() { provider.CodexBase = was })

	h := New().Handler()
	pin := fmt.Sprintf("codex/%016x", n-1)
	return func() {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"codex/gpt-5.5","stream":true,"input":"ping"}`))
		req.RemoteAddr = "127.0.0.1:5000"
		req.Header.Set("Authorization", "Bearer magpie")
		req.Header.Set(AccountHeader, pin)
		h.ServeHTTP(rec, req)
		if rec.Code != 200 || !bytes.Contains(rec.Body.Bytes(), []byte("pong")) {
			b.Errorf("%d: %.300s", rec.Code, rec.Body.String())
		}
	}
}
