package proxy

import (
	"errors"
	"testing"
)

func TestAccountFailureClassifiers(t *testing.T) {
	tests := []struct {
		name string
		fn   func(string) bool
		msg  string
	}{
		{name: "quota", fn: isQuotaErrorMessage, msg: "HTTP 429: quota exhausted"},
		{name: "overage", fn: isOverageErrorMessage, msg: "HTTP 402 from Kiro IDE: OVERAGE limit exceeded"},
		{name: "suspension", fn: isSuspensionErrorMessage, msg: "Your User ID temporarily is suspended"},
		{name: "profile", fn: isProfileUnavailableErrorMessage, msg: "no available Kiro profile"},
		{name: "auth", fn: isAuthErrorMessage, msg: "Authentication failed - token invalid or expired"},
	}

	for _, tc := range tests {
		if !tc.fn(tc.msg) {
			t.Fatalf("%s classifier did not match %q", tc.name, tc.msg)
		}
	}
}

func TestUpstreamErrorResponse(t *testing.T) {
	tests := []struct {
		err        error
		wantStatus int
		wantType   string
	}{
		{errors.New("quota exhausted on Kiro CLI"), 429, "rate_limit_error"},
		{errors.New("HTTP 502: Upstream service temporarily unavailable"), 503, "api_error"},
		{errors.New("HTTP 500: malformed upstream response"), 500, "api_error"},
	}

	for _, tc := range tests {
		status, errType := upstreamErrorResponse(tc.err, "api_error")
		if status != tc.wantStatus || errType != tc.wantType {
			t.Fatalf("upstreamErrorResponse(%q) = (%d, %q), want (%d, %q)", tc.err, status, errType, tc.wantStatus, tc.wantType)
		}
	}
}
