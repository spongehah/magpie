package provider

import (
	"testing"
)

// An account's stable id (#905) is set once its login is written and kept
// through a rename: a gateway key held to accounts names it by that, not
// by a name that moves. Until the logins are written, one made of the
// name stands in.
func TestLoginIDStable(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	if err := writeLogins([]savedLogin{{Agent: "codex", User: "me@example.com"}, {Agent: "codex", User: "spare@example.com", On: true}}); err != nil {
		t.Fatal(err)
	}
	ls := readLogins()
	if ls[0].ID == "" || ls[1].ID == "" || ls[0].ID == ls[1].ID {
		t.Fatalf("written without ids: %+v", ls)
	}
	id := ls[0].ID
	ls[0].User = "renamed@example.com"
	if err := writeLogins(ls); err != nil {
		t.Fatal(err)
	}
	if got := LoginID("codex", "renamed@example.com"); got != id {
		t.Fatalf("a rename moved the id: %s, was %s", got, id)
	}
	// a name no account has is one of no account's: another id, matching
	// nothing a candidate carries
	if got := LoginID("codex", "other@example.com"); got == id {
		t.Fatal("another account had the same id")
	}
}

// A pin asks for every account's id, including accounts turned off. The
// first spelling and plan win, and a rename must keep the saved id.
func TestAccountIDsReadLoginsOnce(t *testing.T) {
	isolate(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	ls := []savedLogin{
		{Agent: "other", User: "renamed@example.com", ID: "other"},
		{Agent: "test-agent", User: "RENAMED@example.com", ID: "original"},
		{Agent: "test-agent", User: "spare@example.com", ID: "spare"},
		{Agent: "test-agent", User: "third@example.com", ID: "third", On: true},
	}
	if err := writeLogins(ls); err != nil {
		t.Fatal(err)
	}
	p := Provider{ID: "test-agent", Account: &Account{Agent: "test-agent", User: "renamed@example.com", Plan: "pro"}}
	defer Hold()()
	Logins("test-agent") // let discovery finish before holding the list
	Logins("test-agent")
	before := loginsCopied.Load()
	got := p.AccountIDs()
	if len(got) != 3 || got[0] != (AccountRef{ID: "original", User: "renamed@example.com", Plan: "pro"}) || got[1].ID != "spare" || got[2].ID != "third" {
		t.Fatalf("account ids: %+v", got)
	}
	if n := loginsCopied.Load() - before; n > 1 {
		t.Fatalf("listing %d accounts copied logins %d times", len(got), n)
	}
}
