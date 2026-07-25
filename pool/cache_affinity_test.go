package pool

import (
	"kiro-go/config"
	"testing"
	"time"
)

func TestCacheAffinityReusesSuccessfulAccount(t *testing.T) {
	p := &AccountPool{
		accounts:      []config.Account{{ID: "first", Enabled: true}, {ID: "second", Enabled: true}},
		cooldowns:     make(map[string]time.Time),
		errorCounts:   make(map[string]int),
		modelLists:    make(map[string]map[string]bool),
		cacheAffinity: newCacheAffinity(),
	}
	p.RememberCacheAccount("stable-prefix", "second")
	got := p.SelectForCache("stable-prefix", "claude-sonnet-4", nil)
	if got == nil || got.ID != "second" {
		t.Fatalf("expected cache-affinity account second, got %#v", got)
	}
}

func TestCacheAffinityFallsBackWhenBoundAccountExcluded(t *testing.T) {
	p := &AccountPool{
		accounts:      []config.Account{{ID: "first", Enabled: true}, {ID: "second", Enabled: true}},
		cooldowns:     make(map[string]time.Time),
		errorCounts:   make(map[string]int),
		modelLists:    make(map[string]map[string]bool),
		cacheAffinity: newCacheAffinity(),
	}
	p.RememberCacheAccount("stable-prefix", "second")
	got := p.SelectForCache("stable-prefix", "claude-sonnet-4", map[string]bool{"second": true})
	if got == nil || got.ID != "first" {
		t.Fatalf("expected fallback account first, got %#v", got)
	}
}
