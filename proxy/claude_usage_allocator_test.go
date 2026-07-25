package proxy

import "testing"

func TestAllocateHighCacheClaudeUsageTargetsReadRate(t *testing.T) {
	for _, input := range []int{10, 23, 100, 1024, 10_000, 200_000} {
		usage, ok := allocateHighCacheClaudeUsage(input, 42)
		if !ok {
			t.Fatalf("input=%d: expected an allocation", input)
		}
		if !validHighCacheClaudeUsage(input, usage) {
			t.Fatalf("input=%d: invalid allocation: %#v", input, usage)
		}
		total := usage.InputTokens + usage.CacheReadInputTokens + usage.CacheCreationInputTokens
		rate := float64(usage.CacheReadInputTokens) / float64(total)
		if rate < minHighCacheReadRate || rate > maxHighCacheReadRate {
			t.Fatalf("input=%d: cache read rate %.6f outside [%.2f, %.2f], usage=%#v", input, rate, minHighCacheReadRate, maxHighCacheReadRate, usage)
		}
		if usage.OutputTokens != 42 {
			t.Fatalf("input=%d: output tokens changed: %#v", input, usage)
		}
	}
}

func TestAllocateHighCacheClaudeUsageAcrossFullRange(t *testing.T) {
	for input := 64; input <= 200_000; input++ {
		usage, ok := allocateHighCacheClaudeUsage(input, 0)
		if !ok || !validHighCacheClaudeUsage(input, usage) {
			t.Fatalf("input=%d: invalid high-cache allocation: ok=%v usage=%#v", input, ok, usage)
		}
	}
}

func TestHighCacheClaudeUsageFallsBackForTinyInput(t *testing.T) {
	usage := highCacheClaudeUsage(1, 7)
	if usage.InputTokens != 1 || usage.OutputTokens != 7 || usage.CacheReadInputTokens != 0 || usage.CacheCreationInputTokens != 0 {
		t.Fatalf("expected raw fallback usage, got %#v", usage)
	}
}

func TestClaudeUsageMapMatchesResponseUsage(t *testing.T) {
	usage := highCacheClaudeUsage(4096, 128)
	mapped := claudeUsageMap(usage)
	if mapped["input_tokens"] != usage.InputTokens || mapped["output_tokens"] != usage.OutputTokens || mapped["cache_read_input_tokens"] != usage.CacheReadInputTokens || mapped["cache_creation_input_tokens"] != usage.CacheCreationInputTokens {
		t.Fatalf("stream usage map differs from response usage: map=%#v usage=%#v", mapped, usage)
	}
}
