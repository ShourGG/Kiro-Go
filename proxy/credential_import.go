package proxy

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"kiro-go/auth"
	"kiro-go/config"
	"kiro-go/logger"
	"net/http"
	"strings"
)

const (
	credentialImportPath      = "/api/admin/credentials/kiro-api-key"
	credentialImportHeader    = "x-credential-import-key"
	credentialImportBodyLimit = 64 << 10
)

type credentialImportPayload struct {
	KiroAPIKey string `json:"kiroApiKey"`
}

func (h *Handler) apiGetCredentialImportSettings(w http.ResponseWriter, _ *http.Request) {
	hasImportKey := config.GetCredentialImportKey() != ""
	json.NewEncoder(w).Encode(map[string]interface{}{
		"path":         credentialImportPath,
		"hasImportKey": hasImportKey,
		"configured":   hasImportKey,
	})
}

func (h *Handler) apiUpdateCredentialImportSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ImportKey      string `json:"importKey"`
		ClearImportKey bool   `json:"clearImportKey"`
	}
	if err := decodeSingleJSON(w, r, 16<<10, &req); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}

	importKey := config.GetCredentialImportKey()
	switch {
	case req.ClearImportKey:
		importKey = ""
	case strings.TrimSpace(req.ImportKey) != "":
		importKey = req.ImportKey
	}

	if err := config.UpdateCredentialImportKey(importKey); err != nil {
		writeJSONError(w, http.StatusInternalServerError, "Failed to save credential import key")
		return
	}
	json.NewEncoder(w).Encode(map[string]bool{"success": true})
}

func (h *Handler) apiReceiveKiroAPIKey(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSONError(w, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}

	expectedKey := config.GetCredentialImportKey()
	if expectedKey == "" {
		writeJSONError(w, http.StatusServiceUnavailable, "Credential import is not configured")
		return
	}
	providedKey := strings.TrimSpace(r.Header.Get(credentialImportHeader))
	expectedSum := sha256.Sum256([]byte(expectedKey))
	providedSum := sha256.Sum256([]byte(providedKey))
	if providedKey == "" || subtle.ConstantTimeCompare(providedSum[:], expectedSum[:]) != 1 {
		writeJSONError(w, http.StatusUnauthorized, "Unauthorized")
		return
	}

	var payload credentialImportPayload
	if err := decodeSingleJSON(w, r, credentialImportBodyLimit, &payload); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid JSON")
		return
	}
	account := config.Account{
		ID:         auth.GenerateAccountID(),
		KiroApiKey: payload.KiroAPIKey,
		AuthMethod: "api_key",
		Provider:   "APIKey",
		Enabled:    true,
	}
	if err := config.NormalizeAPIKeyAccount(&account); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	h.credentialImportMu.Lock()
	defer h.credentialImportMu.Unlock()
	if config.AccountAPIKeyExists(account.KiroApiKey) {
		json.NewEncoder(w).Encode(map[string]interface{}{
			"success": true,
			"created": false,
		})
		return
	}
	if err := config.AddAccount(account); err != nil {
		if errors.Is(err, config.ErrDuplicateAPIKey) {
			json.NewEncoder(w).Encode(map[string]interface{}{
				"success": true,
				"created": false,
			})
			return
		}
		logger.Errorf("[CredentialImport] Failed to persist received API key account: %v", err)
		writeJSONError(w, http.StatusInternalServerError, "Failed to save credential")
		return
	}

	h.pool.Reload()
	logger.Infof("[CredentialImport] Received Kiro API key as account %s", account.ID)
	json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"created": true,
		"id":      account.ID,
	})
}

func decodeSingleJSON(w http.ResponseWriter, r *http.Request, maxBytes int64, destination interface{}) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("request body must contain exactly one JSON value")
	}
	return nil
}

func writeJSONError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": message})
}
