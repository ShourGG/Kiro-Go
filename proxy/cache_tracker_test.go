package proxy

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestPromptCacheTrackerComputeAndUpdate(t *testing.T) {
	tracker := newPromptCacheTracker(time.Hour)
	longSystem := strings.Repeat("You are a helpful coding assistant with deep knowledge of Go, Rust, Python, and TypeScript. ", 80)
	req := &ClaudeRequest{
		Model: "claude-sonnet-4.5",
		System: []interface{}{
			map[string]interface{}{
				"type": "text",
				"text": longSystem,
				"cache_control": map[string]interface{}{
					"type": "ephemeral",
				},
			},
		},
		Messages: []ClaudeMessage{{Role: "user", Content: "hello world"}},
	}

	profile := tracker.BuildClaudeProfile(req, 120)
	if profile == nil {
		t.Fatalf("expected cache profile to be built")
	}

	first := tracker.Compute("acct-1", profile)
	if first.CacheCreationInputTokens <= 0 {
		t.Fatalf("expected first request to create cache tokens, got %+v", first)
	}
	if first.CacheReadInputTokens != 0 {
		t.Fatalf("expected first request to have zero cache reads, got %+v", first)
	}

	tracker.Update("acct-1", profile)
	second := tracker.Compute("acct-1", profile)
	if second.CacheReadInputTokens <= 0 {
		t.Fatalf("expected repeated request to read cache tokens, got %+v", second)
	}
	if second.CacheCreationInputTokens != 0 {
		t.Fatalf("expected repeated request to avoid cache creation, got %+v", second)
	}
}

func TestBuildClaudeUsageMapIncludesCacheFields(t *testing.T) {
	usage := promptCacheUsage{
		CacheCreationInputTokens:   30,
		CacheReadInputTokens:       20,
		CacheCreation5mInputTokens: 10,
		CacheCreation1hInputTokens: 20,
	}

	m := buildClaudeUsageMap(100, 50, usage, true)

	if got := m["input_tokens"]; got != 50 {
		t.Fatalf("expected billed input tokens 50, got %#v", got)
	}
	if got := m["cache_creation_input_tokens"]; got != 30 {
		t.Fatalf("expected cache creation tokens 30, got %#v", got)
	}
	if got := m["cache_read_input_tokens"]; got != 20 {
		t.Fatalf("expected cache read tokens 20, got %#v", got)
	}
	creation, ok := m["cache_creation"].(map[string]int)
	if !ok {
		t.Fatalf("expected typed cache creation map, got %#v", m["cache_creation"])
	}
	if creation["ephemeral_5m_input_tokens"] != 10 || creation["ephemeral_1h_input_tokens"] != 20 {
		t.Fatalf("unexpected ttl breakdown: %#v", creation)
	}
}

func TestClaudeUsageFromPromptCacheKeepsContextAccounting(t *testing.T) {
	profile := &promptCacheProfile{TotalInputTokens: 17_739}
	first := claudeUsageFromPromptCache(profile, 90, 97, promptCacheUsage{
		CacheCreationInputTokens:   17_649,
		CacheCreation5mInputTokens: 17_649,
	})
	if first.InputTokens != 90 || first.CacheReadInputTokens != 0 || first.CacheCreationInputTokens != 17_649 {
		t.Fatalf("unexpected first request usage: %#v", first)
	}

	profile.TotalInputTokens = 18_561
	hot := claudeUsageFromPromptCache(profile, 90, 138, promptCacheUsage{
		CacheReadInputTokens:       17_649,
		CacheCreationInputTokens:   822,
		CacheCreation5mInputTokens: 822,
	})
	if hot.InputTokens != 90 || hot.CacheReadInputTokens != 17_649 || hot.CacheCreationInputTokens != 822 {
		t.Fatalf("unexpected cache-hit usage: %#v", hot)
	}
}

func TestPromptCacheTracksConversationPrefixesAfterExplicitBreakpoint(t *testing.T) {
	tracker := newPromptCacheTracker(time.Hour)
	request := func(messages []ClaudeMessage) *ClaudeRequest {
		return &ClaudeRequest{
			Model: "claude-sonnet-4.5",
			System: []interface{}{map[string]interface{}{
				"type":          "text",
				"text":          strings.Repeat("stable system prompt ", 500),
				"cache_control": map[string]interface{}{"type": "ephemeral"},
			}},
			Messages: messages,
		}
	}

	first := tracker.BuildClaudeProfile(request([]ClaudeMessage{{Role: "user", Content: "first turn"}}), 10_000)
	firstUsage := tracker.Compute("acct", first)
	tracker.Update("acct", first)
	if firstUsage.CacheReadInputTokens != 0 || firstUsage.CacheCreationInputTokens == 0 {
		t.Fatalf("unexpected cold cache usage: %+v", firstUsage)
	}

	second := tracker.BuildClaudeProfile(request([]ClaudeMessage{
		{Role: "user", Content: "first turn"},
		{Role: "assistant", Content: "first response"},
		{Role: "user", Content: "second turn"},
	}), 10_300)
	secondUsage := tracker.Compute("acct", second)
	previousPrefix := first.Breakpoints[len(first.Breakpoints)-1].CumulativeTokens
	if secondUsage.CacheReadInputTokens != previousPrefix {
		t.Fatalf("expected the previous cacheable prefix to be read, got %+v (prefix=%d)", secondUsage, previousPrefix)
	}
	if secondUsage.CacheCreationInputTokens <= 0 || secondUsage.CacheCreationInputTokens >= second.TotalInputTokens-first.TotalInputTokens {
		t.Fatalf("expected only the new conversation suffix to be created, got %+v", secondUsage)
	}

	usage := claudeUsageFromPromptCache(second, 100, 10, secondUsage)
	if usage.InputTokens+usage.CacheReadInputTokens+usage.CacheCreationInputTokens != second.TotalInputTokens {
		t.Fatalf("usage does not preserve full context accounting: %+v", usage)
	}
}

func TestClaudePromptCacheUsagePassesMultiTurnCostAudit(t *testing.T) {
	tracker := newPromptCacheTracker(time.Hour)
	messages := make([]ClaudeMessage, 0, 12)
	const turns = 11

	var baselineCost, reportedCost, cacheRead int64
	for turn := 0; turn < turns; turn++ {
		messages = append(messages, ClaudeMessage{Role: "user", Content: "request " + strconv.Itoa(turn) + " " + strings.Repeat("new context ", 30)})
		req := &ClaudeRequest{
			Model: "claude-sonnet-4.5",
			System: []interface{}{map[string]interface{}{
				"type":          "text",
				"text":          strings.Repeat("stable system prompt ", 500),
				"cache_control": map[string]interface{}{"type": "ephemeral"},
			}},
			Messages: messages,
		}
		profile := tracker.BuildClaudeProfile(req, estimateClaudeRequestInputTokens(req))
		if profile == nil {
			t.Fatal("expected a cache profile")
		}
		cacheUsage := tracker.Compute("acct", profile)
		usage := claudeUsageFromPromptCache(profile, 1, 10, cacheUsage)

		contextTotal := usage.InputTokens + usage.CacheReadInputTokens + usage.CacheCreationInputTokens
		if contextTotal != profile.TotalInputTokens {
			t.Fatalf("turn %d usage is not context-conserving: total=%d profile=%d usage=%+v", turn+1, contextTotal, profile.TotalInputTokens, usage)
		}
		if turn == 0 && (usage.CacheReadInputTokens != 0 || usage.CacheCreationInputTokens == 0) {
			t.Fatalf("turn 1 must create the initial prefix: %+v", usage)
		}
		if turn > 0 && (usage.CacheReadInputTokens == 0 || usage.CacheCreationInputTokens == 0) {
			t.Fatalf("turn %d must read the old prefix and create only the new suffix: %+v", turn+1, usage)
		}

		baselineCost += int64(20 * profile.TotalInputTokens)
		reportedCost += int64(20*usage.InputTokens + 2*usage.CacheReadInputTokens + 25*usage.CacheCreationInputTokens)
		cacheRead += int64(usage.CacheReadInputTokens)
		tracker.Update("acct", profile)
		messages = append(messages, ClaudeMessage{Role: "assistant", Content: "response " + strings.Repeat("result ", 20)})
	}

	ratio := float64(reportedCost) / float64(baselineCost)
	readRate := float64(cacheRead) / float64(baselineCost/20)
	t.Logf("cctest-style audit: cost_ratio=%.3fx cache_read=%.2f%%", ratio, readRate*100)
	if ratio >= 1 {
		t.Fatalf("cache accounting costs more than the uncached baseline: %.3fx", ratio)
	}
	// cctest's reference report aggregates eleven calls (including the cold
	// creation call) at about 89% cache reads. The individual hot turns are
	// higher; this aggregate keeps the same accounting basis.
	if readRate < 0.85 {
		t.Fatalf("expected cctest-style multi-turn cache reads above 85%%, got %.2f%%", readRate*100)
	}
}

func TestPromptCacheTracksRequestsWithoutCacheControl(t *testing.T) {
	tracker := newPromptCacheTracker(time.Hour)
	req := &ClaudeRequest{
		Model:    "claude-sonnet-4.5",
		System:   strings.Repeat("stable system prompt ", 500),
		Messages: []ClaudeMessage{{Role: "user", Content: "repeat this stable request"}},
	}
	profile := tracker.BuildClaudeProfile(req, 4096)
	if profile == nil {
		t.Fatal("expected default prompt-cache profile without cache_control")
	}
	tracker.Update("acct", profile)
	usage := tracker.Compute("acct", profile)
	if usage.CacheReadInputTokens == 0 {
		t.Fatalf("expected read after update, got %+v", usage)
	}
	stats := tracker.Stats()
	if stats.Hits != 1 || stats.Entries == 0 {
		t.Fatalf("unexpected tracker stats: %+v", stats)
	}
}

func TestPromptCacheWithoutCacheControlDoesNotCreateOnNewTurn(t *testing.T) {
	tracker := newPromptCacheTracker(time.Hour)
	base := &ClaudeRequest{
		Model:    "claude-sonnet-4.5",
		System:   strings.Repeat("stable system prompt ", 500),
		Messages: []ClaudeMessage{{Role: "user", Content: "first turn"}},
	}
	first := tracker.BuildClaudeProfile(base, 4096)
	tracker.Update("acct", first)

	followup := *base
	followup.Messages = append(append([]ClaudeMessage(nil), base.Messages...), ClaudeMessage{Role: "assistant", Content: "answer"}, ClaudeMessage{Role: "user", Content: "next turn"})
	usage := tracker.Compute("acct", tracker.BuildClaudeProfile(&followup, 4600))
	if usage.CacheReadInputTokens == 0 || usage.CacheCreationInputTokens != 0 {
		t.Fatalf("expected stable-prefix read without a new default creation, got %+v", usage)
	}
}

func TestPromptCacheEvictsLeastRecentlyUsedEntry(t *testing.T) {
	tracker := newPromptCacheTracker(time.Hour)
	tracker.maxEntriesPerAccount = 1
	build := func(text string) *promptCacheProfile {
		return tracker.BuildClaudeProfile(&ClaudeRequest{
			Model:    "claude-sonnet-4.5",
			Messages: []ClaudeMessage{{Role: "user", Content: strings.Repeat(text, 1200)}},
		}, 8192)
	}
	first, second := build("first"), build("second")
	tracker.Update("acct", first)
	tracker.Update("acct", second)
	if stats := tracker.Stats(); stats.Entries != 1 || stats.Evictions != 1 {
		t.Fatalf("expected one LRU eviction, got %+v", stats)
	}
}

// TestPromptCacheStableAcrossBillingHeaderDrift verifies that Claude Code's
// per-request "x-anthropic-billing-header: cc_version=...; cch=...;" system
// block (whose content drifts on every request) does not break cache hits.
// The tracker should ignore that metadata when fingerprinting cached prefixes.
func TestPromptCacheStableAcrossBillingHeaderDrift(t *testing.T) {
	tracker := newPromptCacheTracker(time.Hour)
	mainSystem := strings.Repeat("You are a helpful coding assistant with deep knowledge of Go, Rust, Python, and TypeScript. ", 80)

	build := func(billingHdr string) *ClaudeRequest {
		return &ClaudeRequest{
			Model: "claude-sonnet-4.5",
			System: []interface{}{
				map[string]interface{}{
					"type": "text",
					"text": billingHdr,
				},
				map[string]interface{}{
					"type": "text",
					"text": mainSystem,
					"cache_control": map[string]interface{}{
						"type": "ephemeral",
					},
				},
			},
			Messages: []ClaudeMessage{{Role: "user", Content: "hello world"}},
		}
	}

	req1 := build("x-anthropic-billing-header: cc_version=2.1.87.1; cch=aaaa;")
	profile1 := tracker.BuildClaudeProfile(req1, 2048)
	if profile1 == nil {
		t.Fatalf("profile1 should be built")
	}
	first := tracker.Compute("acct-1", profile1)
	if first.CacheReadInputTokens != 0 {
		t.Fatalf("expected no cache read on first request, got %+v", first)
	}
	tracker.Update("acct-1", profile1)

	req2 := build("x-anthropic-billing-header: cc_version=2.1.87.42; cch=bbbb; padding=xxyyzz;")
	profile2 := tracker.BuildClaudeProfile(req2, 2048)
	if profile2 == nil {
		t.Fatalf("profile2 should be built")
	}
	second := tracker.Compute("acct-1", profile2)
	if second.CacheReadInputTokens == 0 {
		t.Fatalf("expected cache read after billing header drift, got %+v", second)
	}
}

func TestPromptCacheStableWhenBillingHeaderAppearsOrDisappears(t *testing.T) {
	tracker := newPromptCacheTracker(time.Hour)
	mainSystem := strings.Repeat("You are a helpful coding assistant with deep knowledge of Go, Rust, Python, and TypeScript. ", 80)

	build := func(includeBilling bool) *ClaudeRequest {
		system := []interface{}{}
		if includeBilling {
			system = append(system, map[string]interface{}{
				"type": "text",
				"text": "x-anthropic-billing-header: cc_version=2.1.87.1; cch=aaaa;",
			})
		}
		system = append(system, map[string]interface{}{
			"type": "text",
			"text": mainSystem,
			"cache_control": map[string]interface{}{
				"type": "ephemeral",
			},
		})
		return &ClaudeRequest{
			Model:    "claude-sonnet-4.5",
			System:   system,
			Messages: []ClaudeMessage{{Role: "user", Content: "hello world"}},
		}
	}

	withBilling := tracker.BuildClaudeProfile(build(true), 2048)
	if withBilling == nil {
		t.Fatalf("profile with billing header should be built")
	}
	tracker.Update("acct-1", withBilling)

	withoutBilling := tracker.BuildClaudeProfile(build(false), 2048)
	if withoutBilling == nil {
		t.Fatalf("profile without billing header should be built")
	}
	result := tracker.Compute("acct-1", withoutBilling)
	if result.CacheReadInputTokens == 0 {
		t.Fatalf("expected cache read when billing header disappears, got %+v", result)
	}
}

func TestCanonicalCacheValueIgnoresPositionKeys(t *testing.T) {
	first := canonicalizeCacheValue(stripCachePositionKeys(map[string]interface{}{
		"kind":         "system",
		"system_index": 0,
		"block": map[string]interface{}{
			"type": "text",
			"text": "stable",
		},
	}))
	second := canonicalizeCacheValue(stripCachePositionKeys(map[string]interface{}{
		"kind":         "system",
		"system_index": 1,
		"block": map[string]interface{}{
			"type": "text",
			"text": "stable",
		},
	}))
	if first != second {
		t.Fatalf("expected position keys to be ignored, got %q vs %q", first, second)
	}
}

func TestCanonicalCacheValuePreservesSemanticPositionKeys(t *testing.T) {
	first := canonicalizeCacheValue(map[string]interface{}{
		"kind": "system",
		"block": map[string]interface{}{
			"type":        "text",
			"text":        "stable",
			"block_index": 1,
		},
	})
	second := canonicalizeCacheValue(map[string]interface{}{
		"kind": "system",
		"block": map[string]interface{}{
			"type":        "text",
			"text":        "stable",
			"block_index": 2,
		},
	})
	if first == second {
		t.Fatalf("expected semantic block_index fields to remain fingerprinted")
	}
}

// TestPromptCacheImplicitBreakpointAtMessageEnd verifies that once any
// explicit cache_control breakpoint has been seen, subsequent message-end
// boundaries act as implicit breakpoints. This allows multi-turn conversations
// to hit earlier stored prefix fingerprints even when the newest messages
// lack explicit cache_control.
func TestPromptCacheImplicitBreakpointAtMessageEnd(t *testing.T) {
	tracker := newPromptCacheTracker(time.Hour)
	systemText := strings.Repeat("You are a helpful coding assistant with deep knowledge of Go, Rust, Python, and TypeScript. ", 80)

	baseSystem := []interface{}{
		map[string]interface{}{
			"type": "text",
			"text": systemText,
			"cache_control": map[string]interface{}{
				"type": "ephemeral",
			},
		},
	}

	// Round 1: single user message.
	req1 := &ClaudeRequest{
		Model:    "claude-sonnet-4.5",
		System:   baseSystem,
		Messages: []ClaudeMessage{{Role: "user", Content: "question one"}},
	}
	profile1 := tracker.BuildClaudeProfile(req1, 2048)
	if profile1 == nil {
		t.Fatalf("profile1 should be built")
	}
	tracker.Update("acct-1", profile1)

	// Round 2: conversation continues with new messages. The latest user
	// message has no explicit cache_control; it should still hit the stored
	// prefix via the implicit message-end breakpoint.
	req2 := &ClaudeRequest{
		Model:  "claude-sonnet-4.5",
		System: baseSystem,
		Messages: []ClaudeMessage{
			{Role: "user", Content: "question one"},
			{Role: "assistant", Content: "answer one"},
			{Role: "user", Content: "follow-up question"},
		},
	}
	profile2 := tracker.BuildClaudeProfile(req2, 4096)
	if profile2 == nil {
		t.Fatalf("profile2 should be built")
	}
	result := tracker.Compute("acct-1", profile2)
	if result.CacheReadInputTokens == 0 {
		t.Fatalf("expected cache read via implicit message-end breakpoint, got %+v", result)
	}
}
