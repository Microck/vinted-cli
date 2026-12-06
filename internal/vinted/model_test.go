package vinted

import (
	"encoding/json"
	"testing"
)

func TestItemFormModelJSON(t *testing.T) {
	model := &ItemModel{Name: "Nokia 9300", Type: "known", Metadata: ItemModelMetadata{CollectionID: 5384}}
	for _, tc := range []struct {
		name  string
		model *ItemModel
		want  string
	}{
		{"present", model, `{"name":"Nokia 9300","type":"known","has_children":false,"metadata":{"collection_id":5384}}`},
		{"omitted", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, err := json.Marshal(itemForm(ItemInput{Model: tc.model}, "temp", nil))
			if err != nil {
				t.Fatal(err)
			}
			var form map[string]json.RawMessage
			if err := json.Unmarshal(data, &form); err != nil {
				t.Fatal(err)
			}
			got, present := form["model"]
			if tc.want == "" {
				if present {
					t.Fatalf("model must be omitted, got %s", got)
				}
				return
			}
			if !present || string(got) != tc.want {
				t.Fatalf("model = %s, want %s", got, tc.want)
			}
		})
	}
}
