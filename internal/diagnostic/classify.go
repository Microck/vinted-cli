// Package diagnostic classifies local command failures without returning raw output.
package diagnostic

import "strings"

// Result contains fixed labels only; it never includes command output.
type Result struct {
	ExitCode   int      `json:"exit_code"`
	Category   string   `json:"category"`
	Diagnostic string   `json:"diagnostic,omitempty"`
	Signals    []string `json:"signals,omitempty"`
}

// Classify is a pure function. It neither runs commands nor reads credentials.
func Classify(code int, stderr string) Result {
	categories := map[int]string{0: "success", 1: "generic", 2: "usage", 3: "auth", 4: "not_found", 5: "blocked", 6: "network", 7: "api_changed", 130: "interrupted"}
	category, ok := categories[code]
	if !ok {
		category = "unknown"
	}
	out := Result{ExitCode: code, Category: category}
	if code == 0 {
		return out
	}
	out.Diagnostic = "not_available"
	if strings.Contains(stderr, "protocol_error") {
		out.Diagnostic = "protocol_error_without_detail"
	}
	known := []string{"invalid_cookie_rotation", "cookie_limit", "replacement_cookie_rejected", "renewal_redirect", "renewal_rejected", "response_not_json", "invalid_refresh_token", "invalid_access_token", "unsupported_token_type", "invalid_token_lifetime", "missing_token_expiry", "invalid_token_expiry", "success_check_failed", "missing_set_cookie", "protected_cookie_not_replaced", "no_renewal_evidence", "unknown"}
	for _, value := range known {
		if strings.Contains(stderr, "[diagnostic: "+value+"]") {
			out.Diagnostic = value
			break
		}
	}
	text := strings.ToLower(stderr)
	for _, p := range []struct{ phrase, label string }{{"could not complete the operation", "engine_transport_uncertain"}, {"context deadline exceeded", "deadline_exceeded"}, {"permission denied", "permission_denied"}, {"no such file or directory", "file_missing"}, {"no session", "no_session"}, {"accesso negato", "access_denied"}, {"captcha", "challenge"}} {
		if strings.Contains(text, p.phrase) {
			out.Signals = append(out.Signals, p.label)
		}
	}
	return out
}
