package vinted

import (
	"context"
	"net/http"
	"testing"
)

func TestUploadModelsSearchAndList(t *testing.T) {
	f, c := newFake(t)
	loggedIn(c)
	for _, path := range []string{"/api/v2/item_upload/models", "/api/v2/item_upload/models_search"} {
		f.override["GET "+path] = func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			if q.Get("catalog_id") != "3661" || q.Get("brand_id") != "175494" {
				t.Errorf("unexpected query: %s", r.URL.RawQuery)
			}
			if r.URL.Path == "/api/v2/item_upload/models_search" {
				if q.Get("search_text") != "Nokia 9300" || q.Has("page") || q.Has("per_page") {
					t.Errorf("unexpected search query: %s", r.URL.RawQuery)
				}
			} else if q.Get("page") != "2" || q.Get("per_page") != "30" || q.Has("search_text") {
				t.Errorf("unexpected list query: %s", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"models":[{"id":5384,"name":"Nokia 9300","has_children":false,"metadata":{"collection_id":5384}}]}`))
		}
	}
	for _, search := range []string{"", "Nokia 9300"} {
		page, err := c.UploadModels(context.Background(), 3661, 175494, 2, 30, search)
		if err != nil || len(page.Models) != 1 || page.Models[0].Metadata.CollectionID != 5384 {
			t.Fatalf("models = %+v, %v", page, err)
		}
	}
}

func TestUploadModelsRejectsMissingList(t *testing.T) {
	f, c := newFake(t)
	loggedIn(c)
	f.override["GET /api/v2/item_upload/models_search"] = func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"code":0}`))
	}
	if _, err := c.UploadModels(context.Background(), 1, 2, 1, 20, "example"); err == nil {
		t.Fatal("missing models must fail")
	}
}

func TestUploadModelsValidatesOptions(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		valid      bool
	}{
		{"empty", `{"models":[]}`, true},
		{"parent without loaded children", `{"models":[{"id":1,"name":"Example","has_children":true}]}`, true},
		{"unsupported option without metadata", `{"models":[{"id":1,"name":"Other","has_children":false}]}`, true},
		{"null", `{"models":[null]}`, false},
		{"missing id", `{"models":[{"name":"Example","has_children":false}]}`, false},
		{"missing name", `{"models":[{"id":1,"has_children":false}]}`, false},
		{"missing children flag", `{"models":[{"id":1,"name":"Example"}]}`, false},
		{"invalid child", `{"models":[{"id":1,"name":"Example","has_children":true,"children":[null]}]}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, c := newFake(t)
			loggedIn(c)
			f.override["GET /api/v2/item_upload/models"] = func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(tc.body))
			}
			_, err := c.UploadModels(context.Background(), 1, 2, 1, 20, "")
			if (err == nil) != tc.valid {
				t.Fatalf("error = %v", err)
			}
			if !tc.valid && kindOf(err) != KindAPIChanged {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestUploadModelsRequiresSession(t *testing.T) {
	f, c := newFake(t)
	if _, err := c.UploadModels(context.Background(), 1, 2, 1, 20, "example"); err == nil {
		t.Fatal("model search must require a Session")
	}
	if f.count("GET /api/v2/item_upload/models_search") != 0 {
		t.Fatal("request was sent without a Session")
	}
}
