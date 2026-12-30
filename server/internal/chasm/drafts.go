package chasm

import (
	"crypto/sha256"
	"encoding/hex"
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
	// maxFileName is the most characters of a file name for the phone.
	maxFileName = 100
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

// sharedAttachment is an attachment as the phone knows it: an image, or a file
// with only a name.
type sharedAttachment struct {
	id    string
	raw   json.RawMessage
	image *protocol.Image
	name  string
}

func shareAttachments(list []variant) []sharedAttachment {
	var shared []sharedAttachment
	images := map[string]string{}
	for _, a := range list {
		raw := a.raw()
		if img, ok := imageOf(a); ok {
			// The phone knows an image only by its blob. So a second one with
			// the same blob and, for example, another name is a file.
			if first, seen := images[img.Image]; !seen || first == string(raw) {
				images[img.Image] = string(raw)
				shared = append(shared, sharedAttachment{id: img.Image, raw: raw, image: &img})
				continue
			}
		}
		shared = append(shared, sharedAttachment{id: attachmentID(raw), raw: raw, name: attachmentName(a)})
	}
	return shared
}

// attachmentID returns the ID of a file for the phone. It is a hash, because
// the phone must not see a path.
func attachmentID(raw json.RawMessage) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func attachmentName(a variant) string {
	var body struct {
		Name     string    `json:"name"`
		Path     string    `json:"path"`
		Lines    int64     `json:"lines"`
		Terminal *struct{} `json:"terminal"`
	}
	_ = decode(a.body, &body)
	switch a.name {
	case "Text":
		kind := "Pasted text"
		if body.Terminal != nil {
			kind = "Terminal output"
		}
		switch {
		case body.Lines == 1:
			return kind + ", 1 line"
		case body.Lines > 1:
			return fmt.Sprintf("%s, %d lines", kind, body.Lines)
		}
		return kind
	case "Image":
		return strings.TrimSpace("Image " + cutRunes(body.Name, maxFileName))
	case "Video", "File":
		return strings.TrimSpace(a.name + " " + cutRunes(baseName(body.Path), maxFileName))
	}
	return "Attachment"
}
