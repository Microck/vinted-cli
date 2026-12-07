package galleton

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sdk "github.com/Microck/galleton/client"
)

func TestProtocolDiagnosticDoesNotExposeUpstreamText(t *testing.T) {
	for _, tc := range []struct{ message, want string }{
		{"The provider returned an invalid or unsupported cookie rotation.", "invalid_cookie_rotation"},
		{"The provider returned more cookies than the session limit.", "cookie_limit"},
		{"The provider cookie rotation included a rejected replacement cookie.", "replacement_cookie_rejected"},
		{"The provider redirected renewal; redirects are intentionally not followed.", "renewal_redirect"},
		{"The provider rejected the renewal request.", "renewal_rejected"},
		{"Expected a JSON renewal response.", "response_not_json"},
		{"Invalid replacement refresh token.", "invalid_refresh_token"},
		{"The configured access-token field is missing or invalid.", "invalid_access_token"},
		{"Only OAuth Bearer access tokens are supported.", "unsupported_token_type"},
		{"Invalid token lifetime.", "invalid_token_lifetime"},
		{"Missing absolute token expiry.", "missing_token_expiry"},
		{"Invalid absolute token expiry.", "invalid_token_expiry"},
		{"The adapter's success check did not pass.", "success_check_failed"},
		{"The adapter requires a valid Set-Cookie renewal response.", "missing_set_cookie"},
		{"The renewal response did not replace every protected credential cookie.", "protected_cookie_not_replaced"},
		{"No renewal evidence: configure a token field, a success field, or require replacement cookies.", "no_renewal_evidence"},
		{"The renewal response did not match the adapter. Inspect the adapter and reconnect.", "unknown"},
		{"cookie=SECRET-UNTRUSTED", "unknown"},
	} {
		err := safeError(context.Background(), &sdk.Error{Status: 502, Code: "protocol_error", Message: tc.message}).(*Error)
		if err.Diagnostic != tc.want || strings.Contains(err.Error(), "SECRET-UNTRUSTED") {
			t.Fatalf("unexpected diagnostic: %#v", err)
		}
	}
}

func TestConnectReadsStoredProtocolClassification(t *testing.T) {
	var calls []string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method)
		if r.Method == http.MethodPut {
			w.WriteHeader(http.StatusBadGateway)
			fmt.Fprint(w, `{"error":{"code":"protocol_error","message":"generic"}}`)
			return
		}
		fmt.Fprint(w, `{"id":"test","status":"protocol_error","error":{"code":"protocol_error","message":"The adapter requires a valid Set-Cookie renewal response."}}`)
	}))
	defer s.Close()
	c, err := New(s.URL, "local-token")
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Connect(context.Background(), "test", Credentials{Provider: "vinted"})
	got, ok := err.(*Error)
	if !ok || got.Status != http.StatusBadGateway || got.Diagnostic != "missing_set_cookie" {
		t.Fatalf("unexpected result: %#v", err)
	}
	if strings.Join(calls, ",") != "PUT,GET" {
		t.Fatalf("unexpected requests: %v", calls)
	}
}

func TestRefreshReadsStoredProtocolClassification(t *testing.T) {
	for _, tc := range []struct {
		name, response, stored, wantCode, wantDiagnostic, wantCalls string
		statusFailure                                               bool
	}{
		{"unknown response", `{"error":{"code":"protocol_error","message":"generic"}}`, `{"id":"test","status":"protocol_error","error":{"code":"protocol_error","message":"The adapter requires a valid Set-Cookie renewal response."}}`, "protocol_error", "missing_set_cookie", "POST,GET", false},
		{"known response", `{"error":{"code":"protocol_error","message":"The provider rejected the renewal request."}}`, `{}`, "protocol_error", "renewal_rejected", "POST", false},
		{"unknown stored message", `{"error":{"code":"protocol_error","message":"generic"}}`, `{"id":"test","status":"protocol_error","error":{"code":"protocol_error","message":"cookie=SECRET-UNTRUSTED"}}`, "protocol_error", "unknown", "POST,GET", false},
		{"different session", `{"error":{"code":"protocol_error","message":"generic"}}`, `{"id":"other","status":"protocol_error","error":{"code":"protocol_error","message":"The adapter requires a valid Set-Cookie renewal response."}}`, "protocol_error", "unknown", "POST,GET", false},
		{"missing session id", `{"error":{"code":"protocol_error","message":"generic"}}`, `{"status":"protocol_error","error":{"code":"protocol_error","message":"The adapter requires a valid Set-Cookie renewal response."}}`, "protocol_error", "unknown", "POST,GET", false},
		{"inconsistent status", `{"error":{"code":"protocol_error","message":"generic"}}`, `{"id":"test","status":"ready","error":{"code":"protocol_error","message":"The adapter requires a valid Set-Cookie renewal response."}}`, "protocol_error", "unknown", "POST,GET", false},
		{"status unavailable", `{"error":{"code":"protocol_error","message":"generic"}}`, `{}`, "protocol_error", "unknown", "POST,GET", true},
		{"other error", `{"error":{"code":"provider_paused","message":"generic"}}`, `{}`, "provider_paused", "", "POST", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls = append(calls, r.Method)
				if r.Method == http.MethodPost {
					if r.URL.Path != "/v1/sessions/test/refresh" {
						t.Errorf("unexpected refresh path: %s", r.URL.Path)
					}
					w.WriteHeader(http.StatusBadGateway)
					fmt.Fprint(w, tc.response)
					return
				}
				if r.URL.Path != "/v1/sessions/test" {
					t.Errorf("unexpected status path: %s", r.URL.Path)
				}
				if tc.statusFailure {
					w.WriteHeader(http.StatusInternalServerError)
				}
				fmt.Fprint(w, tc.stored)
			}))
			defer s.Close()
			c, err := New(s.URL, "local-token")
			if err != nil {
				t.Fatal(err)
			}
			_, err = c.Refresh(context.Background(), "test")
			got, ok := err.(*Error)
			if !ok || got.Status != http.StatusBadGateway || got.Code != tc.wantCode || got.Diagnostic != tc.wantDiagnostic || strings.Contains(err.Error(), "SECRET-UNTRUSTED") {
				t.Fatalf("unexpected result: %#v", err)
			}
			if strings.Join(calls, ",") != tc.wantCalls {
				t.Fatalf("unexpected requests: %v", calls)
			}
		})
	}
}
