package api

import (
	"cmp"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

const (
	previewCookie = "rekku_preview"
	// previewDown marks the page that the server shows while the dev server
	// does not answer.
	previewDown = "Rekku-Preview"
)

// newPreviewProxy passes requests for https://<public> on to the dev server on
// the port. The dev server sees them as requests from a browser on the Mac:
// Vite refuses another Host, and Next.js refuses server actions with another
// Origin or with X-Forwarded-Host.
func newPreviewProxy(public string, port int, transport http.RoundTripper, errorLog *log.Logger) http.Handler {
	// Not 127.0.0.1, because Vite can listen on ::1 only.
	target := "localhost:" + strconv.Itoa(port)
	return &httputil.ReverseProxy{
		Transport: transport,
		ErrorLog:  errorLog,
		Rewrite: func(r *httputil.ProxyRequest) {
			r.Out.URL.Scheme = "http"
			r.Out.URL.Host = target
			r.Out.Host = target
			// ReverseProxy changes a query that Go cannot parse.
			r.Out.URL.RawQuery = r.In.URL.RawQuery
			for name := range r.Out.Header {
				if strings.HasPrefix(name, "X-Forwarded-") {
					delete(r.Out.Header, name)
				}
			}
			if r.In.Header.Get("Origin") == "https://"+public {
				r.Out.Header.Set("Origin", "http://"+target)
			}
			removePreviewCookie(r.Out.Header)
		},
		ModifyResponse: func(res *http.Response) error {
			if location := res.Header.Get("Location"); location != "" {
				res.Header.Set("Location", publicLocation(location, public, port))
			}
			// The page must not replace the token.
			if cookies := res.Header["Set-Cookie"]; cookies != nil {
				res.Header["Set-Cookie"] = slices.DeleteFunc(cookies, isPreviewCookie)
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if r.Context().Err() != nil {
				// The phone is gone, or the server closes the connection.
				panic(http.ErrAbortHandler)
			}
			slog.Debug("the dev server does not answer", "port", port, "err", err)
			h := w.Header()
			h.Set(previewDown, "down")
			h.Set("Cache-Control", "no-store")
			h.Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(w, downPage)
		},
	}
}

// publicLocation changes a redirect to the dev server's own address on the Mac
// into one that the phone can follow.
func publicLocation(location, public string, port int) string {
	u, err := url.Parse(location)
	if err != nil || u.Scheme != "http" || u.User != nil ||
		!strings.EqualFold(u.Hostname(), "localhost") || cmp.Or(u.Port(), "80") != strconv.Itoa(port) {
		return location
	}
	return "https://" + public + location[len("http://")+len(u.Host):]
}

func removePreviewCookie(h http.Header) {
	var kept []string
	for _, line := range h["Cookie"] {
		for part := range strings.SplitSeq(line, ";") {
			if part = strings.TrimSpace(part); part != "" && !isPreviewCookie(part) {
				kept = append(kept, part)
			}
		}
	}
	h.Del("Cookie")
	if len(kept) > 0 {
		h.Set("Cookie", strings.Join(kept, "; "))
	}
}

// isPreviewCookie takes a part of a Cookie header, or a Set-Cookie header.
func isPreviewCookie(cookie string) bool {
	name, _, _ := strings.Cut(cookie, "=")
	return strings.TrimSpace(name) == previewCookie
}

const downPage = `<!doctype html>
<html lang="en">
<meta charset="utf-8">
<meta name="viewport" content="width=device-width">
<title>No answer</title>
<style>
:root { color-scheme: light dark }
body { font: 17px system-ui; padding: 40px 24px }
h1 { font-size: 22px }
</style>
<h1>The dev server does not answer</h1>
<p>This page tries again each second.</p>
<script>
async function check() {
  try {
    const r = await fetch(location.href, { cache: "no-store" });
    if (r.headers.get("` + previewDown + `") !== "down") return location.reload();
  } catch {}
  setTimeout(check, 1000);
}
setTimeout(check, 1000);
</script>
`
