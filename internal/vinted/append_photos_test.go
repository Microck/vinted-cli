package vinted

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

type appendNetworkFailure struct {
	Account
	writes int
}

func (a *appendNetworkFailure) Send(ctx context.Context, method, url string, header http.Header, body []byte) (int, http.Header, []byte, error) {
	if method == http.MethodPut {
		a.writes++
		return 0, nil, nil, &Error{Kind: KindNetwork, Retryable: true, Msg: "timeout: try again"}
	}
	return a.Account.Send(ctx, method, url, header, body)
}

func TestAppendLostEditResponseDoesNotSuggestRetry(t *testing.T) {
	f, c := newFake(t)
	a := &appendNetworkFailure{Account: loggedIn(c)}
	c.Account = a
	f.override["GET /api/v2/item_upload/items/5"] = func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"item":{"id":5,"photos":[{"id":42,"orientation":0}]}}`))
	}
	f.override["POST /api/v2/photos"] = func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":99}`))
	}
	_, err := c.EditItem(context.Background(), 5, ItemEdit{AppendPhotos: []UploadImage{{Name: "new.jpg", Data: []byte("image")}}})
	var ve *Error
	if !errors.As(err, &ve) || ve.Kind != KindGeneric || ve.Retryable || !strings.Contains(ve.Msg, "inspect the item gallery before trying again") || a.writes != 1 {
		t.Fatalf("unsafe lost-response handling: %#v; writes=%d", err, a.writes)
	}
}

func TestAppendUncertainEditDoesNotSuggestRetry(t *testing.T) {
	for _, tc := range []struct {
		name, response string
		status         int
	}{
		{"server failure", `{"message":"PRIVATE-DETAIL"}`, http.StatusInternalServerError},
		{"malformed success", `{"item":{"id":`, http.StatusOK},
		{"missing item", `{"item":null}`, http.StatusOK},
		{"different item", `{"item":{"id":6}}`, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, c := newFake(t)
			loggedIn(c)
			f.override["GET /api/v2/item_upload/items/5"] = func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"item":{"id":5,"photos":[{"id":42,"orientation":0}]}}`))
			}
			f.override["POST /api/v2/photos"] = func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"id":99}`))
			}
			f.override["PUT /api/v2/item_upload/items/5"] = func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.response))
			}
			_, err := c.EditItem(context.Background(), 5, ItemEdit{AppendPhotos: []UploadImage{{Name: "new.jpg", Data: []byte("image")}}})
			var ve *Error
			if !errors.As(err, &ve) || ve.Retryable || ve.Kind != KindGeneric || !strings.Contains(ve.Msg, "inspect the item gallery before trying again") || strings.Contains(ve.Msg, "PRIVATE-DETAIL") || ve.Body != "" {
				t.Fatalf("unsafe uncertain error: %#v", err)
			}
			if f.count("POST /api/v2/photos") != 1 || f.count("PUT /api/v2/item_upload/items/5") != 1 {
				t.Fatal("unexpected write count")
			}
			if body := f.bodies["PUT /api/v2/item_upload/items/5"]; !strings.Contains(body, `{"id":42,"orientation":0}`) || !strings.Contains(body, `{"id":99,"orientation":0}`) {
				t.Fatal("the uncertain request did not contain the expected gallery")
			}
		})
	}
}

func TestAppendKeepsValidationErrors(t *testing.T) {
	f, c := newFake(t)
	loggedIn(c)
	f.override["GET /api/v2/item_upload/items/5"] = func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"item":{"id":5,"photos":[{"id":42,"orientation":0}]}}`))
	}
	f.override["POST /api/v2/photos"] = func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":99}`))
	}
	f.override["PUT /api/v2/item_upload/items/5"] = func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write([]byte(`{"code":99,"message_code":"validation_error","errors":[{"field":"assigned_photos","value":"too many photos"}]}`))
	}
	_, err := c.EditItem(context.Background(), 5, ItemEdit{AppendPhotos: []UploadImage{{Name: "new.jpg", Data: []byte("image")}}})
	var ve *Error
	if !errors.As(err, &ve) || ve.Kind != KindUsage || ve.APICode != 99 || !strings.Contains(ve.Msg, "assigned_photos: too many photos") || ve.Body != "" {
		t.Fatalf("validation error lost: %#v", err)
	}
}

func TestExistingGallery(t *testing.T) {
	for _, tc := range []struct {
		name   string
		item   map[string]any
		ok     bool
		length int
	}{
		{"assigned", map[string]any{"assigned_photos": []any{map[string]any{"id": float64(42), "orientation": float64(90)}}}, true, 1},
		{"photos", map[string]any{"photos": []any{map[string]any{"id": "42", "orientation": float64(0)}}}, true, 1},
		{"missing orientation", map[string]any{"photos": []any{map[string]any{"id": "42"}}}, false, 0},
		{"large ID", map[string]any{"assigned_photos": []any{map[string]any{"id": float64(12345678901), "orientation": float64(0)}}, "photos": []any{map[string]any{"id": "12345678901"}}}, true, 1},
		{"fractional ID", map[string]any{"photos": []any{map[string]any{"id": 42.5}}}, false, 0},
		{"empty", map[string]any{"photos": []any{}}, true, 0},
		{"missing", map[string]any{}, false, 0},
		{"null", map[string]any{"assigned_photos": nil}, false, 0},
		{"invalid item", map[string]any{"photos": []any{map[string]any{"id": nil}}}, false, 0},
		{"invalid list", map[string]any{"photos": "unknown"}, false, 0},
		{"inconsistent representations", map[string]any{"assigned_photos": []any{}, "photos": []any{map[string]any{"id": 42}}}, false, 0},
		{"inconsistent orientation", map[string]any{"assigned_photos": []any{map[string]any{"id": float64(42), "orientation": float64(90)}}, "photos": []any{map[string]any{"id": float64(42), "orientation": float64(0)}}}, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			photos, ok := existingGallery(tc.item)
			if ok != tc.ok || len(photos) != tc.length {
				t.Fatalf("gallery = %#v, %v", photos, ok)
			}
		})
	}
}

func TestGalleryFromEditPage(t *testing.T) {
	for _, tc := range []struct {
		name, state string
		ok          bool
	}{
		{"matching", `{"itemEditModel":{"id":5,"isDraft":false},"photos":[{"id":42}],"photoOrientations":[{"id":42,"orientation":90}]}`, true},
		{"wrong item", `{"itemEditModel":{"id":6,"isDraft":false},"photos":[{"id":42}],"photoOrientations":[{"id":42,"orientation":90}]}`, false},
		{"draft", `{"itemEditModel":{"id":5,"isDraft":true},"photos":[{"id":42}],"photoOrientations":[{"id":42,"orientation":90}]}`, false},
		{"different gallery", `{"itemEditModel":{"id":5,"isDraft":false},"photos":[{"id":43}],"photoOrientations":[{"id":42,"orientation":90}]}`, false},
		{"missing orientation", `{"itemEditModel":{"id":5,"isDraft":false},"photos":[{"id":42}],"photoOrientations":[{"id":42}]}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, c := newFake(t)
			loggedIn(c)
			f.override["GET /items/5/edit"] = func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write(rscPageOf(t, `{"initialItemUploadData":`+tc.state+`}`))
			}
			gallery, err := c.galleryFromEditPage(context.Background(), 5, map[string]any{"photos": []any{map[string]any{"id": float64(42)}}})
			if (err == nil) != tc.ok {
				t.Fatalf("gallery error = %v", err)
			}
			if err == nil && gallery[0].(map[string]any)["orientation"] != float64(90) {
				t.Fatalf("orientation was not preserved: %v", gallery)
			}
		})
	}
}

func TestGalleryFromEditPageRedactsError(t *testing.T) {
	f, c := newFake(t)
	loggedIn(c)
	f.override["GET /items/5/edit"] = func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"message":"PRIVATE-DETAIL"}`))
	}
	_, err := c.galleryFromEditPage(context.Background(), 5, map[string]any{"photos": []any{}})
	if err == nil || strings.Contains(err.Error(), "PRIVATE-DETAIL") {
		t.Fatalf("unsafe error: %v", err)
	}
	if ve, ok := err.(*Error); ok && ve.Body != "" {
		t.Fatal("private response body retained")
	}
}

func TestAppendReadsPageOrientations(t *testing.T) {
	f, c := newFake(t)
	loggedIn(c)
	f.override["GET /api/v2/item_upload/items/5"] = func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"item":{"id":5,"photos":[{"id":42}]}}`))
	}
	f.override["GET /items/5/edit"] = func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(rscPageOf(t, `{"initialItemUploadData":{"itemEditModel":{"id":5,"isDraft":false},"photos":[{"id":42}],"photoOrientations":[{"id":42,"orientation":90}]}}`))
	}
	f.override["POST /api/v2/photos"] = func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":99}`))
	}
	f.override["PUT /api/v2/item_upload/items/5"] = func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"item":{"id":5}}`))
	}
	_, err := c.EditItem(context.Background(), 5, ItemEdit{AppendPhotos: []UploadImage{{Name: "new.jpg", Data: []byte("image")}}})
	if err != nil {
		t.Fatal(err)
	}
	body := f.bodies["PUT /api/v2/item_upload/items/5"]
	if !strings.Contains(body, `{"id":42,"orientation":90}`) || !strings.Contains(body, `{"id":99,"orientation":0}`) {
		t.Fatalf("photos not preserved: %s", body)
	}
}

func TestExistingGalleryPreservesOrientation(t *testing.T) {
	photos, ok := existingGallery(map[string]any{"photos": []any{map[string]any{"id": float64(42), "orientation": float64(90)}}})
	if !ok || photos[0].(map[string]any)["orientation"] != float64(90) {
		t.Fatalf("orientation lost: %#v", photos)
	}
}

func TestAppendRejectsUnreadableGalleryBeforeUpload(t *testing.T) {
	f, c := newFake(t)
	loggedIn(c)
	f.override["GET /api/v2/item_upload/items/5"] = func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"item":{"id":5,"photos":[{"url":"image"}]}}`))
	}
	_, err := c.EditItem(context.Background(), 5, ItemEdit{AppendPhotos: []UploadImage{{Name: "new.jpg", Data: []byte("image")}}})
	if err == nil {
		t.Fatal("expected an error for an unreadable gallery")
	}
	if f.count("POST /api/v2/photos") != 0 || f.count("PUT /api/v2/item_upload/items/5") != 0 {
		t.Fatal("append wrote to Vinted before the existing gallery was verified")
	}
}

func TestAppendUploadFailureDoesNotEditItem(t *testing.T) {
	f, c := newFake(t)
	loggedIn(c)
	f.override["GET /api/v2/item_upload/items/5"] = func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"item":{"id":5,"photos":[{"id":42,"orientation":0}]}}`))
	}
	f.override["POST /api/v2/photos"] = func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"code":99,"message":"upload failed"}`))
	}
	_, err := c.EditItem(context.Background(), 5, ItemEdit{AppendPhotos: []UploadImage{{Name: "new.jpg", Data: []byte("image")}}})
	if err == nil {
		t.Fatal("expected photo upload to fail")
	}
	if f.count("POST /api/v2/photos") != 1 || f.count("PUT /api/v2/item_upload/items/5") != 0 {
		t.Fatal("failed photo upload must not submit an Item edit")
	}
}
