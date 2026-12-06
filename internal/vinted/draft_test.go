package vinted

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestDraftRedactsPrivateFields(t *testing.T) {
	f, c := newFake(t)
	loggedIn(c)
	f.override["GET /items/123/edit"] = func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(rscPageOf(t, `{"initialItemUploadData":{"itemEditModel":{"id":123,"isDraft":true,"title":"Nokia","price":"12.50","catalogId":"7","imei":"SECRET","model":{"name":"Nokia 9300"}}}}`))
	}
	d, err := c.Draft(context.Background(), 123)
	if err != nil || d.Title != "Nokia" || d.ModelName != "Nokia 9300" || d.Price != 12.50 || d.CatalogID != 7 {
		t.Fatalf("draft=%+v err=%v", d, err)
	}
	b, _ := json.Marshal(d)
	if strings.Contains(string(b), "SECRET") || strings.Contains(string(b), "imei") {
		t.Fatal("private field exposed")
	}
}

func TestDraftRejectsNonDraft(t *testing.T) {
	f, c := newFake(t)
	loggedIn(c)
	f.override["GET /items/123/edit"] = func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(rscPageOf(t, `{"initialItemUploadData":{"itemEditModel":{"id":123,"isDraft":false,"model":"legacy"}}}`))
	}
	if _, err := c.Draft(context.Background(), 123); kindOf(err) != KindNotFound {
		t.Fatalf("err=%v", err)
	}
}

func TestDraftResolvesFlightReferences(t *testing.T) {
	f, c := newFake(t)
	loggedIn(c)
	description := "$f " + strings.Repeat("État neuf\n", 120)
	f.override["GET /items/123/edit"] = func(w http.ResponseWriter, r *http.Request) {
		stream := "0:{\"initialItemUploadData\":\"$1\"}\n1:{\"itemEditModel\":{\"id\":123,\"isDraft\":true,\"price\":\"\",\"title\":\"Referenced\",\"description\":\"$2\"}}\n"
		stream += fmt.Sprintf("2:T%x,%s", len(description), description)
		encoded, _ := json.Marshal(stream)
		_, _ = w.Write([]byte(`<script>self.__next_f.push([1,` + string(encoded) + `])</script>`))
	}
	d, err := c.Draft(context.Background(), 123)
	if err != nil || d.Title != "Referenced" || d.Description != description {
		t.Fatalf("draft=%+v err=%v", d, err)
	}
}

func TestDraftRejectsMalformedNumbers(t *testing.T) {
	for _, tc := range []struct{ field, raw, message string }{
		{"price", `"PRIVATE"`, "draft price has an unexpected shape"},
		{"catalogId", `{"private":true}`, "draft catalog has an unexpected shape"},
	} {
		t.Run(tc.field, func(t *testing.T) {
			f, c := newFake(t)
			loggedIn(c)
			f.override["GET /items/123/edit"] = func(w http.ResponseWriter, r *http.Request) {
				item := fmt.Sprintf(`{"initialItemUploadData":{"itemEditModel":{"id":123,"isDraft":true,%q:%s}}}`, tc.field, tc.raw)
				_, _ = w.Write(rscPageOf(t, item))
			}
			_, err := c.Draft(context.Background(), 123)
			if kindOf(err) != KindAPIChanged || err.Error() != tc.message {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestDraftRedactsResponseErrors(t *testing.T) {
	for _, tc := range []struct {
		name, body, guidance string
		kind                 Kind
	}{
		{"generic", `{"message":"IMEI-SECRET"}`, "HTTP 400", KindGeneric},
		{"verification", `{"code":115,"message":"IMEI-SECRET"}`, "/users/verification", KindAuth},
		{"expired session", `{"message_code":"invalid_authentication_token","message":"IMEI-SECRET"}`, "vinted auth login", KindAuth},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, c := newFake(t)
			loggedIn(c)
			f.override["GET /items/123/edit"] = func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(tc.body))
			}
			_, err := c.Draft(context.Background(), 123)
			e, ok := err.(*Error)
			if !ok || e.Kind != tc.kind || e.Status != http.StatusBadRequest || !strings.Contains(e.Msg, tc.guidance) {
				t.Fatalf("unexpected error: %#v", err)
			}
			if e.Body != "" || strings.Contains(e.Msg, "SECRET") {
				t.Fatalf("private response retained: %#v", e)
			}
		})
	}
}
