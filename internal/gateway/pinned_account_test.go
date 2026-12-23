package gateway

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// twoAccounts stands in for the ChatGPT backend with Codex signed in to
// me@example.com (acct-1) and spare@example.com (acct-2) on beside it;
// each answers with its own account id, and the requests are noted.
func twoAccounts(t *testing.T) *[]http.Header {
	t.Helper()
	codexSignedIn(t, "spare@example.com")
	var heads []http.Header
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.ReadAll(r.Body)
		heads = append(heads, r.Header.Clone())
		io.WriteString(w, sse(
			`data: {"type":"response.created","response":{"id":"r1","model":"gpt-5.5"}}`,
			`data: {"type":"response.output_text.delta","delta":"from `+r.Header.Get("chatgpt-account-id")+`"}`,
			`data: {"type":"response.completed","response":{"id":"r1","usage":{"input_tokens":7,"output_tokens":1}}}`))
	}))
	t.Cleanup(up.Close)
	was := provider.CodexBase
	provider.CodexBase = up.URL + "/backend-api/codex"
	t.Cleanup(func() { provider.CodexBase = was })
	return &heads
}

// pinnedPost asks for model at path, magpie's /v1/responses or Codex's
// own endpoint, pinned to account, from this computer.
func pinnedPost(t *testing.T, s *Server, path, model, account string) (int, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", path, strings.NewReader(`{"model":"`+model+`","stream":true,"input":"ping"}`))
	req.RemoteAddr = "127.0.0.1:5000"
	req.Header.Set("Authorization", "Bearer magpie")
	if path != "/v1/responses" {
		req.Header.Set("Authorization", "Bearer chatgpt-token")
		req.Header.Set("chatgpt-account-id", "acct-1")
	}
	req.Header.Set(AccountHeader, account)
	s.Handler().ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

var pinPaths = map[string]string{"/v1/responses": "codex/gpt-5.5", CodexPath + "/responses": "gpt-5.5"}

// X-Magpie-Account names the account that answers, over the one routing
// would pick first (acct-1, Codex's own), on magpie's endpoint and on
// Codex's; the header isn't sent on, and the trace says it was pinned.
func TestAccountPinned(t *testing.T) {
	heads := twoAccounts(t)
	s := New()
	for path, model := range pinPaths {
		*heads = nil
		code, body := pinnedPost(t, s, path, model, "Spare@example.com")
		if code != 200 || !strings.Contains(body, "from acct-2") {
			t.Fatalf("%s: %d %s", path, code, body)
		}
		if len(*heads) != 1 || (*heads)[0].Get("chatgpt-account-id") != "acct-2" {
			t.Fatalf("%s: upstream %v", path, *heads)
		}
		if (*heads)[0].Get(AccountHeader) != "" {
			t.Errorf("%s: %s went upstream", path, AccountHeader)
		}
		r := s.trace.routes[len(s.trace.routes)-1]
		if r.Pinned != "Spare@example.com" || len(r.Order) != 1 || r.Order[0].Who != "spare@example.com" {
			t.Errorf("%s: route pinned %q order %+v", path, r.Pinned, r.Order)
		}
	}
	// the first account, by its user, is pinned as well
	*heads = nil
	if code, body := pinnedPost(t, s, "/v1/responses", "codex/gpt-5.5", "me@example.com"); code != 200 || !strings.Contains(body, "from acct-1") {
		t.Fatalf("own account: %d %s", code, body)
	}
}

func TestPinnedAccountLocalModelList(t *testing.T) {
	heads := twoAccounts(t)
	const who = "spare@example.com"
	if err := provider.SetAccountModels("codex", who, []string{"gpt-5.4-mini"}); err != nil {
		t.Fatal(err)
	}
	s := New()
	for _, on := range []bool{true, false} {
		if !on {
			if err := provider.SetLoginOn("codex", who, false); err != nil {
				t.Fatal(err)
			}
		}
		code, body := pinnedPost(t, s, "/v1/responses", "codex/gpt-5.5", who)
		if code != http.StatusBadRequest || !strings.Contains(body, who) || !strings.Contains(body, "gpt-5.5") || !strings.Contains(body, "account-models") || strings.Contains(body, "plan doesn't list") {
			t.Errorf("account on=%t: %d %s", on, code, body)
		}
	}
	if len(*heads) != 0 {
		t.Errorf("local model list rejection reached the vendor %d times", len(*heads))
	}
}

// An account magpie doesn't have is an error, not another account's reply.
func TestAccountPinnedUnknown(t *testing.T) {
	heads := twoAccounts(t)
	s := New()
	for path, model := range pinPaths {
		code, body := pinnedPost(t, s, path, model, "nobody@example.com")
		if code != 404 || !strings.Contains(body, "nobody@example.com") || !strings.Contains(body, "spare@example.com") {
			t.Fatalf("%s: %d %s", path, code, body)
		}
	}
	if len(*heads) != 0 {
		t.Fatalf("asked upstream: %v", *heads)
	}
}

// A resting account pinned is an error saying so, with the other account,
// ready, not asked in its place.
func TestAccountPinnedResting(t *testing.T) {
	heads := twoAccounts(t)
	restingUntil.Lock()
	restingUntil.m["codex@me@example.com"] = time.Now().Add(time.Hour)
	restingUntil.note["codex@me@example.com"] = Rest{Why: failQuota}
	restingUntil.Unlock()
	t.Cleanup(func() {
		restingUntil.Lock()
		delete(restingUntil.m, "codex@me@example.com")
		delete(restingUntil.note, "codex@me@example.com")
		restingUntil.Unlock()
	})
	s := New()
	for path, model := range pinPaths {
		code, body := pinnedPost(t, s, path, model, "me@example.com")
		if code != 429 || !strings.Contains(body, "rests until") {
			t.Fatalf("%s: %d %s", path, code, body)
		}
	}
	if len(*heads) != 0 {
		t.Fatalf("asked upstream: %v", *heads)
	}
	// unpinned, the other one answers
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"codex/gpt-5.5","stream":true,"input":"ping"}`))
	req.Header.Set("Authorization", "Bearer magpie")
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "from acct-2") {
		t.Fatalf("unpinned: %d %s", rec.Code, rec.Body.String())
	}
}

// An account whose user isn't ASCII (StockRabbit's 北冥, plugins#615) is
// named percent-encoded, as fetch can send no other header value; it is
// pinned as its user, on magpie's endpoint and on Codex's, and the trace
// names it decoded.
func TestAccountPinnedPercentEncoded(t *testing.T) {
	heads := twoAccounts(t)
	codexSignedIn(t, "北冥")
	s := New()
	for path, model := range pinPaths {
		*heads = nil
		code, body := pinnedPost(t, s, path, model, url.PathEscape("北冥"))
		if code != 200 || !strings.Contains(body, "from acct-2") {
			t.Fatalf("%s: %d %s", path, code, body)
		}
		if len(*heads) != 1 || (*heads)[0].Get("chatgpt-account-id") != "acct-2" {
			t.Fatalf("%s: upstream %v", path, *heads)
		}
		if r := s.trace.routes[len(s.trace.routes)-1]; r.Pinned != "北冥" || len(r.Order) != 1 || r.Order[0].Who != "北冥" {
			t.Errorf("%s: route pinned %q order %+v", path, r.Pinned, r.Order)
		}
	}
	// one it doesn't have is named decoded in the error
	code, body := pinnedPost(t, s, "/v1/responses", "codex/gpt-5.5", url.PathEscape("南海"))
	if code != 404 || !strings.Contains(body, "南海") || !strings.Contains(body, "北冥") {
		t.Fatalf("unknown: %d %s", code, body)
	}
	// a value that isn't an encoding is the name as written
	if got := pinnedName("50%off"); got != "50%off" {
		t.Errorf("pinnedName(50%%off) = %q", got)
	}
	if got := pinnedName("%E5%8C"); got != "%E5%8C" {
		t.Errorf("pinnedName(half a rune) = %q", got)
	}
}

// A scoped pin keeps every candidate for routing but only its own trace
// details. A bare id, a fallback, or a second match needs the whole plan.
func TestDirectPinTrace(t *testing.T) {
	twoAccounts(t)
	p, err := provider.Find("codex")
	if err != nil {
		t.Fatal(err)
	}
	id := provider.LoginID("codex", "spare@example.com")
	raw := url.PathEscape("codex/" + id)
	s := New()
	cs, pl := s.planPaused(*p, "gpt-5.5", provider.Responses, nil, raw)
	if len(cs) != 2 || len(pl.pin) != 1 || pl.pin[0].user != "spare@example.com" {
		t.Fatalf("planned %d accounts, pin %+v", len(cs), pl.pin)
	}
	got, kept, status, msg := pinTo(raw, cs, pl, provider.Responses, true, nil)
	if status != 0 || len(got) != 1 || kept.order[0].AccountID != id {
		t.Fatalf("pin got %d candidates, %d %s", len(got), status, msg)
	}
	if directPin(id, p.ID, cs) != nil {
		t.Fatal("bare id resolved early")
	}
	p.Fallback = []string{"another/m"}
	if _, other := s.planPaused(*p, "gpt-5.5", provider.Responses, nil, raw); other.pin != nil {
		t.Fatal("a provider with a fallback resolved its pin early")
	}
	for i := range cs {
		if cs[i].p.Account.User != "spare@example.com" {
			cs[i].rest = "codex/" + id
		}
	}
	if directPin(raw, p.ID, cs) != nil {
		t.Fatal("ignored a competing trace id")
	}
}

func TestPinnedTraceOnlyDetailsTheMatch(t *testing.T) {
	wg := weighing{traceUser: "selected", lefts: map[allowanceKey]left{}}
	due := time.Now().Add(time.Hour)
	details := 0
	for i := range 1000 {
		user := fmt.Sprintf("other-%d", i)
		if i == 999 {
			user = "selected"
		}
		p := provider.Provider{ID: "pool", Account: &provider.Account{User: user}}
		c := candidate{p: p, loginID: user, rest: "pool@" + user, model: "m"}
		wg.lefts[c.allowanceKey()] = left{used: 80, due: due, first: true}
		w := weighed(c, p, wg, false, provider.Chat)
		if !w.Known || w.Used != 80 || !w.CreditsFirst || w.AccountID != user {
			t.Fatalf("lost routing information for %q", user)
		}
		if w.Due != nil {
			details++
			if user != "selected" || !w.Due.Equal(due) {
				t.Fatalf("unexpected trace detail for %q", user)
			}
		}
	}
	if details != 1 {
		t.Fatalf("%d complete rows for one pinned account", details)
	}
}
