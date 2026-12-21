package actor

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/sandertv/gophertunnel/minecraft/protocol"
	"github.com/sandertv/gophertunnel/minecraft/protocol/packet"
)

// NewForm ...
func NewForm(data []byte, id uint32, conn Conn) (*Form, error) {
	f := &Form{id: id, conn: conn}
	f.receipt.Bytes = len(data)

	err := json.Unmarshal(data, f)
	return f, err
}

// Form ...
type Form struct {
	conn        Conn
	used        bool
	id          uint32
	formType    FormType
	title       string
	receipt     FormReceipt
	submittedAt time.Time
	// raw keeps the payload the server sent. A form that parses into something
	// unusable is only diagnosable from its original JSON, and the bot sees
	// whatever shape the addon under test chose to send.
	raw []byte
	f   formInternals
}

// Raw returns the JSON the server sent for this form.
func (f *Form) Raw() string {
	return string(f.raw)
}

// UnmarshalJSON ...
func (f *Form) UnmarshalJSON(data []byte) error {
	header := struct {
		Title Text   `json:"title"`
		Type  string `json:"type"`
	}{}
	err := json.Unmarshal(data, &header)
	if err != nil {
		return err
	}

	f.title = header.Title.String()
	f.formType = FormType(header.Type)
	f.raw = data

	switch f.Type() {
	case FormTypeMenu:
		err = json.Unmarshal(data, &f.f.menuForm)
		for i := range f.f.Buttons {
			f.f.Buttons[i].f = f
			f.f.Buttons[i].index = i
		}
	case FormTypeModal:
		err = json.Unmarshal(data, &f.f.modalForm)
		f.f.Button1.f = f
		f.f.Button2.f = f
		f.f.Button2.index = 1
	case FormTypeCustom:
		err = json.Unmarshal(data, &f.f.customForm)
		f.f.Content.f = f
	}
	// Returning this used to be skipped, which turned a form whose body failed
	// to parse into a silently empty one — the caller then reported "0 buttons"
	// with no hint that decoding had failed at all.
	return err
}

// Type ...
func (f *Form) Type() FormType {
	return f.formType
}

// Title ...
func (f *Form) Title() string {
	return f.title
}

// ContentText returns the menu/modal body text from the raw form JSON.
//
// Menu forms store content only in the payload (not on the typed struct), and
// the viewer needs that string for the UI snapshot without changing how forms
// are answered.
//
// @returns the flattened content text, or empty when absent.
func (f *Form) ContentText() string {
	if len(f.raw) == 0 {
		return ""
	}
	var shape struct {
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(f.raw, &shape) != nil || len(shape.Content) == 0 {
		return ""
	}
	var t Text
	_ = t.UnmarshalJSON(shape.Content)
	return t.String()
}

// CustomFormContent ...
func (f *Form) CustomFormContent() (*Content, bool) {
	if f.Type() != FormTypeCustom {
		return nil, false
	}
	return &f.f.Content, true
}

// MenuFormButtons ...
func (f *Form) MenuFormButtons() ([]FormButton, bool) {
	if f.Type() != FormTypeMenu {
		return nil, false
	}
	return f.f.Buttons, true
}

// ModalFormButtons ...
func (f *Form) ModalFormButtons() (yes *FormButton, no *FormButton, ok bool) {
	if f.Type() != FormTypeModal {
		return
	}
	return &f.f.Button1, &f.f.Button2, true
}

// Ignore ...
func (f *Form) Ignore() error {
	return f.submit(nil)
}

// use ...
func (f *Form) use() error {
	if f.used {
		return fmt.Errorf("form has already been used")
	}
	f.used = true
	return nil
}

// submit sends ModalFormResponse packet.
func (f *Form) submit(data any) error {
	if err := f.use(); err != nil {
		return err
	}

	response := &packet.ModalFormResponse{
		FormID: f.id,
	}
	if data != nil {
		bytes, err := json.Marshal(data)
		if err != nil {
			return err
		}
		response.ResponseData = protocol.Option(bytes)
	} else {
		response.CancelReason = protocol.Option(uint8(packet.ModalFormCancelReasonUserClosed))
	}

	sent := time.Now()
	if err := f.conn.WritePacket(response); err != nil {
		return err
	}
	if data != nil {
		f.submittedAt = sent
	}
	return nil
}

// FormReceipt is deliberately small enough for one status message, even for
// large forms. Bytes is the JSON payload size before compression.
type FormReceipt struct {
	Sequence    uint64   `json:"sequence"`
	Bytes       int      `json:"bytes"`
	ButtonCount int      `json:"buttonCount"`
	ElapsedMs   *float64 `json:"elapsedMs,omitempty"`
}

// recordReceipt compares two bot-local monotonic timestamps. Ignore an
// already queued packet, a closed form or an unsuccessful write.
func (f *Form) recordReceipt(previous *Form, at time.Time) {
	f.receipt.Sequence = 1
	switch f.Type() {
	case FormTypeMenu:
		f.receipt.ButtonCount = len(f.f.Buttons)
	case FormTypeModal:
		f.receipt.ButtonCount = 2
	}
	if previous == nil {
		return
	}
	f.receipt.Sequence += previous.receipt.Sequence
	if !previous.submittedAt.IsZero() && !at.Before(previous.submittedAt) {
		ms := float64(at.Sub(previous.submittedAt)) / float64(time.Millisecond)
		f.receipt.ElapsedMs = &ms
	}
}

// Receipt returns metadata for this form. Only report a duration when the
// caller identifies the exact preceding form and the bot submitted it.
func (f *Form) Receipt(after uint64) (FormReceipt, error) {
	result := f.receipt
	if after == 0 {
		result.ElapsedMs = nil
	} else if result.Sequence != after+1 || result.ElapsedMs == nil {
		return FormReceipt{}, fmt.Errorf("cannot time form %d from response to form %d", result.Sequence, after)
	}
	return result, nil
}

// formInternals ...
type formInternals struct {
	customForm
	menuForm
	modalForm
}
