package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tailscale.com/client/local"
	"tailscale.com/client/tailscale/apitype"
	"tailscale.com/tailcfg"

	"rekku/internal/pair"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestRoutesNeedTheOwner(t *testing.T) {
	const owner, other tailcfg.UserID = 1, 2
	answer := func(node *tailcfg.Node, profile *tailcfg.UserProfile) func() (*apitype.WhoIsResponse, error) {
		return func() (*apitype.WhoIsResponse, error) {
			return &apitype.WhoIsResponse{Node: node, UserProfile: profile}, nil
		}
	}
	phone := &tailcfg.Node{ComputedName: "phone"}
	for _, tt := range []struct {
		name  string
		whois func() (*apitype.WhoIsResponse, error)
		owner bool
	}{
		{"error", func() (*apitype.WhoIsResponse, error) { return nil, errors.New("no tailscaled") }, false},
		{"no node", answer(nil, &tailcfg.UserProfile{ID: owner}), false},
		{"no profile", answer(phone, nil), false},
		{"tagged node", answer(&tailcfg.Node{Tags: []string{"tag:ci"}}, &tailcfg.UserProfile{ID: owner}), false},
		{"another user", answer(phone, &tailcfg.UserProfile{ID: other}), false},
		{"owner", answer(phone, &tailcfg.UserProfile{ID: owner}), true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			store, err := pair.Open(filepath.Join(t.TempDir(), "devices.json"), time.Now)
			if err != nil {
				t.Fatal(err)
			}
			whois := roundTripFunc(func(r *http.Request) (*http.Response, error) {
				who, err := tt.whois()
				if err != nil {
					return nil, err
				}
				rec := httptest.NewRecorder()
				if err := json.NewEncoder(rec).Encode(who); err != nil {
					t.Error(err)
				}
				return rec.Result(), nil
			})
			s := &Server{store: store, owner: owner, lc: &local.Client{Transport: whois, OmitAuth: true}}
			srv := httptest.NewServer(s.routes())
			t.Cleanup(srv.Close)
			do := func(method, path, body string) *http.Response {
				t.Helper()
				req, err := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("Content-Type", "application/json")
				res, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				res.Body.Close()
				return res
			}

			code, _ := store.NewCode()
			image := do("GET", "/v1/images/"+strings.Repeat("a", 64), "")
			pairing := do("POST", "/v1/pair", `{"code":"`+code+`","deviceName":"phone"}`)
			if tt.owner {
				if image.StatusCode != http.StatusUnauthorized {
					t.Errorf("image without a device token = %d, want 401", image.StatusCode)
				}
				if pairing.StatusCode != http.StatusOK {
					t.Errorf("pair = %d, want 200", pairing.StatusCode)
				}
				return
			}
			for path, res := range map[string]*http.Response{"image": image, "pair": pairing} {
				if res.StatusCode != http.StatusForbidden || !res.Close {
					t.Errorf("%s = %d, close = %v, want 403 and the end of the connection", path, res.StatusCode, res.Close)
				}
			}
			if n := len(store.Devices()); n != 0 {
				t.Errorf("%d paired devices", n)
			}
		})
	}
}
