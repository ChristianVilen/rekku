package push

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	defaultAwayThreshold = 5 * time.Minute
	ioregTimeout         = 3 * time.Second
)

var hidIdlePattern = regexp.MustCompile(`"HIDIdleTime"\s*=\s*(\d+)`)

// IdleDuration returns how long the Mac has had no keyboard or mouse input,
// read from IOHIDSystem via ioreg.
func IdleDuration(ctx context.Context) (time.Duration, error) {
	ctx, cancel := context.WithTimeout(ctx, ioregTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ioreg", "-r", "-c", "IOHIDSystem", "-d", "1").Output()
	if err != nil {
		return 0, err
	}
	m := hidIdlePattern.FindSubmatch(out)
	if len(m) < 2 {
		return 0, errors.New("HIDIdleTime not found in ioreg output")
	}
	ns, err := strconv.ParseInt(string(m[1]), 10, 64)
	if err != nil {
		return 0, err
	}
	return time.Duration(ns), nil
}

// IsScreenLocked reports whether the macOS session of the server's own user
// is locked.
func IsScreenLocked(ctx context.Context) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, ioregTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ioreg", "-n", "Root", "-d", "1", "-w", "0").Output()
	if err != nil {
		return false, err
	}
	return screenLockedForUID(out, os.Getuid()), nil
}

// screenLockedForUID reports whether the IOConsoleUsers entry of uid in the
// output of `ioreg -n Root -d 1 -w 0` has CGSSessionScreenIsLocked=Yes.
// The top-level IOConsoleLocked is not used: on 2026-12-17 it stayed No while
// the screen was locked.
func screenLockedForUID(out []byte, uid int) bool {
	uidField := `"kCGSSessionUserIDKey"=` + strconv.Itoa(uid)
	for _, entry := range consoleUserEntries(out) {
		if hasField(entry, uidField) {
			return hasField(entry, `"CGSSessionScreenIsLocked"=Yes`)
		}
	}
	return false
}

// consoleUserEntries returns the {...} entries of the "IOConsoleUsers" array.
func consoleUserEntries(out []byte) []string {
	const key = `"IOConsoleUsers" = (`
	i := bytes.Index(out, []byte(key))
	if i < 0 {
		return nil
	}
	s := out[i+len(key):]
	var entries []string
	depth, start, inQuote := 0, 0, false
	for j, c := range s {
		switch {
		case inQuote:
			if c == '"' {
				inQuote = false
			}
		case c == '"':
			inQuote = true
		case c == '{':
			if depth == 0 {
				start = j
			}
			depth++
		case c == '}':
			depth--
			if depth < 0 {
				return entries
			}
			if depth == 0 {
				entries = append(entries, string(s[start:j+1]))
			}
		case c == ')' && depth == 0, c == '\n':
			return entries
		}
	}
	return entries
}

// hasField reports whether entry has field as a whole key=value pair, which
// ends with ',' or '}'. So uid 50 does not match "kCGSSessionUserIDKey"=501.
func hasField(entry, field string) bool {
	for rest := entry; ; {
		i := strings.Index(rest, field)
		if i < 0 {
			return false
		}
		rest = rest[i+len(field):]
		if rest != "" && (rest[0] == ',' || rest[0] == '}') {
			return true
		}
	}
}

// IsAway reports whether the owner is away from the Mac: either the screen is
// locked, or the Mac has had no keyboard or mouse input for at least threshold.
// On error, it logs at debug level and returns false conservatively.
func IsAway(ctx context.Context, threshold time.Duration) bool {
	if locked, err := IsScreenLocked(ctx); err != nil {
		slog.Debug("screen lock check failed", "err", err)
	} else if locked {
		return true
	}
	idle, err := IdleDuration(ctx)
	if err != nil {
		slog.Debug("idle time check failed", "err", err)
		return false
	}
	return idle >= threshold
}
