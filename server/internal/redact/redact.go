package redact

import (
	"net/url"
	"regexp"
	"strings"
)

const (
	secretName = `(?:passw(?:or)?d|passphrase|_pass|_pwd|secret|token|(?:api|access|private|secret)[_-]?key)`
	// value is a string with or without quotation marks. It can also be JSON
	// in a shell string ("{\"a\":\"b\"}"), a string that is cut before its
	// end, or a value that an earlier pattern or call redacted.
	value = `(?:\[redacted\]|\\"[^"]*"|"(?:\\.|[^"\\])*"|'[^']*'|["']?[^\s"',;)=:<>|&][^\s"',;)]*)`
	// flagValue is value, but not the next flag.
	flagValue = `(?:\[redacted\]|"(?:\\.|[^"\\])*"|'[^']*'|["']?[^\s"',;)<>|&-][^\s"',;)]*)`
)

var (
	// userinfoPattern also takes the characters that end a URL in urlPattern,
	// because a password can have them.
	userinfoPattern = regexp.MustCompile(`(://)[^\s/:@"']*:[^\s/"']+@`)
	urlPattern      = regexp.MustCompile("(?i)\\b[a-z][a-z0-9+.-]*://[^\\s\"'`<>()\\[\\]]+")
)

// secretPatterns match a secret. The first group, if there is one, is the text
// before the secret, which stays.
var secretPatterns = []*regexp.Regexp{
	// A private key to its end, or to the end of a text that is cut.
	regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----.*?(?:-----END [A-Z0-9 ]*PRIVATE KEY(?: BLOCK)?-----|$)`),
	regexp.MustCompile(`(?i)\b(authorization\\?["']?\s*:\s*)(?:(?:bearer|basic|token)\s+)?` + value),
	regexp.MustCompile(`(?i)\b(bearer\s+)[^\s"',;)]+`),
	// OpenAI and Anthropic, GitHub, Slack, GitLab, npm, AWS, Google, and JWT.
	regexp.MustCompile(`\b(?:sk-[A-Za-z0-9_-]{6,}|gh[pousr]_[A-Za-z0-9_]{6,}|github_pat_[A-Za-z0-9_]+|xox[a-zA-Z]-[A-Za-z0-9_-]{4,}` +
		`|glpat-[A-Za-z0-9_-]{6,}|npm_[A-Za-z0-9]{20,}|A[KS]IA[A-Z0-9]{12,}|AIza[A-Za-z0-9_-]{20,}|eyJ[A-Za-z0-9_-]{8,}(?:\.[A-Za-z0-9_-]+)*)`),
	// password=x, "password": "x", and X-Api-Key: x
	regexp.MustCompile(`(?i)(` + secretName + `\\?["']?\s*(?::?=|:)\s*)` + value),
	// Any other KEY=x. "key: x" is too often ordinary text.
	regexp.MustCompile(`(?i)\b((?:[a-z0-9_]+_)?key\s*=\s*)` + value),
	// --token x
	regexp.MustCompile(`(?i)(--[a-z0-9-]*` + secretName + `\s+)` + flagValue),
	// -u or --user in one curl command. For other commands, -u has other
	// meanings.
	regexp.MustCompile(`(?i)(\bcurl\b(?:"[^"]*"|'[^']*'|\\\n|[^|;&\n])*?\s(?:-[a-z]*u\s*|--(?:proxy-)?user[\s=]\s*))` + flagValue),
}

// Sensitive removes credentials from s, and the query strings and fragments of
// URLs. Cut s to a length only after this, because a secret that is cut can
// stay in the text.
func Sensitive(s string) string {
	s = userinfoPattern.ReplaceAllString(s, "$1")
	s = urlPattern.ReplaceAllStringFunc(s, scrubURL)
	for _, p := range secretPatterns {
		s = p.ReplaceAllString(s, "${1}[redacted]")
	}
	return s
}

func scrubURL(raw string) string {
	trimmed := strings.TrimRight(raw, ".,;:!?")
	suffix := raw[len(trimmed):]
	scheme, _, _ := strings.Cut(trimmed, "://")
	// The user name of an HTTP URL can be a token. For others, for example
	// ssh://git@github.com, it is only a name.
	secretUser := strings.Contains(strings.ToLower(scheme), "http")
	u, err := url.Parse(trimmed)
	if err != nil {
		if i := strings.IndexAny(trimmed, "?#"); i >= 0 {
			trimmed = trimmed[:i]
		}
		if scheme, rest, ok := strings.Cut(trimmed, "://"); ok && secretUser {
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
	if secretUser {
		u.User = nil
	}
	u.RawQuery = ""
	u.ForceQuery = false
	u.Fragment = ""
	return u.String() + suffix
}
