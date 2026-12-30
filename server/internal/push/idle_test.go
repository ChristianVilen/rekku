package push

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const lockedConsoleUsers = `"IOConsoleUsers" = ({"kCGSSessionOnConsoleKey"=Yes,"kSCSecuritySessionID"=100022,"kCGSSessionSystemSafeBoot"=No,"kCGSessionLoginDoneKey"=Yes,"kCGSSessionIDKey"=257,"kCGSSessionUserNameKey"="owner","kCGSSessionGroupIDKey"=20,"CGSSessionUniqueSessionUUID"="27E0079E-18BC-4C59-AB2B-A56D4C6890B4","CGSSessionScreenLockedTime"=1797509379,"kCGSessionLongUserNameKey"=,"CGSSessionScreenIsLocked"=Yes,"kCGSSessionAuditIDKey"=100022,"kCGSSessionLoginwindowSafeLogin"=No,"kCGSSessionUserIDKey"=501})`

func TestIsAway(t *testing.T) {
	const fail = "exit 1\n"
	echo := func(out string) string { return "/bin/cat <<'EOF'\n" + out + "\nEOF\n" }
	idle := func(d time.Duration) string {
		return echo(fmt.Sprintf(`      "HIDIdleTime" = %d`, d.Nanoseconds()))
	}
	user := fmt.Sprintf(`"kCGSSessionUserIDKey"=%d`, os.Getuid())
	unlocked := echo(`      "IOConsoleUsers" = ({` + user + `})`)
	locked := echo(`      "IOConsoleUsers" = ({"CGSSessionScreenIsLocked"=Yes,` + user + `})`)

	tests := []struct {
		name         string
		lock, idle   string // the shell script of each ioreg call
		wantLocked   bool
		wantLockErr  bool
		wantIdle     time.Duration
		wantIdleErr  bool
		wantAway     bool
		withoutIoreg bool
	}{
		{name: "locked", lock: locked, idle: idle(0), wantLocked: true, wantAway: true},
		{name: "idle below the limit", lock: unlocked, idle: idle(defaultAwayThreshold - 1), wantIdle: defaultAwayThreshold - 1},
		{name: "idle at the limit", lock: unlocked, idle: idle(defaultAwayThreshold), wantIdle: defaultAwayThreshold, wantAway: true},
		{name: "no lock state, idle", lock: fail, wantLockErr: true, idle: idle(time.Hour), wantIdle: time.Hour, wantAway: true},
		{name: "no idle time in the output", lock: unlocked, idle: echo("+-o IOHIDSystem"), wantIdleErr: true},
		{name: "idle time too large", lock: unlocked, idle: echo(`"HIDIdleTime" = 99999999999999999999`), wantIdleErr: true},
		{name: "ioreg fails", lock: fail, idle: fail, wantLockErr: true, wantIdleErr: true},
		{name: "no ioreg", withoutIoreg: true, wantLockErr: true, wantIdleErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.withoutIoreg {
				t.Setenv("PATH", t.TempDir())
			} else {
				fakeIoreg(t, tt.lock, tt.idle)
			}
			gotLocked, err := IsScreenLocked(t.Context())
			if gotLocked != tt.wantLocked || (err != nil) != tt.wantLockErr {
				t.Errorf("IsScreenLocked() = %v, %v, want %v, error %v", gotLocked, err, tt.wantLocked, tt.wantLockErr)
			}
			gotIdle, err := IdleDuration(t.Context())
			if gotIdle != tt.wantIdle || (err != nil) != tt.wantIdleErr {
				t.Errorf("IdleDuration() = %v, %v, want %v, error %v", gotIdle, err, tt.wantIdle, tt.wantIdleErr)
			}
			if got := IsAway(t.Context(), defaultAwayThreshold); got != tt.wantAway {
				t.Errorf("IsAway() = %v, want %v", got, tt.wantAway)
			}
		})
	}
}

// fakeIoreg makes an `ioreg` program the only program on PATH. It runs the
// shell script lock for the console users, and idle for IOHIDSystem.
func fakeIoreg(t *testing.T, lock, idle string) {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\nif [ \"$*\" = '-n Root -d 1 -w 0' ]; then\n" + lock +
		"elif [ \"$*\" = '-r -c IOHIDSystem -d 1' ]; then\n" + idle +
		"else\nexit 2\nfi\n"
	if err := os.WriteFile(filepath.Join(dir, "ioreg"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
}

func TestScreenLockedForUID(t *testing.T) {
	unlocked := strings.Replace(lockedConsoleUsers, `"CGSSessionScreenIsLocked"=Yes,`, "", 1)
	if unlocked == lockedConsoleUsers {
		t.Fatal("test setup: lock key not removed")
	}
	twoUsers := `"IOConsoleUsers" = ({"kCGSSessionUserNameKey"="owner","kCGSSessionUserIDKey"=501,"kCGSSessionOnConsoleKey"=Yes},{"kCGSSessionUserNameKey"="other","CGSSessionScreenIsLocked"=Yes,"kCGSSessionUserIDKey"=502})`
	ioreg := func(consoleUsers string) []byte {
		return []byte("+-o Root  <class IORegistryEntry, id 0x100000100, retain 22>\n" +
			"    {\n" +
			`      "IOConsoleLocked" = No` + "\n" +
			"      " + consoleUsers + "\n" +
			`      "IORegistryPlanes" = {"IOService"="IOService"}` + "\n" +
			"    }\n")
	}

	tests := []struct {
		name string
		out  []byte
		uid  int
		want bool
	}{
		{"own session locked", ioreg(lockedConsoleUsers), 501, true},
		{"own session unlocked", ioreg(unlocked), 501, false},
		{"only another user locked", ioreg(twoUsers), 501, false},
		{"other user's lock is theirs", ioreg(twoUsers), 502, true},
		{"uid prefix does not match", ioreg(lockedConsoleUsers), 50, false},
		{"no console users", ioreg(`"IOKitBuildVersion" = "Darwin"`), 501, false},
		{"empty output", nil, 501, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := screenLockedForUID(tt.out, tt.uid); got != tt.want {
				t.Errorf("screenLockedForUID(uid %d) = %v, want %v", tt.uid, got, tt.want)
			}
		})
	}
}
