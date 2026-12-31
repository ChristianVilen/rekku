package pair

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time          { return c.t }
func (c *fakeClock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newClock() *fakeClock {
	return &fakeClock{t: time.Date(2026, 12, 10, 14, 0, 0, 0, time.UTC)}
}

func openStore(t *testing.T, path string, clock *fakeClock) *Store {
	t.Helper()
	s, err := Open(path, clock.now)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	return s
}

func newStore(t *testing.T) (*Store, *fakeClock, string) {
	t.Helper()
	clock := newClock()
	path := filepath.Join(t.TempDir(), "devices.json")
	return openStore(t, path, clock), clock, path
}

func TestMissingFileIsEmptyStore(t *testing.T) {
	s, _, _ := newStore(t)
	if got := s.Devices(); len(got) != 0 {
		t.Fatalf("Devices() = %v, want none", got)
	}
}

func TestNewCodeFormat(t *testing.T) {
	s, clock, _ := newStore(t)
	const alphabet = "ABCDEFGHJKMNPQRSTVWXYZ23456789"
	seen := map[string]bool{}
	for range 50 {
		code, expires := s.NewCode()
		if len(code) != 8 {
			t.Fatalf("code %q has %d characters, want 8", code, len(code))
		}
		for _, r := range code {
			if !strings.ContainsRune(alphabet, r) {
				t.Fatalf("code %q has %q, which is not in the alphabet", code, r)
			}
		}
		if want := clock.now().Add(5 * time.Minute); !expires.Equal(want) {
			t.Fatalf("expires = %v, want %v", expires, want)
		}
		seen[code] = true
	}
	if len(seen) < 50 {
		t.Fatalf("50 codes have only %d different values", len(seen))
	}
}

func redeem(t *testing.T, s *Store, code, name string) (Device, string) {
	t.Helper()
	d, token, err := s.Redeem(code, name)
	if err != nil {
		t.Fatalf("Redeem(%q): %v", code, err)
	}
	return d, token
}

func pairDevice(t *testing.T, s *Store, name string) (Device, string) {
	t.Helper()
	code, _ := s.NewCode()
	return redeem(t, s, code, name)
}

func TestRedeemGivesDeviceAndToken(t *testing.T) {
	s, clock, _ := newStore(t)
	code, _ := s.NewCode()
	clock.advance(time.Minute)

	d, token := redeem(t, s, code, "Christian's iPhone")

	if !regexp.MustCompile(`^d-[0-9a-f]{6}$`).MatchString(d.ID) {
		t.Errorf("ID = %q, want d- and 6 hex characters", d.ID)
	}
	if d.Name != "Christian's iPhone" {
		t.Errorf("Name = %q", d.Name)
	}
	if !d.PairedAt.Equal(clock.now()) {
		t.Errorf("PairedAt = %v, want %v", d.PairedAt, clock.now())
	}
	if !d.LastSeen.IsZero() {
		t.Errorf("LastSeen = %v, want zero", d.LastSeen)
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 32 {
		t.Errorf("token %q is not 32 bytes in base64url without padding (err %v)", token, err)
	}
	if got := s.Devices(); len(got) != 1 || got[0] != d {
		t.Errorf("Devices() = %v, want [%v]", got, d)
	}
}

func TestCodeIsOneUse(t *testing.T) {
	s, _, _ := newStore(t)
	code, _ := s.NewCode()
	redeem(t, s, code, "first")
	if _, _, err := s.Redeem(code, "second"); !errors.Is(err, ErrCodeInvalid) {
		t.Fatalf("second Redeem: err = %v, want ErrCodeInvalid", err)
	}
	if got := len(s.Devices()); got != 1 {
		t.Fatalf("%d devices, want 1", got)
	}
}

func TestCodeIsValidForFiveMinutes(t *testing.T) {
	s, clock, _ := newStore(t)
	first, _ := s.NewCode()
	second, _ := s.NewCode()
	clock.advance(5*time.Minute - time.Second)
	redeem(t, s, first, "phone")
	clock.advance(time.Second)
	if _, _, err := s.Redeem(second, "pad"); !errors.Is(err, ErrCodeInvalid) {
		t.Fatalf("err after 5 minutes = %v, want ErrCodeInvalid", err)
	}
}

func TestOlderCodeStaysValid(t *testing.T) {
	s, clock, _ := newStore(t)
	older, _ := s.NewCode()
	clock.advance(time.Minute)
	newer, _ := s.NewCode()
	redeem(t, s, older, "phone")
	redeem(t, s, newer, "pad")
}

func TestWrongCodeIsInvalid(t *testing.T) {
	s, _, _ := newStore(t)
	s.NewCode()
	if _, _, err := s.Redeem("AAAAAAAA", "phone"); !errors.Is(err, ErrCodeInvalid) {
		t.Fatalf("err = %v, want ErrCodeInvalid", err)
	}
	if got := len(s.Devices()); got != 0 {
		t.Fatalf("%d devices, want 0", got)
	}
}

func wrongAttempts(t *testing.T, s *Store, n int) {
	t.Helper()
	for range n {
		if _, _, err := s.Redeem("AAAAAAAA", "attacker"); !errors.Is(err, ErrCodeInvalid) {
			t.Fatalf("wrong code: err = %v, want ErrCodeInvalid", err)
		}
	}
}

func TestFiveWrongAttemptsVoidAllCodes(t *testing.T) {
	s, _, _ := newStore(t)
	first, _ := s.NewCode()
	second, _ := s.NewCode()
	wrongAttempts(t, s, 5)
	for _, code := range []string{first, second} {
		if _, _, err := s.Redeem(code, "phone"); !errors.Is(err, ErrCodeInvalid) {
			t.Errorf("code after 5 wrong attempts: err = %v, want ErrCodeInvalid", err)
		}
	}
	// The owner runs rekku pair again.
	pairDevice(t, s, "phone")
}

func TestGoodCodeResetsWrongAttempts(t *testing.T) {
	s, _, _ := newStore(t)
	first, _ := s.NewCode()
	second, _ := s.NewCode()
	wrongAttempts(t, s, 4)
	redeem(t, s, first, "phone")
	wrongAttempts(t, s, 4)
	redeem(t, s, second, "pad")
}

func TestNewCodeResetsWrongAttempts(t *testing.T) {
	s, _, _ := newStore(t)
	wrongAttempts(t, s, 4)
	code, _ := s.NewCode()
	wrongAttempts(t, s, 1)
	redeem(t, s, code, "phone")
}

func TestAuthenticateGoodToken(t *testing.T) {
	s, clock, _ := newStore(t)
	paired, token := pairDevice(t, s, "phone")
	clock.advance(time.Hour)

	d, ok := s.Authenticate(token)
	if !ok {
		t.Fatal("Authenticate(good token) = false")
	}
	if d.ID != paired.ID {
		t.Errorf("ID = %q, want %q", d.ID, paired.ID)
	}
	if !d.LastSeen.Equal(clock.now()) {
		t.Errorf("LastSeen = %v, want %v", d.LastSeen, clock.now())
	}
	if got := s.Devices()[0].LastSeen; !got.Equal(clock.now()) {
		t.Errorf("Devices()[0].LastSeen = %v, want %v", got, clock.now())
	}
}

func TestAuthenticateWrongToken(t *testing.T) {
	s, _, _ := newStore(t)
	_, token := pairDevice(t, s, "phone")
	for _, wrong := range []string{"", "wrong", token[:len(token)-1], token + "A"} {
		if d, ok := s.Authenticate(wrong); ok {
			t.Errorf("Authenticate(%q) = %v, true; want false", wrong, d)
		}
	}
	if got := s.Devices()[0].LastSeen; !got.IsZero() {
		t.Errorf("LastSeen = %v after wrong tokens, want zero", got)
	}
}

func TestDevicesInPairingOrder(t *testing.T) {
	s, clock, _ := newStore(t)
	var want []string
	for _, name := range []string{"phone", "pad", "mini"} {
		d, _ := pairDevice(t, s, name)
		want = append(want, d.ID)
		clock.advance(time.Minute)
	}
	var got []string
	for _, d := range s.Devices() {
		got = append(got, d.ID)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("IDs = %v, want %v", got, want)
	}
}

func TestRemovedDeviceTokenStopsWorking(t *testing.T) {
	s, _, _ := newStore(t)
	phone, phoneToken := pairDevice(t, s, "phone")
	pad, padToken := pairDevice(t, s, "pad")

	if err := s.Remove(phone.ID); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if _, ok := s.Authenticate(phoneToken); ok {
		t.Error("removed device still authenticates")
	}
	if _, ok := s.Authenticate(padToken); !ok {
		t.Error("other device does not authenticate")
	}
	if got := s.Devices(); len(got) != 1 || got[0].ID != pad.ID {
		t.Errorf("Devices() = %v, want only %s", got, pad.ID)
	}
}

func TestRemoveUnknownDevice(t *testing.T) {
	s, _, _ := newStore(t)
	pairDevice(t, s, "phone")
	if err := s.Remove("d-000000"); !errors.Is(err, ErrNoDevice) {
		t.Fatalf("err = %v, want ErrNoDevice", err)
	}
	if got := len(s.Devices()); got != 1 {
		t.Fatalf("%d devices, want 1", got)
	}
}

func TestReopenedStoreKeepsDevices(t *testing.T) {
	s, clock, path := newStore(t)
	phone, token := pairDevice(t, s, "phone")

	reopened := openStore(t, path, clock)
	got := reopened.Devices()
	if len(got) != 1 || got[0].ID != phone.ID || got[0].Name != phone.Name || !got[0].PairedAt.Equal(phone.PairedAt) {
		t.Fatalf("Devices() = %v, want [%v]", got, phone)
	}
	if _, ok := reopened.Authenticate(token); !ok {
		t.Fatal("token does not authenticate after reopen")
	}
}

func TestFileHoldsNoTokenAndIsPrivate(t *testing.T) {
	s, _, path := newStore(t)
	d, token := pairDevice(t, s, "phone")

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), d.ID) {
		t.Fatalf("file does not hold the device:\n%s", data)
	}
	if strings.Contains(string(data), token) {
		t.Fatalf("file holds the token:\n%s", data)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("mode = %o, want 600", mode)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("directory has %d entries, want only the devices file", len(entries))
	}
}

func TestRemoveIsSaved(t *testing.T) {
	s, clock, path := newStore(t)
	phone, token := pairDevice(t, s, "phone")
	pairDevice(t, s, "pad")
	if err := s.Remove(phone.ID); err != nil {
		t.Fatal(err)
	}

	reopened := openStore(t, path, clock)
	if got := len(reopened.Devices()); got != 1 {
		t.Fatalf("%d devices after reopen, want 1", got)
	}
	if _, ok := reopened.Authenticate(token); ok {
		t.Fatal("removed device authenticates after reopen")
	}
}

func TestCorruptFileIsError(t *testing.T) {
	hash := strings.Repeat("0a", 32)
	device := func(id, hash string) string {
		return `{"devices": [{"id": "` + id + `", "name": "iPhone", "tokenSha256": "` + hash + `", "pairedAt": "2026-12-10T14:00:00Z"}]}`
	}
	for _, tc := range []struct {
		name, file string
		ok         bool
	}{
		{"good device", device("d-112233", hash), true},
		{"json that is cut", `{"devices": [`, false},
		{"token hash that is not hex", device("d-112233", "zz"+hash[2:]), false},
		{"token hash that is too short", device("d-112233", hash[2:]), false},
		{"no token hash", device("d-112233", ""), false},
		{"empty device ID", device("", hash), false},
	} {
		path := filepath.Join(t.TempDir(), "devices.json")
		if err := os.WriteFile(path, []byte(tc.file), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(path, newClock().now); (err == nil) != tc.ok {
			t.Errorf("%s: Open gives the error %v, want ok %v", tc.name, err, tc.ok)
		}
	}
}

func TestCodesAreNotSaved(t *testing.T) {
	s, clock, path := newStore(t)
	code, _ := s.NewCode()
	reopened := openStore(t, path, clock)
	if _, _, err := reopened.Redeem(code, "phone"); !errors.Is(err, ErrCodeInvalid) {
		t.Fatalf("err = %v, want ErrCodeInvalid", err)
	}
}

func TestLastSeenIsSavedAtMostOncePerMinute(t *testing.T) {
	s, clock, path := newStore(t)
	start := clock.now()
	_, token := pairDevice(t, s, "phone")
	savedLastSeen := func() time.Time {
		t.Helper()
		return openStore(t, path, clock).Devices()[0].LastSeen
	}
	authenticateAt := func(d time.Duration) {
		t.Helper()
		clock.t = start.Add(d)
		if _, ok := s.Authenticate(token); !ok {
			t.Fatal("Authenticate failed")
		}
	}

	authenticateAt(10 * time.Second)
	if got, want := savedLastSeen(), start.Add(10*time.Second); !got.Equal(want) {
		t.Fatalf("saved LastSeen = %v, want %v", got, want)
	}
	authenticateAt(40 * time.Second)
	if got, want := savedLastSeen(), start.Add(10*time.Second); !got.Equal(want) {
		t.Fatalf("saved LastSeen = %v, want %v (no write within a minute)", got, want)
	}
	authenticateAt(70 * time.Second)
	if got, want := savedLastSeen(), start.Add(70*time.Second); !got.Equal(want) {
		t.Fatalf("saved LastSeen = %v, want %v", got, want)
	}
}

// breakSaves renames the directory of the devices file away, so that a save
// fails until the returned func renames it back.
func breakSaves(t *testing.T, path string) (repair func()) {
	t.Helper()
	dir := filepath.Dir(path)
	away := dir + "-away"
	if err := os.Rename(dir, away); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if err := os.Rename(away, dir); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRedeemFailsWhenFileCannotBeWritten(t *testing.T) {
	s, _, path := newStore(t)
	code, _ := s.NewCode()
	repair := breakSaves(t, path)

	if _, _, err := s.Redeem(code, "phone"); err == nil || errors.Is(err, ErrCodeInvalid) {
		t.Fatalf("err = %v, want a write error", err)
	}
	if got := len(s.Devices()); got != 0 {
		t.Fatalf("%d devices, want 0", got)
	}

	repair()
	redeem(t, s, code, "phone")
}

func TestAuthenticateWhenFileCannotBeWritten(t *testing.T) {
	s, clock, path := newStore(t)
	paired, token := pairDevice(t, s, "phone")
	repair := breakSaves(t, path)

	d, ok := s.Authenticate(token)
	if !ok || d.ID != paired.ID || !d.LastSeen.Equal(clock.now()) {
		t.Fatalf("Authenticate = %+v, %v, want the phone", d, ok)
	}

	// The next request saves the time, although no minute is over.
	repair()
	clock.advance(time.Second)
	if _, ok := s.Authenticate(token); !ok {
		t.Fatal("Authenticate failed after the repair")
	}
	if got := openStore(t, path, clock).Devices()[0].LastSeen; !got.Equal(clock.now()) {
		t.Errorf("saved LastSeen = %v, want %v", got, clock.now())
	}
}

func TestFailedSaveChangesNothing(t *testing.T) {
	tests := []struct {
		name   string
		change func(s *Store, id string) error
	}{
		{"Remove", (*Store).Remove},
		// The token moves away from another device, which must get it back.
		{"SetPushConfig", func(s *Store, id string) error {
			return s.SetPushConfig(id, "aa11", true, true, true)
		}},
		{"SetLiveActivityConfig", func(s *Store, id string) error {
			return s.SetLiveActivityConfig(id, "bb22", true, true)
		}},
		{"SetAppClosed", func(s *Store, id string) error {
			return s.SetAppClosed(id, true)
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s, _, path := newStore(t)
			owner, _ := pairDevice(t, s, "phone")
			middle, token := pairDevice(t, s, "pad")
			pairDevice(t, s, "mini")
			if err := s.SetPushConfig(owner.ID, "aa11", false, false, true); err != nil {
				t.Fatal(err)
			}
			if err := s.SetLiveActivityConfig(owner.ID, "bb22", false, true); err != nil {
				t.Fatal(err)
			}
			before := s.Devices()

			repair := breakSaves(t, path)
			if err := tc.change(s, middle.ID); err == nil || errors.Is(err, ErrNoDevice) {
				t.Fatalf("err = %v, want a write error", err)
			}
			if got := s.Devices(); !slices.Equal(got, before) {
				t.Errorf("devices after the failed save = %+v, want %+v", got, before)
			}

			repair()
			if _, ok := s.Authenticate(token); !ok {
				t.Error("the device no longer authenticates")
			}
			if err := tc.change(s, middle.ID); err != nil {
				t.Errorf("second try: %v", err)
			}
		})
	}
}

func TestConcurrentUse(t *testing.T) {
	s, _, _ := newStore(t)
	_, token := pairDevice(t, s, "phone")
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 5 {
				code, _ := s.NewCode()
				d, _, err := s.Redeem(code, "pad")
				if err != nil {
					t.Errorf("Redeem: %v", err)
					return
				}
				if _, ok := s.Authenticate(token); !ok {
					t.Error("Authenticate failed")
				}
				s.Devices()
				if err := s.Remove(d.ID); err != nil {
					t.Errorf("Remove: %v", err)
				}
			}
		})
	}
	wg.Wait()
	if got := len(s.Devices()); got != 1 {
		t.Fatalf("%d devices, want 1", got)
	}
}

func TestDeviceName(t *testing.T) {
	long := strings.Repeat("ä", 70)
	tests := []struct {
		in, want string
	}{
		{"  iPad  ", "iPad"},
		{"", "Unnamed device"},
		{" \t\n ", "Unnamed device"},
		{long, strings.Repeat("ä", 64)},
		// Control characters go, so an escape sequence cannot reach the
		// terminal of rekku devices.
		{"iPad\x1b[2J", "iPad[2J"},
		{"\x1b]0;title\x07Phone", "]0;titlePhone"},
		{"a\tb\nc\u0085d\u009b31m", "abcd31m"},
		// They go before the trim and before the length limit.
		{"\x00 iPad \x7f", "iPad"},
		{strings.Repeat("a\x07", 70), strings.Repeat("a", 64)},
		// Format characters go too. A direction mark can make the name look
		// like another one.
		{"iPad\u202egnp.exe", "iPadgnp.exe"},
		{"\u2066iPhone\u2069\u200f", "iPhone"},
		{"\ufeffi\u200bP\u00adad", "iPad"},
		{"\u200b\u2060", "Unnamed device"},
	}
	for _, tt := range tests {
		s, _, _ := newStore(t)
		d, _ := pairDevice(t, s, tt.in)
		if d.Name != tt.want {
			t.Errorf("name %q became %q, want %q", tt.in, d.Name, tt.want)
		}
	}
}

// tokenKinds are the two push tokens of a device, each with its settings.
var tokenKinds = []struct {
	name  string
	set   func(s *Store, id, token string, sandbox bool) error
	clear func(s *Store, id, token string)
	token func(Device) PushToken
	// settings reports whether the device has the settings that set gave it.
	settings func(Device) bool
}{
	{
		name: "APNs",
		set: func(s *Store, id, token string, sandbox bool) error {
			return s.SetPushConfig(id, token, sandbox, false, true)
		},
		clear:    (*Store).ClearAPNsToken,
		token:    func(d Device) PushToken { return d.APNs },
		settings: func(d Device) bool { return !d.NotifyAlways && d.NotifyDone },
	},
	{
		name: "Live Activity",
		set: func(s *Store, id, token string, sandbox bool) error {
			return s.SetLiveActivityConfig(id, token, sandbox, true)
		},
		clear:    (*Store).ClearLiveActivityToken,
		token:    func(d Device) PushToken { return d.LiveActivity },
		settings: func(d Device) bool { return d.LiveActivityEnabled },
	},
}

func TestTokenSavedAndCleared(t *testing.T) {
	for _, kind := range tokenKinds {
		t.Run(kind.name, func(t *testing.T) {
			s, clock, path := newStore(t)
			d, _ := pairDevice(t, s, "phone")
			want := func(when string, token PushToken) {
				t.Helper()
				got := openStore(t, path, clock).Devices()[0]
				if kind.token(got) != token || !kind.settings(got) {
					t.Fatalf("%s: got %+v, want the token %+v", when, got, token)
				}
			}

			if err := kind.set(s, "d-000000", "aa11", true); !errors.Is(err, ErrNoDevice) {
				t.Fatalf("set for an unknown device = %v, want ErrNoDevice", err)
			}
			if err := kind.set(s, d.ID, "aa11", true); err != nil {
				t.Fatal(err)
			}
			want("after set", PushToken{Token: "aa11", Sandbox: true})
			kind.clear(s, d.ID, "dead")
			want("after a clear of an older token", PushToken{Token: "aa11", Sandbox: true})
			kind.clear(s, d.ID, "aa11")
			want("after clear", PushToken{})
		})
	}
}

func TestTokenLeavesOtherDevice(t *testing.T) {
	for _, kind := range tokenKinds {
		t.Run(kind.name, func(t *testing.T) {
			s, clock, path := newStore(t)
			for range 2 {
				d, _ := pairDevice(t, s, "iPad")
				if err := kind.set(s, d.ID, "aa11", false); err != nil {
					t.Fatal(err)
				}
			}
			devs := openStore(t, path, clock).Devices()
			if got := kind.token(devs[0]); got != (PushToken{}) {
				t.Errorf("the old device kept the token: %+v", got)
			}
			if got := kind.token(devs[1]); got.Token != "aa11" {
				t.Errorf("the new device has no token: %+v", got)
			}
		})
	}
}

func TestLegacyDevicesFileLoadsCleanly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "devices.json")
	legacy := `{
  "devices": [
    {
      "id": "d-112233",
      "name": "iPhone",
      "tokenSha256": "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
      "pairedAt": "2026-12-10T14:00:00Z"
    }
  ]
}
`
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	s := openStore(t, path, newClock())
	devs := s.Devices()
	if len(devs) != 1 {
		t.Fatalf("got %d devices, want 1", len(devs))
	}
	d := devs[0]
	if d.ID != "d-112233" || d.APNs != (PushToken{}) || d.NotifyAlways || d.NotifyDone {
		t.Fatalf("unexpected legacy device: %+v", d)
	}
}

// TestDevicesFileKeysStayTheSame guards the file on the owner's Mac: a file
// with every push key must load, and saving it must write the same keys and
// values.
func TestDevicesFileKeysStayTheSame(t *testing.T) {
	path := filepath.Join(t.TempDir(), "devices.json")
	const original = `{
  "devices": [
    {
      "id": "d-112233",
      "name": "iPhone",
      "tokenSha256": "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
      "pairedAt": "2026-12-10T14:00:00Z",
      "lastSeen": "2026-12-11T09:30:00Z",
      "apnsToken": "aa11",
      "apnsSandbox": true,
      "notifyAlways": true,
      "notifyDone": true,
      "liveActivityToken": "bb22",
      "liveActivitySandbox": true,
      "liveActivityEnabled": true
    }
  ]
}
`
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	s := openStore(t, path, newClock())
	d := s.Devices()[0]
	if d.APNs != (PushToken{Token: "aa11", Sandbox: true}) || d.LiveActivity != (PushToken{Token: "bb22", Sandbox: true}) ||
		!d.NotifyAlways || !d.NotifyDone || !d.LiveActivityEnabled {
		t.Fatalf("loaded device: %+v", d)
	}

	// Flip a setting and back, so that the file is saved twice and ends equal.
	if err := s.SetPushConfig(d.ID, "aa11", true, true, false); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPushConfig(d.ID, "aa11", true, true, true); err != nil {
		t.Fatal(err)
	}
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var want, got any
	if err := json.Unmarshal([]byte(original), &want); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(saved, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("saved file differs:\n%s\nwant:\n%s", saved, original)
	}
}

func TestSetAppClosed(t *testing.T) {
	s, clock, path := newStore(t)
	d, _ := pairDevice(t, s, "phone")

	if err := s.SetAppClosed("d-000000", true); !errors.Is(err, ErrNoDevice) {
		t.Fatalf("unknown device: err = %v, want ErrNoDevice", err)
	}

	clock.advance(10 * time.Second)
	if err := s.SetAppClosed(d.ID, true); err != nil {
		t.Fatalf("SetAppClosed(true): %v", err)
	}
	reopened := openStore(t, path, clock).Devices()[0]
	if !reopened.AppClosed {
		t.Fatalf("reopened AppClosed = false, want true")
	}
	if !reopened.LastSeen.IsZero() {
		t.Fatalf("reopened LastSeen = %v, want zero", reopened.LastSeen)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"appClosed": true`) {
		t.Fatalf("devices.json missing appClosed:\n%s", data)
	}

	clock.advance(10 * time.Second)
	if err := s.SetAppClosed(d.ID, false); err != nil {
		t.Fatalf("SetAppClosed(false): %v", err)
	}
	reopened = openStore(t, path, clock).Devices()[0]
	if reopened.AppClosed {
		t.Fatalf("reopened AppClosed = true, want false")
	}
	if !reopened.LastSeen.Equal(clock.now()) {
		t.Fatalf("reopened LastSeen = %v, want %v", reopened.LastSeen, clock.now())
	}

	data, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), `"appClosed"`) {
		t.Fatalf("devices.json should omit false appClosed:\n%s", data)
	}
}

func TestRecordActivity(t *testing.T) {
	s, clock, path := newStore(t)
	start := clock.now()
	d, _ := pairDevice(t, s, "phone")

	if err := s.RecordActivity("d-000000"); !errors.Is(err, ErrNoDevice) {
		t.Fatalf("unknown device: err = %v, want ErrNoDevice", err)
	}

	// First activity saves because savedLastSeen is zero.
	clock.t = start.Add(10 * time.Second)
	if err := s.RecordActivity(d.ID); err != nil {
		t.Fatalf("RecordActivity: %v", err)
	}
	if got := openStore(t, path, clock).Devices()[0].LastSeen; !got.Equal(clock.now()) {
		t.Fatalf("saved LastSeen = %v, want %v", got, clock.now())
	}

	// Within lastSeenSaveInterval while already open: updates memory, throttles disk save.
	clock.t = start.Add(30 * time.Second)
	if err := s.RecordActivity(d.ID); err != nil {
		t.Fatalf("RecordActivity: %v", err)
	}
	if got := s.Devices()[0].LastSeen; !got.Equal(start.Add(30 * time.Second)) {
		t.Fatalf("in-memory LastSeen = %v, want %v", got, start.Add(30*time.Second))
	}
	if got := openStore(t, path, clock).Devices()[0].LastSeen; !got.Equal(start.Add(10 * time.Second)) {
		t.Fatalf("saved LastSeen = %v, want %v (throttled)", got, start.Add(10*time.Second))
	}

	// Closing saves immediately; reopening via RecordActivity within 1m also saves immediately.
	clock.t = start.Add(40 * time.Second)
	if err := s.SetAppClosed(d.ID, true); err != nil {
		t.Fatal(err)
	}
	clock.t = start.Add(50 * time.Second)
	if err := s.RecordActivity(d.ID); err != nil {
		t.Fatalf("RecordActivity after close: %v", err)
	}
	reopened := openStore(t, path, clock).Devices()[0]
	if reopened.AppClosed {
		t.Fatalf("saved AppClosed = true, want false")
	}
	if !reopened.LastSeen.Equal(start.Add(50 * time.Second)) {
		t.Fatalf("saved LastSeen = %v, want %v", reopened.LastSeen, start.Add(50*time.Second))
	}

	// Past lastSeenSaveInterval saves again.
	clock.t = start.Add(110 * time.Second)
	if err := s.RecordActivity(d.ID); err != nil {
		t.Fatalf("RecordActivity after interval: %v", err)
	}
	if got := openStore(t, path, clock).Devices()[0].LastSeen; !got.Equal(start.Add(110 * time.Second)) {
		t.Fatalf("saved LastSeen = %v, want %v", got, start.Add(110*time.Second))
	}
}

func TestTouchLastSeen(t *testing.T) {
	s, clock, path := newStore(t)
	start := clock.now()
	d, _ := pairDevice(t, s, "phone")

	// Unknown device does not panic.
	s.TouchLastSeen("d-000000")

	clock.t = start.Add(10 * time.Second)
	s.TouchLastSeen(d.ID)
	if got := openStore(t, path, clock).Devices()[0].LastSeen; !got.Equal(start.Add(10 * time.Second)) {
		t.Fatalf("saved LastSeen = %v, want %v", got, start.Add(10*time.Second))
	}

	// Throttled within lastSeenSaveInterval.
	clock.t = start.Add(40 * time.Second)
	s.TouchLastSeen(d.ID)
	if got := s.Devices()[0].LastSeen; !got.Equal(start.Add(40 * time.Second)) {
		t.Fatalf("in-memory LastSeen = %v, want %v", got, start.Add(40*time.Second))
	}
	if got := openStore(t, path, clock).Devices()[0].LastSeen; !got.Equal(start.Add(10 * time.Second)) {
		t.Fatalf("saved LastSeen = %v, want %v (throttled)", got, start.Add(10*time.Second))
	}

	// Saved once interval passes.
	clock.t = start.Add(70 * time.Second)
	s.TouchLastSeen(d.ID)
	if got := openStore(t, path, clock).Devices()[0].LastSeen; !got.Equal(start.Add(70 * time.Second)) {
		t.Fatalf("saved LastSeen = %v, want %v", got, start.Add(70*time.Second))
	}

	// When AppClosed is true, TouchLastSeen does not clear it and does not move LastSeen.
	if err := s.SetAppClosed(d.ID, true); err != nil {
		t.Fatal(err)
	}
	clock.t = start.Add(5 * time.Minute)
	s.TouchLastSeen(d.ID)
	got := s.Devices()[0]
	if !got.AppClosed {
		t.Fatalf("AppClosed = false, want true")
	}
	if !got.LastSeen.Equal(start.Add(70 * time.Second)) {
		t.Fatalf("LastSeen = %v, want %v (unchanged while closed)", got.LastSeen, start.Add(70*time.Second))
	}
	reopened := openStore(t, path, clock).Devices()[0]
	if !reopened.AppClosed || !reopened.LastSeen.Equal(start.Add(70*time.Second)) {
		t.Fatalf("reopened = %+v, want AppClosed=true LastSeen=%v", reopened, start.Add(70*time.Second))
	}
}
