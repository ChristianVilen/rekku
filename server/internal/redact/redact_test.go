package redact

import (
	"net/url"
	"testing"
)

func TestSensitive(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"empty string", "", ""},
		{"url userinfo and query", "Fetch https://user:pass@host.example/api/v1?token=secret&a=1#frag", "Fetch https://host.example/api/v1"},
		{"url trailing punctuation", "See https://host.example/path?key=123. Also https://u:p@host.example/q?x=1, https://host.example/r?y=2!", "See https://host.example/path. Also https://host.example/q, https://host.example/r!"},
		{"malformed url password with at", "Fetch https://user:p@ss@host.example/path%ZZ?token=secret#frag", "Fetch https://host.example/path%ZZ"},
		{"malformed url password with at and no path", "Fetch https://user:p@ss@host.example:badport?token=secret#frag", "Fetch https://host.example:badport"},
		{"malformed url at in path only", "Fetch https://host.example/@alice/path%ZZ?token=secret#frag", "Fetch https://host.example/@alice/path%ZZ"},
		{"malformed url at in authority and path with punctuation", "See https://user:p@ss@host.example/@alice/path%ZZ?token=secret.", "See https://host.example/@alice/path%ZZ."},
		{"bearer token", "Failed with Bearer abcdef123456", "Failed with Bearer [redacted]"},
		{"authorization header", `curl -H "Authorization: Bearer sk-1234567890" https://api.example.com/v1`, `curl -H "Authorization: [redacted]" https://api.example.com/v1`},
		{"openai key", "bad key sk-ant-1234567890abcd", "bad key [redacted]"},
		{"github token", "push using ghp_1234567890abcdef", "push using [redacted]"},
		{"slack token", "token xoxb-12345-67890-abcdef", "token [redacted]"},
		{"env assignments", `API_KEY=secret123 TOKEN="my tok" DB_PASSWORD=pw CLIENT_SECRET=xyz`, "API_KEY=[redacted] TOKEN=[redacted] DB_PASSWORD=[redacted] CLIENT_SECRET=[redacted]"},
		{"clean text unchanged", "Fetch https://example.com/docs and check cfg[key]: value", "Fetch https://example.com/docs and check cfg[key]: value"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Sensitive(tc.in); got != tc.want {
				t.Errorf("Sensitive(%q)\n got: %q\nwant: %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestScrubMalformedURLFallback(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{"password containing at", "https://user:p@ss@host.example/path%ZZ?token=secret#frag", "https://host.example/path%ZZ"},
		{"password containing at without path", "https://user:p@ss@host.example:badport?token=secret#frag", "https://host.example:badport"},
		{"at in path only keeps host", "https://host.example/@alice/path%ZZ?token=secret#frag", "https://host.example/@alice/path%ZZ"},
		{"at in authority and path", "https://user:p@ss@host.example/@alice/path%ZZ?token=secret#frag", "https://host.example/@alice/path%ZZ"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := url.Parse(tc.raw); err == nil {
				t.Fatalf("url.Parse(%q) unexpectedly succeeded; test must exercise fallback", tc.raw)
			}
			if got := scrubURL(tc.raw); got != tc.want {
				t.Errorf("scrubURL(%q)\n got: %q\nwant: %q", tc.raw, got, tc.want)
			}
		})
	}
}
