package proxy

import (
	"kiro-go/config"
	accountpool "kiro-go/pool"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStatsExposePromptCacheDiagnostics(t *testing.T) {
	if err := config.Init(t.TempDir() + "/config.json"); err != nil {
		t.Fatalf("config.Init: %v", err)
	}

	h := &Handler{
		pool:        accountpool.GetPool(),
		promptCache: newPromptCacheTracker(defaultPromptCacheTTL),
	}
	recorder := httptest.NewRecorder()
	h.handleStats(recorder, httptest.NewRequest("GET", "/v1/stats", nil))
	if !strings.Contains(recorder.Body.String(), "promptCache") {
		t.Fatalf("expected prompt cache diagnostics, got %s", recorder.Body.String())
	}
}
