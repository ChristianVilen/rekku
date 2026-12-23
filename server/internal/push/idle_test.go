package push

import (
	"strings"
	"testing"
)

const lockedConsoleUsers = `"IOConsoleUsers" = ({"kCGSSessionOnConsoleKey"=Yes,"kSCSecuritySessionID"=100022,"kCGSSessionSystemSafeBoot"=No,"kCGSessionLoginDoneKey"=Yes,"kCGSSessionIDKey"=257,"kCGSSessionUserNameKey"="owner","kCGSSessionGroupIDKey"=20,"CGSSessionUniqueSessionUUID"="27E0079E-18BC-4C59-AB2B-A56D4C6890B4","CGSSessionScreenLockedTime"=1797509379,"kCGSessionLongUserNameKey"=,"CGSSessionScreenIsLocked"=Yes,"kCGSSessionAuditIDKey"=100022,"kCGSSessionLoginwindowSafeLogin"=No,"kCGSSessionUserIDKey"=501})`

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
