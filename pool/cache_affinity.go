package pool

import (
	"kiro-go/config"
	"sync"
	"time"
)

const cacheAffinityTTL = 5 * time.Minute

type cacheAffinityEntry struct {
	accountID string
	lastUsed  time.Time
}

// cacheAffinity keeps a stable prompt prefix on the account that most recently
// completed it. It is deliberately runtime-only: account availability and
// quota checks still run before every dispatch.
type cacheAffinity struct {
	mu       sync.Mutex
	bindings map[string]cacheAffinityEntry
}

func newCacheAffinity() *cacheAffinity {
	return &cacheAffinity{bindings: make(map[string]cacheAffinityEntry)}
}

func (p *AccountPool) SelectForCache(cacheKey, model string, excluded map[string]bool) *config.Account {
	if cacheKey == "" || p.cacheAffinity == nil {
		return p.GetNextForModelExcluding(model, excluded)
	}

	p.cacheAffinity.mu.Lock()
	entry, found := p.cacheAffinity.bindings[cacheKey]
	if found && time.Since(entry.lastUsed) > cacheAffinityTTL {
		delete(p.cacheAffinity.bindings, cacheKey)
		found = false
	}
	p.cacheAffinity.mu.Unlock()
	if !found {
		return p.GetNextForModelExcluding(model, excluded)
	}

	p.mu.RLock()
	now := time.Now()
	allowOverUsage := config.GetAllowOverUsage()
	for i := range p.accounts {
		account := &p.accounts[i]
		if account.ID != entry.accountID || (excluded != nil && excluded[account.ID]) || !p.accountHasModel(account.ID, model) {
			continue
		}
		if cooldown, ok := p.cooldowns[account.ID]; ok && now.Before(cooldown) {
			break
		}
		if account.ExpiresAt > 0 && now.Unix() > account.ExpiresAt-tokenRefreshSkewSeconds {
			break
		}
		if isQuotaBlocked(*account, allowOverUsage) {
			break
		}
		p.mu.RUnlock()
		return account
	}
	p.mu.RUnlock()
	return p.GetNextForModelExcluding(model, excluded)
}

func (p *AccountPool) RememberCacheAccount(cacheKey, accountID string) {
	if cacheKey == "" || accountID == "" || p.cacheAffinity == nil {
		return
	}
	p.cacheAffinity.mu.Lock()
	p.cacheAffinity.bindings[cacheKey] = cacheAffinityEntry{accountID: accountID, lastUsed: time.Now()}
	p.cacheAffinity.mu.Unlock()
}
