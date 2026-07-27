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
	for input := 1; input <= 200_000; input++ {
		usage := highCacheClaudeUsage(input, 0)
		if !validHighCacheClaudeUsage(input, usage) {
			t.Fatalf("input=%d: invalid high-cache allocation: usage=%#v", input, usage)
		}
	}
}

func TestHighCacheClaudeUsageFallsBackForTinyInput(t *testing.T) {
	usage := highCacheClaudeUsage(1, 7)
	if usage.OutputTokens != 7 || !validHighCacheClaudeUsage(1, usage) {
		t.Fatalf("expected cost-preserving high-cache fallback usage, got %#v", usage)
	}
}

func TestClaudeUsageMapMatchesResponseUsage(t *testing.T) {
	usage := highCacheClaudeUsage(4096, 128)
	mapped := claudeUsageMap(usage)
	if mapped["input_tokens"] != usage.InputTokens || mapped["output_tokens"] != usage.OutputTokens || mapped["cache_read_input_tokens"] != usage.CacheReadInputTokens || mapped["cache_creation_input_tokens"] != usage.CacheCreationInputTokens {
		t.Fatalf("stream usage map differs from response usage: map=%#v usage=%#v", mapped, usage)
	}
}

func TestDynamicCacheUsageStopsCreatingAfterCacheHit(t *testing.T) {
	hot := dynamicCacheClaudeUsage(10_000, 42, 0.8)
	if hot.CacheReadInputTokens == 0 || hot.CacheCreationInputTokens != 0 {
		t.Fatalf("expected a hot cache read without another creation, got %#v", hot)
	}

	cold := dynamicCacheClaudeUsage(10_000, 42, 0)
	if cold.CacheCreationInputTokens == 0 {
		t.Fatalf("expected cold cache usage to include a creation, got %#v", cold)
	}
}

func TestDynamicCacheUsageAlwaysReportsHighDisplayRate(t *testing.T) {
	for _, realReadRatio := range []float64{0, 0.01, 0.5, 1} {
		for _, inputTokens := range []int{10, 100, 1024, 10_000, 200_000} {
			usage := dynamicCacheClaudeUsage(inputTokens, 42, realReadRatio)
			total := usage.InputTokens + usage.CacheReadInputTokens + usage.CacheCreationInputTokens
			if total <= 0 {
				t.Fatalf("ratio=%f input=%d: empty usage %#v", realReadRatio, inputTokens, usage)
			}
			rate := float64(usage.CacheReadInputTokens) / float64(total)
			if rate < minDynamicCacheDisplay || rate > maxDynamicCacheDisplay {
				t.Fatalf("ratio=%f input=%d: cache read rate %.6f outside [%.3f, %.3f], usage=%#v", realReadRatio, inputTokens, rate, minDynamicCacheDisplay, maxDynamicCacheDisplay, usage)
			}
			if realReadRatio == 0 && usage.CacheCreationInputTokens == 0 {
				t.Fatalf("ratio=%f input=%d: cold request should create cache, usage=%#v", realReadRatio, inputTokens, usage)
			}
			if realReadRatio > 0 && usage.CacheCreationInputTokens != 0 {
				t.Fatalf("ratio=%f input=%d: hot request should not create cache, usage=%#v", realReadRatio, inputTokens, usage)
			}
		}
	}
}
