package push

import (
	"math"
	"net/http"
	"strconv"
	"testing"
	"time"
)

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		val  string
		want time.Duration
	}{
		{"positive seconds", "120", 120 * time.Second},
		{"whitespace", "  45\t\n", 45 * time.Second},
		{"zero", "0", 0},
		{"negative", "-5", 0},
		{"leading plus", "+10", 0},
		{"duration overflow", strconv.FormatUint(uint64(math.MaxInt64/time.Second)+1, 10), time.Duration(math.MaxInt64)},
		{"uint64 overflow", "99999999999999999999999999999", time.Duration(math.MaxInt64)},
		{"future http date", now.Add(90 * time.Second).Format(http.TimeFormat), 90 * time.Second},
		{"equal http date", now.Format(http.TimeFormat), 0},
		{"past http date", now.Add(-time.Second).Format(http.TimeFormat), 0},
		{"empty", "", 0},
		{"spaces only", "   ", 0},
		{"invalid text", "soon", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseRetryAfter(tc.val, now); got != tc.want {
				t.Errorf("parseRetryAfter(%q) = %v, want %v", tc.val, got, tc.want)
			}
		})
	}
}

func TestAPNsErrorString(t *testing.T) {
	cases := []struct {
		name string
		err  apnsError
		want string
	}{
		{
			name: "sub-second retry-after rounds up to 1s",
			err:  apnsError{Status: 429, Reason: "TooManyRequests", RetryAfter: 250 * time.Millisecond},
			want: "APNs HTTP 429 (TooManyRequests), retry after 1s",
		},
		{
			name: "fractional seconds round to nearest second",
			err:  apnsError{Status: 503, RetryAfter: 89*time.Second + 700*time.Millisecond},
			want: "APNs HTTP 503, retry after 1m30s",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.err.Error(); got != tc.want {
				t.Errorf("Error() = %q, want %q", got, tc.want)
			}
		})
	}
}
