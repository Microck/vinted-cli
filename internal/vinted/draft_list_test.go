package vinted

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestDraftsUsesAuthenticatedDraftFilter(t *testing.T) {
	f, c := newFake(t)
	loggedIn(c)
	f.override["GET /api/v2/wardrobe/3000000001/items"] = func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("cond") != "draft" || r.URL.Query().Get("page") != "2" || r.URL.Query().Get("per_page") != "10" {
			t.Errorf("unexpected query: %s", r.URL.RawQuery)
		}
		if r.Header.Get("Cookie") == "" {
			t.Error("drafts request was not authenticated")
		}
		_, _ = w.Write([]byte(`{"items":[{"id":123,"title":"Draft"}],"pagination":{"current_page":2,"total_pages":3,"total_entries":21}}`))
	}
	page, err := c.Drafts(context.Background(), 2, 10)
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != 123 || page.Page != 2 || page.TotalPages != 3 {
		t.Fatalf("drafts = %+v, %v", page, err)
	}
}

func TestDraftsRejectsMissingItems(t *testing.T) {
	f, c := newFake(t)
	loggedIn(c)
	f.override["GET /api/v2/wardrobe/3000000001/items"] = func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"code":0}`))
	}
	if _, err := c.Drafts(context.Background(), 1, 10); err == nil {
		t.Fatal("missing items must not look like an empty draft list")
	}
}

func TestDraftsPaginationCompleteness(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		page       int
		valid      bool
	}{
		{"empty", `{"items":[],"pagination":{"current_page":1,"total_pages":0,"total_entries":0}}`, 1, true},
		{"missing totals", `{"items":[],"pagination":{"current_page":1}}`, 1, false},
		{"wrong in-range page", `{"items":[],"pagination":{"current_page":1,"total_pages":3,"total_entries":21}}`, 2, false},
		{"out-of-range clamp", `{"items":[],"pagination":{"current_page":1,"total_pages":1,"total_entries":0}}`, 2, true},
		{"negative total", `{"items":[],"pagination":{"current_page":1,"total_pages":1,"total_entries":-1}}`, 1, false},
		{"more items than total", `{"items":[{"id":1}],"pagination":{"current_page":1,"total_pages":1,"total_entries":0}}`, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, c := newFake(t)
			loggedIn(c)
			f.override["GET /api/v2/wardrobe/3000000001/items"] = func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(tc.body))
			}
			_, err := c.Drafts(context.Background(), tc.page, 10)
			if (err == nil) != tc.valid {
				t.Fatalf("error = %v", err)
			}
		})
	}
}

func TestDraftsRejectsMalformedEntriesWithoutEchoingThem(t *testing.T) {
	f, c := newFake(t)
	loggedIn(c)
	f.override["GET /api/v2/wardrobe/3000000001/items"] = func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"items":[{"id":{"secret":"PRIVATE"}}],"pagination":{"current_page":1,"total_pages":1,"total_entries":1}}`))
	}
	if _, err := c.Drafts(context.Background(), 1, 10); kindOf(err) != KindAPIChanged || strings.Contains(err.Error(), "PRIVATE") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestDraftsRejectsInexactIDsAndUnreadableUsers(t *testing.T) {
	for _, entry := range []string{
		`{"id":123.9}`,
		`{"id":2,"user":{"id":3000000002,"login":{}}}`,
	} {
		f, c := newFake(t)
		loggedIn(c)
		f.override["GET /api/v2/wardrobe/3000000001/items"] = func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"items":[` + entry + `],"pagination":{"current_page":1,"total_pages":1,"total_entries":1}}`))
		}
		if _, err := c.Drafts(context.Background(), 1, 10); kindOf(err) != KindAPIChanged {
			t.Fatalf("%s: expected invalid entry error, got %v", entry, err)
		}
	}
}

func TestDraftsRejectsAnotherAccountsEntries(t *testing.T) {
	for _, entry := range []string{
		`{"id":2,"user_id":3000000002}`,
		`{"id":2,"user":{"id":3000000002}}`,
	} {
		f, c := newFake(t)
		loggedIn(c)
		f.override["GET /api/v2/wardrobe/3000000001/items"] = func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"items":[{"id":1,"user_id":3000000001},` + entry + `],"pagination":{"current_page":1,"total_pages":1,"total_entries":2}}`))
		}
		if _, err := c.Drafts(context.Background(), 1, 10); kindOf(err) != KindAPIChanged {
			t.Fatalf("expected mismatched account error, got %v", err)
		}
	}
}

func TestDraftsRedactsResponseErrors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		kind   Kind
	}{
		{"http error", http.StatusBadRequest, `{"message":"PRIVATE-DRAFT"}`, KindGeneric},
		{"invalid json", http.StatusOK, `{"title":"PRIVATE-DRAFT"`, KindAPIChanged},
		{"rejected session", http.StatusUnauthorized, `{"message":"PRIVATE-DRAFT"}`, KindAuth},
		{"rate limited", http.StatusTooManyRequests, `{"message":"PRIVATE-DRAFT"}`, KindBlocked},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, c := newFake(t)
			loggedIn(c)
			f.override["GET /api/v2/wardrobe/3000000001/items"] = func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}
			_, err := c.Drafts(context.Background(), 1, 10)
			var ve *Error
			if !errors.As(err, &ve) || ve.Kind != tc.kind || strings.Contains(ve.Msg, "PRIVATE-DRAFT") || strings.Contains(ve.Body, "PRIVATE-DRAFT") {
				t.Fatalf("unsafe error: %#v", err)
			}
		})
	}
}
