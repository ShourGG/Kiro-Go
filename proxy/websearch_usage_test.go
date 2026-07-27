package proxy

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWebSearchLoopJSONUsesUpstreamUsage(t *testing.T) {
	recorder := httptest.NewRecorder()
	(&Handler{}).renderWebSearchLoopJSON(recorder, "claude-sonnet-4", nil, "end_turn", 4096, 32)

	var response struct {
		Usage ClaudeUsage `json:"usage"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if response.Usage.InputTokens != 4096 || response.Usage.OutputTokens != 32 || response.Usage.CacheReadInputTokens != 0 || response.Usage.CacheCreationInputTokens != 0 {
		t.Fatalf("expected unmodified upstream JSON usage, got %#v", response.Usage)
	}
}

func TestWebSearchLoopSSEUsageUsesUpstreamUsage(t *testing.T) {
	recorder := httptest.NewRecorder()
	(&Handler{}).renderWebSearchLoopSSE(recorder, "claude-sonnet-4", nil, "end_turn", 4096, 32)

	data := recorder.Body.String()
	if !strings.Contains(data, "event: message_delta") || !strings.Contains(data, "\"cache_read_input_tokens\":0") || !strings.Contains(data, "\"cache_creation_input_tokens\":0") {
		t.Fatalf("final SSE usage did not preserve zero cache fields: %s", data)
	}
	if !strings.Contains(data, "\"output_tokens\":32") {
		t.Fatalf("final SSE usage did not include output tokens: %s", data)
	}
}
