package api

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"rekku/internal/pair"
)

// requestInfo collects what the inner handlers learn about a request, for
// the log line that logRequests writes at the end.
type requestInfo struct {
	node   string
	device string
}

type (
	infoKey   struct{}
	deviceKey struct{}
)

func infoFrom(ctx context.Context) *requestInfo {
	if info, ok := ctx.Value(infoKey{}).(*requestInfo); ok {
		return info
	}
	return &requestInfo{}
}

// DeviceFrom returns the device that authenticated the request. It is there
// in each handler behind the device check.
func DeviceFrom(ctx context.Context) (pair.Device, bool) {
	d, ok := ctx.Value(deviceKey{}).(pair.Device)
	return d, ok
}

// logRequests writes one log line per request. It never logs a token or a
// pairing code, so it logs the path without the query.
func (s *Server) logRequests(level slog.Level, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		info := &requestInfo{}
		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r.WithContext(context.WithValue(r.Context(), infoKey{}, info)))
		if rec.status == 0 {
			rec.status = http.StatusOK
		}
		attrs := []any{"method", r.Method, "path", r.URL.Path, "status", rec.status, "node", info.node}
		if info.device != "" {
			attrs = append(attrs, "device", info.device)
		}
		attrs = append(attrs, "duration", time.Since(start).Round(time.Millisecond))
		slog.Log(r.Context(), level, "request", attrs...)
	})
}

// requireOwner answers 403 unless the caller's Tailscale user is the owner.
func (s *Server) requireOwner(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		info := infoFrom(r.Context())
		who, err := s.lc.WhoIs(r.Context(), r.RemoteAddr)
		if err != nil || who.Node == nil || who.UserProfile == nil {
			info.node = r.RemoteAddr
			if err != nil {
				slog.Warn("whois failed", "remote", r.RemoteAddr, "err", err)
			}
			refuse(w)
			return
		}
		info.node = who.Node.ComputedName
		if who.Node.IsTagged() || who.UserProfile.ID != s.owner {
			refuse(w)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// refuse answers 403 and closes the connection, so that a stranger cannot keep
// connections open.
func refuse(w http.ResponseWriter) {
	w.Header().Set("Connection", "close")
	http.Error(w, "forbidden", http.StatusForbidden)
}

// requireDevice answers 401 unless the request has the token of a paired
// device. The handler gets the device from DeviceFrom.
func (s *Server) requireDevice(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token, ok := bearerToken(r)
		var d pair.Device
		if ok {
			d, ok = s.store.Authenticate(token)
		}
		if !ok {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		infoFrom(r.Context()).device = d.ID
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), deviceKey{}, d)))
	})
}

func bearerToken(r *http.Request) (string, bool) {
	scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" {
		return "", false
	}
	return token, true
}

// statusRecorder keeps the status code for the log line.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController and the WebSocket library reach the
// http.Hijacker of the original writer.
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }
