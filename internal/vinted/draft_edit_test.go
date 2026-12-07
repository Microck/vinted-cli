package vinted

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func draftUploadFixture(t *testing.T) map[string]any {
	t.Helper()
	var data map[string]any
	err := json.Unmarshal([]byte(`{
		"itemEditModel": {
			"id": 123, "isDraft": true, "currency": "EUR", "title": "Example",
			"description": "Description", "brandId": 10,
			"brand": {"id": 10, "title": "Example brand"}, "catalogId": 20,
			"isbn": null, "imei": "123456", "price": "12.50", "packageSizeId": 2,
			"colorIds": [1], "measurementLength": null, "measurementWidth": null,
			"itemAttributes": [{"code": "status", "ids": [3]}], "manufacturer": null,
			"manufacturerLabel": null, "model": null, "domesticShipmentPrice": null,
			"author": null, "bookTitle": null, "canPushUp": false, "isPromoted": false,
			"itemAlert": null, "measurementUnit": null, "modelHasChildren": false
		},
		"photos": [{"id": 42}], "photoOrientations": [{"id": 42, "orientation": 90}],
		"parcelModel": null
	}`), &data)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestDraftWrite(t *testing.T) {
	for _, publish := range []bool{false, true} {
		t.Run(map[bool]string{false: "edit", true: "publish"}[publish], func(t *testing.T) {
			f, c := newFake(t)
			loggedIn(c)
			state := draftUploadFixture(t)
			state["itemEditModel"].(map[string]any)["model"] = map[string]any{
				"name": "Example", "type": "known", "has_children": false, "metadata": map[string]any{"collection_id": 9},
			}
			page, _ := json.Marshal(map[string]any{"initialItemUploadData": state})
			f.override["GET /items/123/edit"] = func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write(rscPageOf(t, string(page)))
			}
			method, endpoint := "PUT", "/api/v2/item_upload/drafts/123"
			response := `{"draft":{"id":123}}`
			if publish {
				method, endpoint = "POST", endpoint+"/completion"
				response = `{"item":{"id":456}}`
			}
			f.override[method+" "+endpoint] = func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(response))
			}
			var err error
			if publish {
				err = c.PublishDraft(context.Background(), 123)
			} else {
				title := "Changed"
				err = c.EditDraft(context.Background(), 123, DraftEdit{Title: &title})
			}
			if err != nil {
				t.Fatal(err)
			}
			if f.count(method+" "+endpoint) != 1 {
				t.Fatal("expected exactly one write")
			}
			var body map[string]any
			if err := json.Unmarshal([]byte(f.bodies[method+" "+endpoint]), &body); err != nil {
				t.Fatal(err)
			}
			draft := body["draft"].(map[string]any)
			if draft["imei"] != "123456" || draft["brand"] != "Example brand" || len(draft["assigned_photos"].([]any)) != 1 || draft["model"].(map[string]any)["metadata"].(map[string]any)["collection_id"] != float64(9) {
				t.Fatal("draft fields were not preserved")
			}
			if publish && body["push_up"] != false {
				t.Fatal("publication did not disable push-up")
			}
		})
	}
}

func TestDraftWriteRejectsIncompleteResponse(t *testing.T) {
	f, c := newFake(t)
	loggedIn(c)
	f.override["POST /api/v2/item_upload/drafts/123/completion"] = func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"item":{"imei":"PRIVATE"}}`))
	}
	err := c.writeDraft(context.Background(), 123, map[string]any{}, nil, true)
	if kindOf(err) != KindAPIChanged || !strings.Contains(err.Error(), "before trying again") || strings.Contains(err.Error(), "PRIVATE") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestDraftWriteRejectsUnresolvedReferences(t *testing.T) {
	for _, value := range []any{"$f", "$undefined", map[string]any{"nested": "$f"}} {
		t.Run(fmt.Sprint(value), func(t *testing.T) {
			f, c := newFake(t)
			loggedIn(c)
			state := draftUploadFixture(t)
			state["itemEditModel"].(map[string]any)["imei"] = value
			page, _ := json.Marshal(map[string]any{"initialItemUploadData": state})
			f.override["GET /items/123/edit"] = func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write(rscPageOf(t, string(page)))
			}
			title := "Changed"
			if err := c.EditDraft(context.Background(), 123, DraftEdit{Title: &title}); kindOf(err) != KindAPIChanged {
				t.Fatalf("expected incomplete state error, got %v", err)
			}
			if f.count("PUT /api/v2/item_upload/drafts/123") != 0 {
				t.Fatal("incomplete state caused a write")
			}
		})
	}
}

func TestDraftWriteRejectsUnresolvedPhotoFields(t *testing.T) {
	for _, key := range []string{"photos", "photoOrientations"} {
		t.Run(key, func(t *testing.T) {
			f, c := newFake(t)
			loggedIn(c)
			state := draftUploadFixture(t)
			photo := state[key].([]any)[0].(map[string]any)
			field := "id"
			if key == "photoOrientations" {
				field = "orientation"
			}
			photo[field] = "$f"
			page, _ := json.Marshal(map[string]any{"initialItemUploadData": state})
			f.override["GET /items/123/edit"] = func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write(rscPageOf(t, string(page)))
			}
			title := "Changed"
			if err := c.EditDraft(context.Background(), 123, DraftEdit{Title: &title}); kindOf(err) != KindAPIChanged {
				t.Fatalf("expected incomplete state error, got %v", err)
			}
			if f.count("PUT /api/v2/item_upload/drafts/123") != 0 {
				t.Fatal("incomplete photo state caused a write")
			}
		})
	}
}

func TestDraftWriteRejectsUnresolvedParcel(t *testing.T) {
	f, c := newFake(t)
	loggedIn(c)
	state := draftUploadFixture(t)
	state["parcelModel"] = "$f"
	page, _ := json.Marshal(map[string]any{"initialItemUploadData": state})
	f.override["GET /items/123/edit"] = func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(rscPageOf(t, string(page)))
	}
	title := "Changed"
	if err := c.EditDraft(context.Background(), 123, DraftEdit{Title: &title}); kindOf(err) != KindAPIChanged {
		t.Fatalf("expected incomplete parcel error, got %v", err)
	}
	if f.count("PUT /api/v2/item_upload/drafts/123") != 0 {
		t.Fatal("incomplete parcel caused a write")
	}
}

func TestDraftWriteResolvesReferences(t *testing.T) {
	f, c := newFake(t)
	loggedIn(c)
	state := draftUploadFixture(t)
	state["itemEditModel"].(map[string]any)["imei"] = "$2"
	state["itemEditModel"].(map[string]any)["description"] = "$$10"
	state["photos"].([]any)[0].(map[string]any)["displayOnly"] = "$f"
	state["parcelModel"] = "$undefined"
	state["configuration"] = "$f" // Unused page configuration need not resolve for a write.
	page, _ := json.Marshal(map[string]any{"initialItemUploadData": state})
	stream := fmt.Sprintf("0:%s\n2:%s\n", page, `"synthetic-imei"`)
	encoded, _ := json.Marshal(stream)
	f.override["GET /items/123/edit"] = func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<script>self.__next_f.push([1,` + string(encoded) + `])</script>`))
	}
	f.override["PUT /api/v2/item_upload/drafts/123"] = func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"draft":{"id":123}}`))
	}
	title := "Changed"
	if err := c.EditDraft(context.Background(), 123, DraftEdit{Title: &title}); err != nil {
		t.Fatal(err)
	}
	body := f.bodies["PUT /api/v2/item_upload/drafts/123"]
	if !strings.Contains(body, `"imei":"synthetic-imei"`) || !strings.Contains(body, `"description":"$10"`) || !strings.Contains(body, `"parcel":null`) {
		t.Fatalf("resolved values not preserved: %s", body)
	}
}

func TestDraftUploadFormPreservesFields(t *testing.T) {
	form, parcel, err := draftUploadForm(draftUploadFixture(t), 123)
	if err != nil {
		t.Fatal(err)
	}
	if form["imei"] != "123456" || form["brand"] != "Example brand" || form["price"] != "12.50" || parcel != nil {
		t.Fatalf("draft form did not preserve fields: %#v", form)
	}
	photos, ok := form["assigned_photos"].([]map[string]any)
	if !ok || len(photos) != 1 || photos[0]["id"] != float64(42) || photos[0]["orientation"] != float64(90) {
		t.Fatalf("photos not preserved: %#v", form["assigned_photos"])
	}
}

func TestDraftUploadFormAcceptsLargeID(t *testing.T) {
	data := draftUploadFixture(t)
	const id int64 = 12345678901
	data["itemEditModel"].(map[string]any)["id"] = float64(id)
	if _, _, err := draftUploadForm(data, id); err != nil {
		t.Fatal(err)
	}
}

func TestDraftUploadFormRejectsUnknownState(t *testing.T) {
	for _, change := range []struct {
		name string
		edit func(map[string]any)
	}{
		{"missing field", func(d map[string]any) { delete(d["itemEditModel"].(map[string]any), "imei") }},
		{"unknown field", func(d map[string]any) { d["itemEditModel"].(map[string]any)["newField"] = true }},
		{"non-draft", func(d map[string]any) { d["itemEditModel"].(map[string]any)["isDraft"] = false }},
		{"model", func(d map[string]any) {
			d["itemEditModel"].(map[string]any)["model"] = map[string]any{"name": "Example"}
		}},
		{"orientation mismatch", func(d map[string]any) { d["photoOrientations"].([]any)[0].(map[string]any)["id"] = 43 }},
	} {
		t.Run(change.name, func(t *testing.T) {
			data := draftUploadFixture(t)
			change.edit(data)
			if _, _, err := draftUploadForm(data, 123); kindOf(err) != KindAPIChanged {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}
