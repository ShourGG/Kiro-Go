package proxy

import (
	"kiro-go/config"
	"path/filepath"
	"testing"
)

// TestGetContextWindowSize verifies models are classified into the correct
// context window. This drives the input-token count that clients use to decide
// when to compact; misclassifying opus-4.8 or opus-5 (1M) as 200K under-reports
// tokens by 5x and prevents timely compaction.
func TestGetContextWindowSize(t *testing.T) {
	cases := []struct {
		model string
		want  int
	}{
		{"claude-opus-4.8", 256_000},
		{"claude-opus-5", 256_000},
		{"claude-sonnet-4.5", 256_000},
		{"unknown-model", 256_000},
	}
	for _, c := range cases {
		if got := getContextWindowSize(c.model); got != c.want {
			t.Errorf("getContextWindowSize(%q) = %d, want %d", c.model, got, c.want)
		}
	}
}

func TestContextWindowForAnthropicRequestUsesExplicitOneMillionCapability(t *testing.T) {
	if got := contextWindowForAnthropicRequest("claude-opus-4-8", "prompt-caching-2024-07-31,context-1m-2025-08-07"); got != 1_000_000 {
		t.Fatalf("explicit 1M beta = %d, want 1000000", got)
	}
	if got := contextWindowForAnthropicRequest("claude-opus-4-8", "prompt-caching-2024-07-31"); got != 256_000 {
		t.Fatalf("ordinary beta = %d, want 256000", got)
	}
}

func TestConfiguredModelContextWindowOverridesDefault(t *testing.T) {
	if err := config.Init(filepath.Join(t.TempDir(), "config.json")); err != nil {
		t.Fatalf("init config: %v", err)
	}
	if err := config.UpdateModelContextWindows(map[string]int{"claude-opus-4-8": 1_000_000}); err != nil {
		t.Fatalf("set override: %v", err)
	}
	if got := getContextWindowSize("CLAUDE-OPUS-4-8"); got != 1_000_000 {
		t.Fatalf("configured 1M model = %d, want 1000000", got)
	}
}
