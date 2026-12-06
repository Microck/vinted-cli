package diagnostic

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestClassifyUsesClosedVocabulary(t *testing.T) {
	for _, tc := range []struct {
		code                    int
		input, category, detail string
	}{
		{0, "SECRET", "success", ""},
		{7, "protocol_error [diagnostic: missing_set_cookie] SECRET", "api_changed", "missing_set_cookie"},
		{7, "protocol_error [diagnostic: SECRET]", "api_changed", "protocol_error_without_detail"},
		{7, "protocol_error [diagnostic: unknown]", "api_changed", "unknown"},
		{5, "captcha SECRET", "blocked", "not_available"},
		{99, "SECRET", "unknown", "not_available"},
	} {
		r := Classify(tc.code, tc.input)
		if r.Category != tc.category || r.Diagnostic != tc.detail {
			t.Fatalf("result=%+v", r)
		}
		b, _ := json.Marshal(r)
		if strings.Contains(string(b), "SECRET") {
			t.Fatalf("untrusted text leaked: %s", b)
		}
	}
}
