package chasm

import (
	"encoding/json"
	"fmt"
	"strings"

	"rekku/internal/protocol"
)

const (
	// MaxPromptText is the most bytes of text that the phone can send for a
	// prompt or a draft.
	MaxPromptText = 256 << 10
	// maxAttachments is Chasm's limit for one prompt.
	maxAttachments = 20
)

// draft is a text with attachments that is not sent yet.
type draft struct {
	Rev         int       `json:"rev"`
	Text        string    `json:"text"`
	Attachments []variant `json:"attachments"`
	// readable is false if the server could not read a field. The phone must
	// not get such a draft, because its next save would delete the field.
	readable bool
}

// UnmarshalJSON never fails, so that an odd draft does not stop the chat.
func (d *draft) UnmarshalJSON(data []byte) error {
	type plain draft
	d.readable = json.Unmarshal(data, (*plain)(d)) == nil
	return nil
}

// shareable reports whether the phone can show the whole draft and send it
// back.
func (d draft) shareable() bool {
	if !d.readable || len(d.Text) > MaxPromptText || len(d.Attachments) > maxAttachments {
		return false
	}
	images := 0
	for _, a := range d.Attachments {
		if a.name == "" {
			return false
		}
		if _, ok := imageOf(a); ok {
			images++
		}
	}
	return images <= maxPromptImages
}

func (d draft) forPhone() protocol.Draft {
	p := protocol.Draft{Rev: d.Rev, Text: d.Text}
	for _, a := range shareAttachments(d.Attachments) {
		if a.image != nil {
			p.Images = append(p.Images, *a.image)
		} else {
			p.Files = append(p.Files, protocol.DraftFile{File: a.id, Name: a.name})
		}
	}
	return p
}

// compose returns the draft and the open edit. It leaves out one that the
// phone could not send back.
func (l *live) compose(agent string) protocol.Compose {
	c := protocol.Compose{Agent: agent}
	if l.Draft.shareable() {
		d := l.Draft.forPhone()
		c.Draft = &d
	}
	if e := l.Edit; e != nil && e.ID != "" && e.Draft.shareable() {
		c.Edit = &protocol.QueuedEdit{Edit: e.ID, Prompt: e.Prompt, Holds: e.Holds, Draft: e.Draft.forPhone()}
	}
	return c
}

// draftPayload is the body of the actions that save a text.
type draftPayload struct {
	target
	Edit        string            `json:"edit,omitempty"`
	Text        string            `json:"text"`
	Attachments []json.RawMessage `json:"attachments,omitempty"`
	BaseRev     int               `json:"base_rev"`
}

func pendingSaveDraft(m protocol.SaveDraft) (*pending, error) {
	p := &pending{id: m.Action, agent: m.Agent, savesDraft: true}
	name, from := "SetDraft", ofDraft
	if m.Edit != "" {
		if !ulid.MatchString(m.Edit) {
			return nil, errEditID
		}
		name, from, p.ofEdit = "SetQueuedEdit", ofEdit, true
	}
	return p, p.setDraft(name, from, m.Images, m.Files, draftPayload{target: target{m.Agent}, Edit: m.Edit, Text: m.Text, BaseRev: m.Rev})
}

func pendingFinishEdit(m protocol.FinishEdit) (*pending, error) {
	if !ulid.MatchString(m.Edit) {
		return nil, errEditID
	}
	if strings.TrimSpace(m.Text) == "" && len(m.Images)+len(m.Files) == 0 {
		return nil, badMessage("The prompt is empty.")
	}
	p := &pending{id: m.Action, agent: m.Agent, ofEdit: true}
	return p, p.setDraft("SaveQueuedEdit", ofEdit, m.Images, m.Files, draftPayload{target: target{m.Agent}, Edit: m.Edit, Text: m.Text, BaseRev: m.Rev})
}

func (p *pending) setDraft(name string, from attachmentOwner, images []protocol.Image, files []string, body draftPayload) error {
	if body.BaseRev < 0 {
		return badMessage("The revision of the draft is not valid.")
	}
	return p.attach(from, images, files, func(list []json.RawMessage) json.RawMessage {
		body.Attachments = list
		return action(name, body)
	})
}

// attach gives p the payload that build makes from the attachments of a
// message. The phone has only a part of each attachment, so the payload needs
// the kept ones. A message without attachments needs nothing else.
func (p *pending) attach(from attachmentOwner, images []protocol.Image, files []string, build func([]json.RawMessage) json.RawMessage) error {
	uploaded, err := newAttachments(images)
	if err != nil {
		return err
	}
	if len(images)+len(files) > maxAttachments {
		return badMessage(fmt.Sprintf("There are more than %d attachments.", maxAttachments))
	}
	for _, id := range files {
		if !fileHash.MatchString(id) {
			return badMessage("The ID of an attachment is not valid.")
		}
	}
	if len(images)+len(files) == 0 {
		p.payload = build(nil)
		return nil
	}
	p.fromKept = func(kept *keptAttachments) (json.RawMessage, error) {
		var list []json.RawMessage
		for i, img := range images {
			raw, ok := kept.find(p.agent, from, img.Image)
			if !ok {
				raw = encode(uploaded[i])
			}
			list = append(list, raw)
		}
		for _, id := range files {
			raw, ok := kept.find(p.agent, from, id)
			if !ok {
				return nil, outdated("An attachment is not on the Mac any more. Take it out, or open the chat again.")
			}
			list = append(list, raw)
		}
		return build(list), nil
	}
	return nil
}
