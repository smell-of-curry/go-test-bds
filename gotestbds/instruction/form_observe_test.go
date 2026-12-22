package instruction

import (
	"encoding/json"
	"testing"

	"github.com/smell-of-curry/go-test-bds/gotestbds/actor"
)

func TestFormObservationIncludesMenuAndModalBody(t *testing.T) {
	for _, tc := range []struct {
		name, payload, wantBody string
	}{
		{"menu literal", `{"type":"form","title":"Inventory","content":"Coins: 20","buttons":[{"text":"Close"}]}`, "Coins: 20"},
		{"current menu elements", `{"content":"Page 2 of 3","elements":[{"type":"button","text":"Next","image":null}],"title":"Inventory","type":"form"}`, "Page 2 of 3"},
		{"menu empty", `{"type":"form","title":"Inventory","content":"","buttons":[]}`, ""},
		{"menu translated", `{"type":"form","title":"Inventory","content":{"rawtext":[{"text":"prefix "},{"translate":"test.count","with":["20"]}]},"buttons":[]}`, `{"rawtext":[{"text":"prefix "},{"translate":"test.count","with":["20"]}]}`},
		{"modal literal", `{"type":"modal","title":"Confirm","content":"Spend 20 coins?","button1":"Yes","button2":"No"}`, "Spend 20 coins?"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, err := actor.NewForm([]byte(tc.payload), 1, nil)
			if err != nil {
				t.Fatal(err)
			}
			// Both getForm and waitForForm serialize through this function.
			encoded, err := json.Marshal(formToData(f))
			if err != nil {
				t.Fatal(err)
			}
			var wire map[string]json.RawMessage
			if err := json.Unmarshal(encoded, &wire); err != nil {
				t.Fatal(err)
			}
			var body string
			if err := json.Unmarshal(wire["body"], &body); err != nil || body != tc.wantBody {
				t.Fatalf("body=%q want=%q err=%v", body, tc.wantBody, err)
			}
			if _, ok := wire["content"]; ok {
				t.Fatal("menu/modal body must not replace the custom form content field")
			}
		})
	}
}

func TestFormObservationPreservesCustomContent(t *testing.T) {
	f, err := actor.NewForm([]byte(`{"type":"custom_form","title":"Settings","content":[{"type":"label","text":"Display"}]}`), 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := formToData(f)
	if got.Body != nil || len(got.Content) != 1 || got.Content[0].Text != "Display" {
		t.Fatalf("custom observation=%+v", got)
	}
}
