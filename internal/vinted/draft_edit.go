package vinted

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
)

// DraftEdit changes basic draft fields; nil values keep their existing value.
type DraftEdit struct {
	Title       *string
	Description *string
	Price       *float64
}

// EditDraft saves changes without changing the draft's visibility.
func (c *Client) EditDraft(ctx context.Context, id int64, edit DraftEdit) error {
	if edit.Title == nil && edit.Description == nil && edit.Price == nil {
		return Usage("nothing to change")
	}
	if edit.Price != nil && (*edit.Price <= 0 || math.IsNaN(*edit.Price) || math.IsInf(*edit.Price, 0)) {
		return Usage("price must be positive")
	}
	form, parcel, err := c.draftForm(ctx, id)
	if err != nil {
		return err
	}
	if edit.Title != nil {
		form["title"] = *edit.Title
	}
	if edit.Description != nil {
		form["description"] = *edit.Description
	}
	if edit.Price != nil {
		form["price"] = strconv.FormatFloat(*edit.Price, 'f', -1, 64)
	}
	return c.writeDraft(ctx, id, form, parcel, false)
}

// PublishDraft completes an existing draft using its current upload state.
func (c *Client) PublishDraft(ctx context.Context, id int64) error {
	form, parcel, err := c.draftForm(ctx, id)
	if err != nil {
		return err
	}
	return c.writeDraft(ctx, id, form, parcel, true)
}

func (c *Client) draftForm(ctx context.Context, id int64) (map[string]any, any, error) {
	page, value, err := c.draftPage(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	root, ok := page.writeHead(value, 0)
	if !ok {
		return nil, nil, &Error{Kind: KindAPIChanged, Msg: "draft upload state has an unexpected shape"}
	}
	fields, ok := root.(map[string]any)
	if !ok {
		return nil, nil, &Error{Kind: KindAPIChanged, Msg: "draft upload state has an unexpected shape"}
	}
	resolved := make(map[string]any, 4)
	for _, key := range []string{"itemEditModel", "photos", "photoOrientations", "parcelModel"} {
		field, exists := fields[key]
		if !exists {
			return nil, nil, &Error{Kind: KindAPIChanged, Msg: "draft upload state has an unexpected shape"}
		}
		// The web form represents an absent parcel as undefined; the upload
		// endpoint accepts it as null. Other unresolved values remain errors.
		if key == "parcelModel" && field == "$undefined" {
			resolved[key] = nil
			continue
		}
		var value any
		var complete bool
		if key == "photos" || key == "photoOrientations" {
			value, complete = page.writePhotos(field, key == "photoOrientations")
		} else {
			value, complete = page.writeValue(field, 0)
		}
		if !complete {
			return nil, nil, &Error{Kind: KindAPIChanged, Msg: "draft upload state contains unresolved " + key}
		}
		resolved[key] = value
	}
	encoded, err := json.Marshal(resolved)
	if err != nil {
		return nil, nil, &Error{Kind: KindAPIChanged, Msg: "draft upload state has an unexpected shape"}
	}
	var data map[string]any
	if err := json.Unmarshal(encoded, &data); err != nil {
		return nil, nil, &Error{Kind: KindAPIChanged, Msg: "draft upload state has an unexpected shape"}
	}
	return draftUploadForm(data, id)
}

func (c *Client) writeDraft(ctx context.Context, id int64, form map[string]any, parcel any, publish bool) error {
	form["temp_uuid"] = newUUID()
	path := "/api/v2/item_upload/drafts/" + strconv.FormatInt(id, 10)
	body := map[string]any{"draft": form, "parcel": parcel, "upload_session_id": newUUID()}
	method := http.MethodPut
	if publish {
		path += "/completion"
		method = http.MethodPost
		body["push_up"] = false
	}
	raw, err := c.do(ctx, request{method: method, path: path, body: body, auth: true, csrf: true}, nil)
	if err != nil {
		var ve *Error
		if errors.As(err, &ve) {
			if ve.Kind != KindAuth && ve.Kind != KindBlocked && (ve.Status >= 500 || ve.Status == 0) {
				return &Error{Kind: KindGeneric, Status: ve.Status, Endpoint: method + " " + path,
					Msg: "the draft request may have taken effect, but its result could not be verified; inspect the draft or item before trying again"}
			}
			if raw == nil {
				return err
			}
			if ve.Kind == KindAuth || ve.Kind == KindBlocked {
				clean := *ve
				clean.Body = ""
				return &clean
			}
			return c.statusError(ve.Endpoint, ve.Status, nil)
		}
		return &Error{Kind: KindGeneric, Endpoint: method + " " + path,
			Msg: "the draft request may have taken effect, but its result could not be verified; inspect the draft or item before trying again"}
	}
	var response struct {
		Item struct {
			ID flexInt `json:"id"`
		} `json:"item"`
		Draft struct {
			ID flexInt `json:"id"`
		} `json:"draft"`
	}
	if json.Unmarshal(raw, &response) != nil || (publish && response.Item.ID <= 0) || (!publish && int64(response.Draft.ID) != id) {
		return &Error{Kind: KindGeneric, Endpoint: method + " " + path, Msg: "vinted accepted the request but its result could not be verified; inspect the draft or item before trying again"}
	}
	return nil
}

// draftUploadForm reconstructs the fields the web upload form sends when it
// saves a draft. It rejects missing and unknown fields rather than risk erasing
// information when Vinted changes the edit page.
func draftUploadForm(data map[string]any, id int64) (map[string]any, any, error) {
	invalid := func() (map[string]any, any, error) {
		return nil, nil, &Error{Kind: KindAPIChanged, Msg: "draft upload state has an unexpected shape"}
	}
	item, ok := data["itemEditModel"].(map[string]any)
	if !ok {
		return invalid()
	}
	known := map[string]bool{}
	fields := map[string]string{
		"id": "id", "currency": "currency", "title": "title", "description": "description",
		"brandId": "brand_id", "catalogId": "catalog_id", "isbn": "isbn", "imei": "imei",
		"price": "price", "packageSizeId": "package_size_id", "colorIds": "color_ids",
		"measurementLength": "measurement_length", "measurementWidth": "measurement_width",
		"itemAttributes": "item_attributes", "manufacturer": "manufacturer",
		"manufacturerLabel": "manufacturer_labelling",
	}
	form := make(map[string]any, len(fields)+6)
	for source, target := range fields {
		v, exists := item[source]
		if !exists {
			return invalid()
		}
		known[source] = true
		form[target] = v
	}
	for _, key := range []string{"isDraft", "brand", "model", "domesticShipmentPrice", "author", "bookTitle", "canPushUp", "isPromoted", "itemAlert", "measurementUnit", "modelHasChildren"} {
		if _, exists := item[key]; !exists {
			return invalid()
		}
		known[key] = true
	}
	for key := range item {
		if !known[key] {
			return invalid()
		}
	}
	itemID, isNumber := item["id"].(float64)
	isDraft, isBool := item["isDraft"].(bool)
	if !isNumber || id > 1<<53 || itemID != float64(id) || !isBool || !isDraft {
		return invalid()
	}
	for _, key := range []string{"title", "description", "currency"} {
		if _, ok := item[key].(string); !ok {
			return invalid()
		}
	}
	for _, key := range []string{"author", "bookTitle", "measurementUnit"} {
		if item[key] != nil && item[key] != "" {
			return invalid()
		}
	}
	colors, ok := item["colorIds"].([]any)
	if !ok {
		return invalid()
	}
	for _, color := range colors {
		if !positiveID(color) {
			return invalid()
		}
	}
	attributes, ok := item["itemAttributes"].([]any)
	if !ok {
		return invalid()
	}
	for _, raw := range attributes {
		attr, ok := raw.(map[string]any)
		if !ok || len(attr) != 2 {
			return invalid()
		}
		code, ok := attr["code"].(string)
		ids, idsOK := attr["ids"].([]any)
		if !ok || code == "" || !idsOK {
			return invalid()
		}
		for _, value := range ids {
			if !positiveID(value) {
				return invalid()
			}
		}
	}
	brand := ""
	if item["brand"] != nil {
		b, valid := item["brand"].(map[string]any)
		if !valid {
			return invalid()
		}
		brand, valid = b["title"].(string)
		if !valid {
			return invalid()
		}
	}
	form["brand"] = brand
	form["shipment_prices"] = map[string]any{"domestic": item["domesticShipmentPrice"]}
	if item["model"] != nil {
		model, ok := item["model"].(map[string]any)
		if !ok || len(model) != 4 || model["type"] != "known" || model["has_children"] != false {
			return invalid()
		}
		if name, ok := model["name"].(string); !ok || name == "" {
			return invalid()
		}
		metadata, ok := model["metadata"].(map[string]any)
		if !ok || len(metadata) != 1 {
			return invalid()
		}
		collection, ok := metadata["collection_id"].(float64)
		if !ok || collection <= 0 || collection != float64(int64(collection)) {
			return invalid()
		}
		form["model"] = model
	}
	// The upload form converts a numeric price to a decimal string.
	if price, ok := form["price"].(float64); ok {
		form["price"] = strconv.FormatFloat(price, 'f', -1, 64)
	} else if form["price"] != nil {
		if _, ok := form["price"].(string); !ok {
			return invalid()
		}
	}
	photos, ok := data["photos"].([]any)
	if !ok {
		return invalid()
	}
	orientations, ok := data["photoOrientations"].([]any)
	if !ok || len(photos) != len(orientations) {
		return invalid()
	}
	assigned := make([]map[string]any, 0, len(photos))
	for i, raw := range photos {
		photo, ok := raw.(map[string]any)
		if !ok {
			return invalid()
		}
		orientation, ok := orientations[i].(map[string]any)
		angle, angleOK := orientation["orientation"].(float64)
		if !ok || !positiveID(photo["id"]) || fmt.Sprint(photo["id"]) != fmt.Sprint(orientation["id"]) || !angleOK || math.IsNaN(angle) || math.IsInf(angle, 0) {
			return invalid()
		}
		assigned = append(assigned, map[string]any{"id": photo["id"], "orientation": orientation["orientation"]})
	}
	form["assigned_photos"] = assigned
	parcel, exists := data["parcelModel"]
	if !exists || parcel != nil {
		return invalid()
	}
	return form, parcel, nil
}

func positiveID(value any) bool {
	n, ok := value.(float64)
	return ok && n > 0 && n <= 1<<53 && math.Trunc(n) == n
}
