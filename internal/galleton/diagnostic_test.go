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
		{"The provider rejected the renewal request.", "renewal_rejected"},
		{"The adapter requires a valid Set-Cookie renewal response.", "missing_set_cookie"},
		{"The renewal response did not replace every protected credential cookie.", "protected_cookie_not_replaced"},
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
