package chasm

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"rekku/internal/protocol"
)

const (
	// maxFileName is the most characters of a file name for the phone.
	maxFileName = 100
	// keptAgents is for how many agents the server keeps attachments, and
	// keptPerAgent how many of each. A draft and an edit have at most
	// maxAttachments each, so both always fit.
	keptAgents   = 64
	keptPerAgent = 256
)

// fileHash matches what attachmentID returns.
var fileHash = regexp.MustCompile(`^[0-9a-f]{64}$`)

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

// keptAttachments holds the JSON of the attachments that the phone can send
// back, by agent. The phone has only an ID of each one, and must not lose the
// rest, for example the notes on an image.
type keptAttachments struct {
	agents *recent[*recent[json.RawMessage]]
}

// attachmentOwner is the text that has an attachment. The same image can have
// other notes in each of them.
type attachmentOwner string

const (
	ofDraft attachmentOwner = "draft:"
	ofEdit  attachmentOwner = "edit:"
	ofQueue attachmentOwner = "queue:"
)

func newKeptAttachments() *keptAttachments {
	return &keptAttachments{agents: newRecent[*recent[json.RawMessage]](keptAgents)}
}

// keep takes all attachments in the live state of an agent that the phone can
// send back. Those of the edit and the draft come last, so that they are the
// newest ones and never fall out while they are in use.
func (k *keptAttachments) keep(agent string, l *live) {
	of, ok := k.agents.get(agent)
	if !ok {
		of = newRecent[json.RawMessage](keptPerAgent)
	}
	k.agents.renew(agent, of)
	add := func(owner attachmentOwner, list []variant) {
		for _, a := range shareAttachments(list) {
			of.renew(string(owner)+a.id, a.raw)
		}
	}
	for _, q := range l.Queued {
		if q.canEdit() {
			add(ofQueue, q.Attachments)
		}
	}
	if l.Edit != nil && l.Edit.Draft.shareable() {
		add(ofEdit, l.Edit.Draft.Attachments)
	}
	if l.Draft.shareable() {
		add(ofDraft, l.Draft.Attachments)
	}
}

// knows reports whether the server has seen a live state of the agent. If not,
// an unknown image can still be one from Chasm.
func (k *keptAttachments) knows(agent string) bool {
	_, ok := k.agents.get(agent)
	return ok
}

// find returns the attachment with an ID. It looks into owner first.
func (k *keptAttachments) find(agent string, owner attachmentOwner, id string) (json.RawMessage, bool) {
	of, ok := k.agents.get(agent)
	if !ok {
		return nil, false
	}
	for _, o := range []attachmentOwner{owner, ofDraft, ofEdit, ofQueue} {
		if raw, ok := of.get(string(o) + id); ok {
			return raw, true
		}
	}
	return nil, false
}
