package provider

import (
	"slices"
	"testing"

	"github.com/yetone/magpie/internal/plugin"
)

// Routing reads the plugin's lists once for the pool. A former model id
// still reaches the plan that has it, and only a definite list rules it out.
func TestAccountsForReadsPluginListsOnce(t *testing.T) {
	claudeHome(t)
	pp := plugin.Provider{ID: "pool", Models: []plugin.Model{{ID: "new", Former: []string{"old"}}},
		Accounts: []plugin.Account{
			{Key: "pool", Models: []string{"other"}},
			{Key: "pool#2", Models: []string{"new"}},
			{Key: "pool#3", Models: []string{"other"}, FellBack: true},
			{Key: "pool#4"},
			{Key: "pool#5", Models: []string{}},
		}}
	p := pluginProvider(pp, pluginLogins(pp)[0])
	before := pluginsBuilt.Load()
	on, left, barred := p.AccountsFor("old", nil)
	reads := pluginsBuilt.Load() - before
	keys := func(as []AccountOn) []string {
		var out []string
		for _, a := range as {
			out = append(out, a.Account.pluginKey)
		}
		return out
	}
	if !slices.Equal(keys(on), []string{"pool#2", "pool#3", "pool#4"}) || !slices.Equal(keys(left), []string{"pool", "pool#5"}) || len(barred) != 0 {
		t.Fatalf("on %v, left %v, barred %v", keys(on), keys(left), keys(barred))
	}
	if reads > 1 {
		t.Fatalf("read the plugins' lists %d times for five accounts, want once", reads)
	}
}
