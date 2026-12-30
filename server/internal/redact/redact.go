package redact

import (
	"net/url"
	"regexp"
	"strings"
)

var (
	urlPattern        = regexp.MustCompile("https?://[^\\s\"'`<>()\\[\\]]+")
	authHeaderPattern = regexp.MustCompile(`(?i)\b(authorization\s*:\s*)(?:"[^"]*"|'[^']*'|(?:(?:bearer|basic|token)\s+)?[^\s"',;)]+)`)
	bearerPattern     = regexp.MustCompile(`(?i)\b(bearer\s+)[^\s"',;)]+`)
	secretTokenRe     = regexp.MustCompile(`\b(?:sk-[A-Za-z0-9_-]{6,}|gh[pousr]_[A-Za-z0-9_]{6,}|xox[a-zA-Z]-[A-Za-z0-9_-]{4,})`)
	envSecretPattern  = regexp.MustCompile(`(?i)\b((?:[A-Z0-9_]+_)?(?:KEY|TOKEN|SECRET|PASSWORD)\s*=\s*)(?:"[^"]*"|'[^']*'|[^\s"',;)]+)`)
)

// Sensitive removes credentials, query strings, fragments, auth headers,
// known API token prefixes, and secret env assignments from s.
func Sensitive(s string) string {
	if s == "" {
		return ""
	}
	s = urlPattern.ReplaceAllStringFunc(s, scrubURL)
	s = authHeaderPattern.ReplaceAllString(s, "${1}[redacted]")
	s = bearerPattern.ReplaceAllString(s, "${1}[redacted]")
	s = secretTokenRe.ReplaceAllString(s, "[redacted]")
	s = envSecretPattern.ReplaceAllString(s, "${1}[redacted]")
	return s
}

func scrubURL(raw string) string {
	trimmed := strings.TrimRight(raw, ".,;:!?")
	suffix := raw[len(trimmed):]
	u, err := url.Parse(trimmed)
	if err != nil {
		if i := strings.IndexAny(trimmed, "?#"); i >= 0 {
			trimmed = trimmed[:i]
		}
		if scheme, rest, ok := strings.Cut(trimmed, "://"); ok {
			authority, path := rest, ""
			if slash := strings.IndexByte(rest, '/'); slash >= 0 {
				authority, path = rest[:slash], rest[slash:]
			}
			// LastIndexByte avoids leaking part of a password that contains '@'.
			if at := strings.LastIndexByte(authority, '@'); at >= 0 {
				trimmed = scheme + "://" + authority[at+1:] + path
			}
		}
		return trimmed + suffix
	}
	u.User = nil
	u.RawQuery = ""
	u.ForceQuery = false
	u.Fragment = ""
	return u.String() + suffix
}
