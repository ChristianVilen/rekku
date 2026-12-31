// Package pair keeps the paired devices and the pending pairing codes.
package pair

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"rekku/internal/atomicfile"
)

const (
	codeAlphabet  = "ABCDEFGHJKMNPQRSTVWXYZ23456789"
	codeLength    = 8
	codeTTL       = 5 * time.Minute
	maxWrongCodes = 5
	maxNameLength = 64
	// lastSeenSaveInterval limits how often Authenticate writes the file.
	lastSeenSaveInterval = time.Minute
)

// Device is a paired device.
type Device struct {
	ID       string
	Name     string
	PairedAt time.Time
	// LastSeen is the time of the last authenticated request, or zero if
	// there was none.
	LastSeen time.Time
	// APNs is the token for alert pushes.
	APNs         PushToken
	NotifyAlways bool
	NotifyDone   bool
	// LiveActivity is the ActivityKit push-to-start token of the Live
	// Activity panel.
	LiveActivity        PushToken
	LiveActivityEnabled bool
	AppClosed           bool
}

// PushToken is a device token for APNs and the APNs environment it is for.
type PushToken struct {
	Token   string
	Sandbox bool
}

// ErrCodeInvalid means that a pairing code is wrong, used, or expired.
var ErrCodeInvalid = errors.New("pairing code is wrong, used, or expired")

// ErrNoDevice means that there is no device with the given ID.
var ErrNoDevice = errors.New("no such device")

// Store keeps the paired devices in a file and the pending pairing codes in
// memory. It is safe for concurrent use.
type Store struct {
	path string
	now  func() time.Time

	// mu also covers the file, so that an older list never replaces a newer
	// one on disk.
	mu      sync.Mutex
	devices []*record
	codes   map[string]time.Time // code to expiry
	// wrongCodes counts the wrong codes since the last good code, the last
	// new code, or the last time the codes were voided.
	wrongCodes int
}

type record struct {
	Device
	tokenHash     [sha256.Size]byte
	savedLastSeen time.Time
}

// The file format of devices.json.
type storeFile struct {
	Devices []fileDevice `json:"devices"`
}

type fileDevice struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	TokenSHA256  string    `json:"tokenSha256"`
	PairedAt     time.Time `json:"pairedAt"`
	LastSeen     time.Time `json:"lastSeen,omitzero"`
	APNsToken    string    `json:"apnsToken,omitempty"`
	APNsSandbox  bool      `json:"apnsSandbox,omitempty"`
	NotifyAlways bool      `json:"notifyAlways,omitempty"`
	NotifyDone   bool      `json:"notifyDone,omitempty"`

	LiveActivityToken   string `json:"liveActivityToken,omitempty"`
	LiveActivitySandbox bool   `json:"liveActivitySandbox,omitempty"`
	LiveActivityEnabled bool   `json:"liveActivityEnabled,omitempty"`
	AppClosed           bool   `json:"appClosed,omitempty"`
}

// Open loads the store from the file at path. A missing file is an empty
// store; a file that cannot be read is an error. now is the clock.
func Open(path string, now func() time.Time) (*Store, error) {
	devices, err := load(path)
	if err != nil {
		return nil, err
	}
	return &Store{path: path, now: now, devices: devices, codes: map[string]time.Time{}}, nil
}

// NewCode makes a pairing code that is valid for 5 minutes and for one use.
// Codes made before stay valid until they expire.
func (s *Store) NewCode() (code string, expires time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.dropExpiredCodes(now)
	code = randomCode()
	expires = now.Add(codeTTL)
	s.codes[code] = expires
	s.wrongCodes = 0
	return code, expires
}

// Redeem trades a pairing code for a new device and its token. The store
// keeps only a hash of the token, so the caller gets the token this one time.
// The error is ErrCodeInvalid if the code is wrong, used, or expired. If the
// file cannot be written, the error says so and the code stays valid.
func (s *Store) Redeem(code, name string) (Device, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.dropExpiredCodes(now)
	pending, ok := s.matchCode(code)
	if !ok {
		s.wrongCodes++
		if s.wrongCodes >= maxWrongCodes {
			// A guess attack now needs the owner to run rekku pair again.
			clear(s.codes)
			s.wrongCodes = 0
		}
		return Device{}, "", ErrCodeInvalid
	}

	var raw [32]byte
	rand.Read(raw[:])
	token := base64.RawURLEncoding.EncodeToString(raw[:])
	r := &record{
		Device:    Device{ID: s.newID(), Name: cleanName(name), PairedAt: now},
		tokenHash: sha256.Sum256([]byte(token)),
	}
	s.devices = append(s.devices, r)
	if err := s.save(); err != nil {
		s.devices = s.devices[:len(s.devices)-1]
		return Device{}, "", err
	}
	delete(s.codes, pending)
	s.wrongCodes = 0
	return r.Device, token, nil
}

// Authenticate returns the device that token belongs to, and sets the
// device's last-seen time.
func (s *Store) Authenticate(token string) (Device, bool) {
	if token == "" {
		return Device{}, false
	}
	hash := sha256.Sum256([]byte(token))
	s.mu.Lock()
	defer s.mu.Unlock()
	var found *record
	for _, r := range s.devices {
		if subtle.ConstantTimeCompare(hash[:], r.tokenHash[:]) == 1 {
			found = r
		}
	}
	if found == nil {
		return Device{}, false
	}
	found.LastSeen = s.now()
	if found.LastSeen.Sub(found.savedLastSeen) >= lastSeenSaveInterval {
		// The last-seen time is only information, so a failed write does
		// not fail the request. The next request tries again.
		if err := s.save(); err != nil {
			slog.Warn("cannot save the last-seen time", "device", found.ID, "err", err)
		}
	}
	return found.Device, true
}

// Remove removes the device with the given ID. Its token stops working at
// once. The error is ErrNoDevice if there is no such device.
func (s *Store) Remove(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.find(id)
	if i < 0 {
		return ErrNoDevice
	}
	r := s.devices[i]
	s.devices = slices.Delete(s.devices, i, i+1)
	if err := s.save(); err != nil {
		s.devices = slices.Insert(s.devices, i, r)
		return err
	}
	return nil
}

// Devices returns the paired devices in the order they were paired.
func (s *Store) Devices() []Device {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := make([]Device, len(s.devices))
	for i, r := range s.devices {
		list[i] = r.Device
	}
	return list
}

// update runs fn on the device with the given ID and saves the file if fn
// reports a change. fn gets all records, so that it can also change other
// devices. If the save fails, update puts back every device as it was and
// returns the error. The error is ErrNoDevice if there is no such device.
func (s *Store) update(id string, fn func(target *Device, all []*record) (changed bool)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.find(id)
	if i < 0 {
		return ErrNoDevice
	}
	prev := make([]Device, len(s.devices))
	for j, r := range s.devices {
		prev[j] = r.Device
	}
	if !fn(&s.devices[i].Device, s.devices) {
		return nil
	}
	if err := s.save(); err != nil {
		for j, r := range s.devices {
			r.Device = prev[j]
		}
		return err
	}
	return nil
}

// SetPushConfig updates the APNs token and notification preferences for the
// device with the given ID. When token is non-empty, it clears the same token
// from any other paired device so re-pairing one phone never sends duplicates.
// The error is ErrNoDevice if there is no such device.
func (s *Store) SetPushConfig(id, token string, sandbox, notifyAlways, notifyDone bool) error {
	return s.update(id, func(d *Device, all []*record) bool {
		next := PushToken{Token: token, Sandbox: sandbox}
		changed := d.APNs != next || d.NotifyAlways != notifyAlways || d.NotifyDone != notifyDone
		d.APNs = next
		d.NotifyAlways = notifyAlways
		d.NotifyDone = notifyDone
		if dropFromOthers(all, id, token, func(r *record) *PushToken { return &r.APNs }) {
			changed = true
		}
		return changed
	})
}

// dropFromOthers clears the token that field selects from every record except
// the one with the given ID, and reports whether it cleared any. An empty
// token clears nothing.
func dropFromOthers(all []*record, id, token string, field func(*record) *PushToken) bool {
	if token == "" {
		return false
	}
	cleared := false
	for _, other := range all {
		if t := field(other); other.ID != id && t.Token == token {
			*t = PushToken{}
			cleared = true
		}
	}
	return cleared
}

// clearIfMatches clears t if it still holds token, and reports whether it did.
func clearIfMatches(t *PushToken, token string) bool {
	if t.Token == "" || t.Token != token {
		return false
	}
	*t = PushToken{}
	return true
}

// ClearAPNsToken removes the APNs token for the device with the given ID if it
// still matches token, for example after APNs reports that the token is no
// longer valid.
func (s *Store) ClearAPNsToken(id, token string) {
	err := s.update(id, func(d *Device, _ []*record) bool {
		return clearIfMatches(&d.APNs, token)
	})
	if err != nil && !errors.Is(err, ErrNoDevice) {
		slog.Warn("cannot save cleared APNs token", "device", id, "err", err)
	}
}

// SetLiveActivityConfig updates the push-to-start token and the Live Activity
// switch for the device with the given ID. When token is non-empty, it clears
// the same token from any other paired device, so that a phone paired again
// never gets two panels. The error is ErrNoDevice if there is no such device.
func (s *Store) SetLiveActivityConfig(id, token string, sandbox, enabled bool) error {
	return s.update(id, func(d *Device, all []*record) bool {
		next := PushToken{Token: token, Sandbox: sandbox}
		changed := d.LiveActivity != next || d.LiveActivityEnabled != enabled
		d.LiveActivity = next
		d.LiveActivityEnabled = enabled
		if dropFromOthers(all, id, token, func(r *record) *PushToken { return &r.LiveActivity }) {
			changed = true
		}
		return changed
	})
}

// ClearLiveActivityToken removes the push-to-start token for the device with
// the given ID if it still matches token, for example after APNs reports that
// the token is no longer valid.
func (s *Store) ClearLiveActivityToken(id, token string) {
	err := s.update(id, func(d *Device, _ []*record) bool {
		return clearIfMatches(&d.LiveActivity, token)
	})
	if err != nil && !errors.Is(err, ErrNoDevice) {
		slog.Warn("cannot save cleared push-to-start token", "device", id, "err", err)
	}
}

// SetAppClosed records whether the owner closed the app on the device. Clearing
// it also updates LastSeen.
func (s *Store) SetAppClosed(id string, closed bool) error {
	return s.update(id, func(d *Device, _ []*record) bool {
		changed := d.AppClosed != closed
		d.AppClosed = closed
		if !closed {
			now := s.now()
			if !d.LastSeen.Equal(now) {
				changed = true
			}
			d.LastSeen = now
		}
		return changed
	})
}

// RecordActivity clears AppClosed and updates LastSeen to now. It saves at once
// when AppClosed clears, and otherwise throttles disk writes to
// lastSeenSaveInterval.
func (s *Store) RecordActivity(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.find(id)
	if i < 0 {
		return ErrNoDevice
	}
	r := s.devices[i]
	wasClosed := r.AppClosed
	r.AppClosed = false
	r.LastSeen = s.now()
	if wasClosed || r.LastSeen.Sub(r.savedLastSeen) >= lastSeenSaveInterval {
		if err := s.save(); err != nil {
			if wasClosed {
				r.savedLastSeen = time.Time{}
			}
			return err
		}
	}
	return nil
}

// TouchLastSeen updates LastSeen without clearing AppClosed. It does nothing
// while AppClosed is set.
func (s *Store) TouchLastSeen(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.find(id)
	if i < 0 {
		return
	}
	r := s.devices[i]
	if r.AppClosed {
		return
	}
	r.LastSeen = s.now()
	if r.LastSeen.Sub(r.savedLastSeen) >= lastSeenSaveInterval {
		if err := s.save(); err != nil {
			slog.Warn("cannot save the last-seen time", "device", r.ID, "err", err)
		}
	}
}

func (s *Store) dropExpiredCodes(now time.Time) {
	for code, expires := range s.codes {
		if !now.Before(expires) {
			delete(s.codes, code)
		}
	}
}

// matchCode returns the pending code that equals code.
func (s *Store) matchCode(code string) (string, bool) {
	// Compare in constant time so that the time of a wrong guess tells
	// nothing about how close it was.
	found := ""
	for c := range s.codes {
		if subtle.ConstantTimeCompare([]byte(c), []byte(code)) == 1 {
			found = c
		}
	}
	return found, found != ""
}

func (s *Store) newID() string {
	for {
		var b [3]byte
		rand.Read(b[:])
		id := "d-" + hex.EncodeToString(b[:])
		if s.find(id) < 0 {
			return id
		}
	}
}

func (s *Store) find(id string) int {
	return slices.IndexFunc(s.devices, func(r *record) bool { return r.ID == id })
}

func (s *Store) save() error {
	file := storeFile{Devices: make([]fileDevice, len(s.devices))}
	for i, r := range s.devices {
		file.Devices[i] = fileDevice{
			ID:           r.ID,
			Name:         r.Name,
			TokenSHA256:  hex.EncodeToString(r.tokenHash[:]),
			PairedAt:     r.PairedAt,
			LastSeen:     r.LastSeen,
			APNsToken:    r.APNs.Token,
			APNsSandbox:  r.APNs.Sandbox,
			NotifyAlways: r.NotifyAlways,
			NotifyDone:   r.NotifyDone,

			LiveActivityToken:   r.LiveActivity.Token,
			LiveActivitySandbox: r.LiveActivity.Sandbox,
			LiveActivityEnabled: r.LiveActivityEnabled,
			AppClosed:           r.AppClosed,
		}
	}
	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return err
	}
	if err := atomicfile.Write(s.path, append(data, '\n')); err != nil {
		return fmt.Errorf("save the devices: %w", err)
	}
	for _, r := range s.devices {
		r.savedLastSeen = r.LastSeen
	}
	return nil
}

func load(path string) ([]*record, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var file storeFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("the devices file %s is corrupt: %w", path, err)
	}
	devices := make([]*record, 0, len(file.Devices))
	for _, d := range file.Devices {
		hash, err := hex.DecodeString(d.TokenSHA256)
		if err != nil || len(hash) != sha256.Size || d.ID == "" {
			return nil, fmt.Errorf("the devices file %s is corrupt: device %q is not valid", path, d.ID)
		}
		r := &record{
			Device: Device{
				ID:           d.ID,
				Name:         d.Name,
				PairedAt:     d.PairedAt,
				LastSeen:     d.LastSeen,
				APNs:         PushToken{Token: d.APNsToken, Sandbox: d.APNsSandbox},
				NotifyAlways: d.NotifyAlways,
				NotifyDone:   d.NotifyDone,

				LiveActivity:        PushToken{Token: d.LiveActivityToken, Sandbox: d.LiveActivitySandbox},
				LiveActivityEnabled: d.LiveActivityEnabled,
				AppClosed:           d.AppClosed,
			},
			savedLastSeen: d.LastSeen,
		}
		copy(r.tokenHash[:], hash)
		devices = append(devices, r)
	}
	return devices, nil
}

func randomCode() string {
	// Bytes at or above this limit are dropped, so that each character of
	// the alphabet is equally likely.
	const limit = 256 - 256%len(codeAlphabet)
	code := make([]byte, 0, codeLength)
	var buf [16]byte
	for len(code) < codeLength {
		rand.Read(buf[:])
		for _, b := range buf {
			if int(b) < limit && len(code) < codeLength {
				code = append(code, codeAlphabet[int(b)%len(codeAlphabet)])
			}
		}
	}
	return string(code)
}

// cleanName drops control characters, which also breaks each escape
// sequence, because rekku devices prints the name to a terminal. It also drops
// the format characters (Cf), such as direction marks, which are invisible and
// can change how the text around them looks.
func cleanName(name string) string {
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	if r := []rune(name); len(r) > maxNameLength {
		name = strings.TrimSpace(string(r[:maxNameLength]))
	}
	if name == "" {
		return "Unnamed device"
	}
	return name
}
