package gateway

import (
	"net/http"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/provider"
)

// pinScope is what a request pinned to one account (AccountHeader) may be
// told of magpie's accounts when the one it names can't serve it: the
// same as AccountsPath tells it (accountsList). A 404 that listed every
// account and the name the user gave each went to any caller, a gateway
// key held to some accounts and kept from the quotas included, which
// learned every email and label behind the gateway by naming one that
// isn't there.
type pinScope struct {
	// name says the caller may be told the account by name
	name func(Weighed) bool
	// use says the caller may use it: one it may not is answered as no
	// such account, so naming accounts finds out none
	use func(Weighed) bool
}

// told says sc lets its caller be told w by name; a nil scope tells all.
func (sc *pinScope) told(w Weighed) bool { return sc == nil || sc.name == nil || sc.name(w) }

// uses says sc lets its caller use w; a nil scope uses all.
func (sc *pinScope) uses(w Weighed) bool { return sc == nil || sc.use == nil || sc.use(w) }

// pinScopeOf is r's pinScope, read as accountsList reads it: this
// machine, or another the gateway is shared with on the local network,
// is told every account; a gateway key held to a budget, models or
// accounts only those it may use, and none when its owner keeps it from
// the quotas (scopeQuotas). Another machine the gateway isn't shared
// with is told none.
func pinScopeOf(r *http.Request) *pinScope {
	none := func(Weighed) bool { return false }
	who := access.Caller(r.Context()).BeforeAgent()
	if !heldKey(who) {
		if !local(r) && !sharedWith(r) {
			return &pinScope{name: none}
		}
		return nil
	}
	refs := pinRefs{}
	use := func(w Weighed) bool { return refs.allows(who, w) }
	if !who.Quotas || !local(r) && !sharedWith(r) {
		return &pinScope{name: none, use: use}
	}
	scope := newQuotaScope(who, provider.Catalog())
	return &pinScope{name: func(w Weighed) bool { return scope.weighed(w, refs) && use(w) }, use: use}
}

// A failed pin may name every account. Resolve a name or id as
// provider.ResolveAccount does, keeping the first match in list order,
// but only build the list once per provider for the request.
type pinRefs map[string]pinProvider

type pinProvider struct {
	p      *provider.Provider
	byName map[string]provider.AccountRef
}

func (refs pinRefs) lookup(w Weighed) (*provider.Provider, provider.AccountRef, bool) {
	if w.Who == "" {
		return nil, provider.AccountRef{}, false
	}
	entry, ok := refs[w.Provider]
	if !ok {
		entry.byName = map[string]provider.AccountRef{}
		if p, err := provider.Find(w.Provider); err == nil {
			entry.p = p
			for _, a := range p.AccountIDs() {
				for _, name := range []string{a.ID, a.User} {
					key := provider.FoldAccountName(name)
					if _, seen := entry.byName[key]; !seen {
						entry.byName[key] = a
					}
				}
			}
		}
		refs[w.Provider] = entry
	}
	a, ok := entry.byName[provider.FoldAccountName(w.Who)]
	return entry.p, a, ok
}

// weighed says the key may be told w's account or key by name, as the
// accounts list tells it (quotaScope.account): of a provider it may use
// some models of alone, only one that serves one of them.
func (s *quotaScope) weighed(w Weighed, refs pinRefs) bool {
	if !s.provider(w.Provider) {
		return false
	}
	if s.every[w.Provider] {
		return true
	}
	p, a, ok := refs.lookup(w)
	return ok && s.accountOn(w.Provider, a, p)
}

// allows says who may use w's account or key, as accountAllowed says
// it of a candidate: by its stable id, or a key's fingerprint, found from
// the name routing weighed it by. One not found is not allowed.
func (refs pinRefs) allows(who access.Identity, w Weighed) bool {
	if w.Held {
		return false
	}
	if len(who.Accounts) == 0 {
		return true
	}
	if w.Kind != "account" && w.Kind != "key" || w.Who == "" {
		return false
	}
	p, a, ok := refs.lookup(w)
	return ok && who.AllowsAccount(p.ID, a.ID)
}
