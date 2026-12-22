package actor

import "testing"

// TestMenuFormParsesButtons pins the shape a Bedrock ActionFormData arrives in.
func TestMenuFormParsesButtons(t *testing.T) {
	for name, data := range map[string]string{
		"plain": `{"type":"form","title":"GoTestBDS E2E","content":"body","buttons":[{"text":"Confirm"},{"text":"Cancel"}]}`,
		"rawtextTitle": `{"type":"form","title":{"rawtext":[{"text":"GoTestBDS E2E"}]},"content":"body",` +
			`"buttons":[{"text":"Confirm"},{"text":"Cancel"}]}`,
		"rawtextButtons": `{"type":"form","title":"GoTestBDS E2E","content":"body",` +
			`"buttons":[{"text":{"rawtext":[{"text":"Confirm"}]}},{"text":{"rawtext":[{"text":"Cancel"}]}}]}`,
		"buttonImage": `{"type":"form","title":"GoTestBDS E2E","content":"body",` +
			`"buttons":[{"text":"Confirm","image":{"type":"path","data":"textures/ui/confirm"}},{"text":"Cancel"}]}`,
		// What current Bedrock builds actually send, captured from a live BDS.
		"elements": `{"content":"body","elements":[{"image":null,"text":"Confirm","type":"button"},` +
			`{"image":null,"text":"Cancel","type":"button"}],"title":"GoTestBDS E2E","type":"form"}`,
		"elementsRawtext": `{"content":"body","elements":[` +
			`{"image":null,"text":{"rawtext":[{"text":"Confirm"}]},"type":"button"},` +
			`{"image":null,"text":"Cancel","type":"button"}],"title":"GoTestBDS E2E","type":"form"}`,
	} {
		t.Run(name, func(t *testing.T) {
			f, err := NewForm([]byte(data), 1, nil)
			if err != nil {
				t.Fatalf("NewForm: %v", err)
			}
			if f.Title() != "GoTestBDS E2E" {
				t.Fatalf("title = %q", f.Title())
			}
			buttons, ok := f.MenuFormButtons()
			if !ok {
				t.Fatalf("form type %q is not a menu", f.Type())
			}
			if len(buttons) != 2 {
				t.Fatalf("got %d buttons, want 2 (raw: %s)", len(buttons), f.Raw())
			}
			if buttons[0].Text() != "Confirm" {
				t.Fatalf("button 0 = %q", buttons[0].Text())
			}
			if name == "buttonImage" && buttons[0].Image().Data != "textures/ui/confirm" {
				t.Fatalf("button image was lost: %#v", buttons[0].Image())
			}
		})
	}
}

// TestModalFormParsesButtons pins MessageFormData / modal payload shapes.
func TestModalFormParsesButtons(t *testing.T) {
	for name, data := range map[string]string{
		// Script API MessageFormData: button1/button2 are plain strings.
		"stringButtons": `{"type":"modal","title":"GoTestBDS Modal","content":"body","button1":"Yes","button2":"No"}`,
		"objectButtons": `{"type":"modal","title":"GoTestBDS Modal","content":"body",` +
			`"button1":{"text":"Yes"},"button2":{"text":"No"}}`,
		"directRawtextButtons": `{"type":"modal","title":"GoTestBDS Modal","content":"body",` +
			`"button1":{"rawtext":[{"text":"Yes"}]},"button2":{"rawtext":[{"text":"No"}]}}`,
		"rawtextTitle": `{"type":"modal","title":{"rawtext":[{"text":"GoTestBDS Modal"}]},"content":"body",` +
			`"button1":"Yes","button2":"No"}`,
	} {
		t.Run(name, func(t *testing.T) {
			f, err := NewForm([]byte(data), 1, nil)
			if err != nil {
				t.Fatalf("NewForm: %v", err)
			}
			if f.Title() != "GoTestBDS Modal" {
				t.Fatalf("title = %q", f.Title())
			}
			yes, no, ok := f.ModalFormButtons()
			if !ok {
				t.Fatalf("form type %q is not a modal", f.Type())
			}
			if yes.Text() != "Yes" {
				t.Fatalf("button1 = %q", yes.Text())
			}
			if no.Text() != "No" {
				t.Fatalf("button2 = %q", no.Text())
			}
		})
	}
}

func TestModalFormRetainsTranslatedButtonLabels(t *testing.T) {
	const first = `{"rawtext":[{"translate":"ui.continue"}]}`
	const second = `{"translate":"ui.dismiss","with":["result"]}`
	f, err := NewForm([]byte(`{"type":"modal","title":"Result","content":"Done","button1":`+first+`,"button2":`+second+`}`), 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	yes, no, ok := f.ModalFormButtons()
	if !ok || yes.Text() != first || no.Text() != second {
		t.Fatalf("translated labels must survive for later localization: %q, %q", yes.Text(), no.Text())
	}
}

// A translated placeholder must not discard the input or shift its response index.
func TestCustomFormLocalizedInput(t *testing.T) {
	const placeholder = `{"rawtext":[{"translate":"ui.search.placeholder"}]}`
	const input = `{"type":"input","text":{"translate":"ui.search"},"placeholder":` + placeholder + `,"default":"initial"}`
	for name, fields := range map[string]string{
		"content":                    `"content":[` + input + `]`,
		"elements":                   `"elements":[` + input + `]`,
		"empty content and elements": `"content":[],"elements":[` + input + `]`,
	} {
		t.Run(name, func(t *testing.T) {
			f, err := NewForm([]byte(`{"type":"custom_form","title":"Search",`+fields+`}`), 1, nil)
			if err != nil {
				t.Fatal(err)
			}
			body, ok := f.CustomFormContent()
			if !ok || len(body.Elements()) != 1 {
				t.Fatal("expected one search input")
			}
			field, ok := body.Elements()[0].(*FormInput)
			if !ok || field.Placeholder() != placeholder || field.Default() != "initial" {
				t.Fatalf("unexpected input: %#v", body.Elements()[0])
			}
			field.SetValue("o")
			value, err := body.MarshalJSON()
			if err != nil || string(value) != `["o"]` {
				t.Fatalf("response = %s, err = %v", value, err)
			}
		})
	}
}

func TestCustomFormMalformedFieldCannotDisappear(t *testing.T) {
	if _, err := NewForm([]byte(`{"type":"custom_form","content":[{"type":"unsupported_field"}]}`), 1, nil); err == nil {
		t.Fatal("expected a decode error instead of an empty form")
	}
}
