package vinted

import (
	"context"
	"net/http"
	"testing"
)

func TestUploadCategoriesUsesAccount(t *testing.T) {
	f, c := newFake(t)
	loggedIn(c)
	f.override["GET /api/v2/item_upload/catalogs"] = func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") == "" {
			t.Error("missing account cookie")
		}
		_, _ = w.Write(fixture(t, "catalogs.json"))
	}
	if cats, err := c.UploadCategories(context.Background()); err != nil || len(cats) == 0 {
		t.Fatalf("categories=%v err=%v", cats, err)
	}
	if f.count("GET /") != 0 {
		t.Fatal("unexpected guest bootstrap")
	}
}

func TestUploadCategoriesRequiresSession(t *testing.T) {
	f, c := newFake(t)
	if _, err := c.UploadCategories(context.Background()); kindOf(err) != KindAuth {
		t.Fatalf("error=%v", err)
	}
	if f.count("GET /") != 0 || f.count("GET /api/v2/item_upload/catalogs") != 0 {
		t.Fatal("unexpected network request")
	}
}
