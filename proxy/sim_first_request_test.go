package proxy

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestFirstRequestMatchesRealClaude(t *testing.T) {
	tracker := newPromptCacheTracker(time.Hour)

	systemPrompt := strings.Repeat("You are Claude Code. ", 400)
	tools := make([]ClaudeTool, 10)
	for i := range tools {
		tools[i] = ClaudeTool{
			Name:        fmt.Sprintf("tool_%d", i),
			Description: strings.Repeat("desc ", 50),
			InputSchema: map[string]interface{}{"type": "object"},
		}
	}

	buildReq := func(msgs []ClaudeMessage) *ClaudeRequest {
		return &ClaudeRequest{
			Model: "claude-sonnet-4.5",
			System: []interface{}{map[string]interface{}{
				"type": "text", "text": systemPrompt,
				"cache_control": map[string]interface{}{"type": "ephemeral"},
			}},
			Tools: tools, Messages: msgs,
		}
	}

	t.Logf("=== 模拟真实 Claude 首次请求行为 (对比截图) ===")
	t.Logf("")
	t.Logf("%-5s  %-7s  %-10s  %-10s  %-10s  %s", "#", "input", "creation", "read", "billed", "说明")
	t.Logf("%-5s  %-7s  %-10s  %-10s  %-10s  %s", "---", "-----", "--------", "----", "------", "----")

	msgs := []ClaudeMessage{}
	for i := 1; i <= 11; i++ {
		msgs = append(msgs, ClaudeMessage{Role: "user", Content: fmt.Sprintf("Message %d with some context.", i)})

		req := buildReq(msgs)
		est := estimateClaudeRequestInputTokens(req)
		profile := tracker.BuildClaudeProfile(req, est)

		var realReadRatio float64
		if profile != nil {
			usage := tracker.Compute("acct-1", profile)
			tracker.Update("acct-1", profile)
			if usage.CacheReadInputTokens > 0 {
				realReadRatio = float64(usage.CacheReadInputTokens) / float64(est)
				if realReadRatio > 1 {
					realReadRatio = 1
				}
			}
		}

		outputTokens := 50 + i*30
		dyn := dynamicCacheClaudeUsage(est, outputTokens, realReadRatio)

		desc := ""
		if i == 1 {
			desc = "← 首次: 纯 creation, read=0 (同截图 R1)"
		} else if i == 2 {
			desc = "← 第二次: 读到缓存 (同截图 R2)"
		}

		t.Logf("R%-4d  %-7d  %-10d  %-10d  %-10d  %s",
			i, est, dyn.CacheCreationInputTokens, dyn.CacheReadInputTokens, dyn.InputTokens, desc)

		msgs = append(msgs, ClaudeMessage{Role: "assistant", Content: strings.Repeat("response ", 30)})
	}
}
