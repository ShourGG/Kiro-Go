package proxy

import (
	"encoding/json"
	"kiro-go/config"
	accountpool "kiro-go/pool"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

const (
	testCredentialImportKey = "test-credential-import-key"
	testKiroAPIKey          = "ksk_test_received_key"
)

func TestCredentialImportReceiverCreatesAPIKeyAccount(t *testing.T) {
	h := newCredentialImportTestHandler(t)
	configureCredentialImportKey(t, testCredentialImportKey)

	recorder := callCredentialImportReceiver(t, h, testCredentialImportKey, `{"kiroApiKey":"`+testKiroAPIKey+`|eu-central-1"}`)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if strings.Contains(recorder.Body.String(), testKiroAPIKey) || strings.Contains(recorder.Body.String(), testCredentialImportKey) {
		t.Fatalf("response exposed a credential: %s", recorder.Body.String())
	}
	var response struct {
		Success bool   `json:"success"`
		Created bool   `json:"created"`
		ID      string `json:"id"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !response.Success || !response.Created || response.ID == "" {
		t.Fatalf("response = %+v", response)
	}

	accounts := config.GetAccounts()
	if len(accounts) != 1 {
		t.Fatalf("accounts = %d, want 1", len(accounts))
	}
	account := accounts[0]
	if account.ID != response.ID || account.KiroApiKey != testKiroAPIKey || account.AccessToken != testKiroAPIKey {
		t.Fatalf("unexpected credential account: %+v", account)
	}
	if account.AuthMethod != "api_key" || account.Region != "eu-central-1" || !account.Enabled {
		t.Fatalf("unexpected normalized account: %+v", account)
	}
}

func TestCredentialImportReceiverIsIdempotent(t *testing.T) {
	h := newCredentialImportTestHandler(t)
	configureCredentialImportKey(t, testCredentialImportKey)
	body := `{"kiroApiKey":"` + testKiroAPIKey + `"}`

	first := callCredentialImportReceiver(t, h, testCredentialImportKey, body)
	second := callCredentialImportReceiver(t, h, testCredentialImportKey, body)
	if first.Code != http.StatusOK || second.Code != http.StatusOK {
		t.Fatalf("statuses = %d, %d", first.Code, second.Code)
	}
	var response struct {
		Success bool `json:"success"`
		Created bool `json:"created"`
	}
	if err := json.Unmarshal(second.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode duplicate response: %v", err)
	}
	if !response.Success || response.Created {
		t.Fatalf("duplicate response = %+v", response)
	}
	if accounts := config.GetAccounts(); len(accounts) != 1 {
		t.Fatalf("accounts = %d, want 1", len(accounts))
	}
}

func TestCredentialImportReceiverRejectsUnauthorizedBeforeParsing(t *testing.T) {
	h := newCredentialImportTestHandler(t)
	configureCredentialImportKey(t, testCredentialImportKey)

	for _, key := range []string{"", "wrong-key"} {
		recorder := callCredentialImportReceiver(t, h, key, `{"kiroApiKey":"`+testKiroAPIKey+`"}`)
		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("key %q status = %d, body = %s", key, recorder.Code, recorder.Body.String())
		}
	}
	if accounts := config.GetAccounts(); len(accounts) != 0 {
		t.Fatalf("unauthorized request persisted accounts: %+v", accounts)
	}
}

func TestCredentialImportReceiverRejectsInvalidPayload(t *testing.T) {
	h := newCredentialImportTestHandler(t)
	configureCredentialImportKey(t, testCredentialImportKey)

	for _, body := range []string{
		`{"kiroApiKey":""}`,
		`{"kiroApiKey":"` + testKiroAPIKey + `","extra":true}`,
		`{"kiroApiKey":"` + testKiroAPIKey + `"} {}`,
	} {
		recorder := callCredentialImportReceiver(t, h, testCredentialImportKey, body)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("body %q status = %d, response = %s", body, recorder.Code, recorder.Body.String())
		}
	}
	if accounts := config.GetAccounts(); len(accounts) != 0 {
		t.Fatalf("invalid request persisted accounts: %+v", accounts)
	}
}

func TestCredentialImportReceiverRequiresConfiguration(t *testing.T) {
	h := newCredentialImportTestHandler(t)
	recorder := callCredentialImportReceiver(t, h, testCredentialImportKey, `{"kiroApiKey":"`+testKiroAPIKey+`"}`)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
}

func TestCredentialImportReceiverRejectsOtherMethods(t *testing.T) {
	h := newCredentialImportTestHandler(t)
	configureCredentialImportKey(t, testCredentialImportKey)
	req := httptest.NewRequest(http.MethodGet, credentialImportPath, nil)
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusMethodNotAllowed || recorder.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("status = %d, allow = %q", recorder.Code, recorder.Header().Get("Allow"))
	}
}

func TestCredentialImportSettingsAPIHidesImportKey(t *testing.T) {
	h := newCredentialImportTestHandler(t)
	configureCredentialImportKey(t, testCredentialImportKey)

	req := httptest.NewRequest(http.MethodGet, "/admin/api/credential-import", nil)
	req.Header.Set("X-Admin-Password", config.GetPassword())
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	if strings.Contains(recorder.Body.String(), testCredentialImportKey) || strings.Contains(recorder.Body.String(), "importKey") {
		t.Fatalf("settings response exposed the import key: %s", recorder.Body.String())
	}
	var response struct {
		Path         string `json:"path"`
		HasImportKey bool   `json:"hasImportKey"`
		Configured   bool   `json:"configured"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if response.Path != credentialImportPath || !response.HasImportKey || !response.Configured {
		t.Fatalf("response = %+v", response)
	}
}

func TestCredentialImportSettingsUpdatePreservesAndClearsSavedKey(t *testing.T) {
	h := newCredentialImportTestHandler(t)
	configureCredentialImportKey(t, testCredentialImportKey)

	updateCredentialImportSettings(t, h, `{"importKey":"","clearImportKey":false}`)
	if got := config.GetCredentialImportKey(); got != testCredentialImportKey {
		t.Fatalf("preserved key = %q", got)
	}
	updateCredentialImportSettings(t, h, `{"importKey":"","clearImportKey":true}`)
	if got := config.GetCredentialImportKey(); got != "" {
		t.Fatalf("cleared key = %q", got)
	}
}

func newCredentialImportTestHandler(t *testing.T) *Handler {
	t.Helper()
	if err := config.Init(filepath.Join(t.TempDir(), "config.json")); err != nil {
		t.Fatalf("config.Init: %v", err)
	}
	pool := accountpool.GetPool()
	pool.Reload()
	return &Handler{pool: pool}
}

func configureCredentialImportKey(t *testing.T, importKey string) {
	t.Helper()
	if err := config.UpdateCredentialImportKey(importKey); err != nil {
		t.Fatalf("configure credential import key: %v", err)
	}
}

func callCredentialImportReceiver(t *testing.T, h *Handler, importKey, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, credentialImportPath, strings.NewReader(body))
	if importKey != "" {
		req.Header.Set(credentialImportHeader, importKey)
	}
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, req)
	return recorder
}

func updateCredentialImportSettings(t *testing.T, h *Handler, body string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/admin/api/credential-import", strings.NewReader(body))
	req.Header.Set("X-Admin-Password", config.GetPassword())
	recorder := httptest.NewRecorder()
	h.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusOK {
		t.Fatalf("settings status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
}
