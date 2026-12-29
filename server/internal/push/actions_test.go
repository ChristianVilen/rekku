package push

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"rekku/internal/protocol"
)

func TestNotificationActions(t *testing.T) {
	tests := []struct {
		name         string
		kind         pushKind
		agent        protocol.Agent
		wantCategory string
		wantRequest  string
	}{
		{
			name: "claude approval",
			kind: pushWaiting,
			agent: protocol.Agent{
				Agent: "a1", Project: "rekku", Kind: protocol.KindClaude,
				Status: protocol.AgentWaiting, Reason: protocol.ReasonApproval,
				OpenRequestID: "1:req-1",
			},
			wantCategory: CategoryApproval,
			wantRequest:  "1:req-1",
		},
		{
			name: "agy approval",
			kind: pushWaiting,
			agent: protocol.Agent{
				Agent: "a2", Project: "rekku", Kind: protocol.KindAgy,
				Status: protocol.AgentWaiting, Reason: protocol.ReasonApproval,
				OpenRequestID: "1:1",
			},
			wantCategory: CategoryApprovalSimple,
			wantRequest:  "1:1",
		},
		{
			name: "question",
			kind: pushWaiting,
			agent: protocol.Agent{
				Agent: "a3", Project: "rekku", Kind: protocol.KindClaude,
				Status: protocol.AgentWaiting, Reason: protocol.ReasonQuestion,
				OpenRequestID: "1:req-q",
			},
			wantCategory: CategoryQuestion,
			wantRequest:  "1:req-q",
		},
		{
			name: "done",
			kind: pushDone,
			agent: protocol.Agent{
				Agent: "a4", Project: "rekku", Kind: protocol.KindClaude,
				Status: protocol.AgentDone,
			},
			wantCategory: CategoryDone,
			wantRequest:  "",
		},
		{
			name: "waiting approval without openRequestId",
			kind: pushWaiting,
			agent: protocol.Agent{
				Agent: "a5", Project: "rekku", Kind: protocol.KindClaude,
				Status: protocol.AgentWaiting, Reason: protocol.ReasonApproval,
			},
			wantCategory: "",
			wantRequest:  "",
		},
		{
			name: "non-request waiting reason turnFailed",
			kind: pushWaiting,
			agent: protocol.Agent{
				Agent: "a6", Project: "rekku", Kind: protocol.KindClaude,
				Status: protocol.AgentWaiting, Reason: protocol.ReasonTurnFailed,
				OpenRequestID: "1:req-ignored",
			},
			wantCategory: "",
			wantRequest:  "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := newNotification(tt.kind, tt.agent, Detail{}, time.Time{})
			if got.Category != tt.wantCategory || got.Request != tt.wantRequest {
				t.Errorf("got category=%q request=%q, want category=%q request=%q",
					got.Category, got.Request, tt.wantCategory, tt.wantRequest)
			}
		})
	}
}

func TestAutomationTargetNotificationActions(t *testing.T) {
	askClaude := automationTarget("auto:run-1:asks", protocol.AutomationRun{
		Automation: "auto-1", Run: "run-1", Name: "Nightly", Project: "rekku",
		Kind: protocol.AutomationAsks, Summary: "Run cargo test",
		Chat: &protocol.Agent{
			Agent: "chat-1", Kind: protocol.KindClaude,
			Reason: protocol.ReasonApproval, OpenRequestID: "1:req-42",
		},
	}).notification(pushWaiting, time.Time{})
	if askClaude.Category != CategoryApproval || askClaude.Request != "1:req-42" || askClaude.Agent != "chat-1" {
		t.Errorf("ask claude = %+v", askClaude)
	}

	askAgy := automationTarget("auto:run-2:asks", protocol.AutomationRun{
		Automation: "auto-2", Run: "run-2", Name: "Nightly", Project: "rekku",
		Kind: protocol.AutomationAsks, Summary: "Run command",
		Chat: &protocol.Agent{
			Agent: "chat-2", Kind: protocol.KindAgy,
			Reason: protocol.ReasonApproval, OpenRequestID: "1:1",
		},
	}).notification(pushWaiting, time.Time{})
	if askAgy.Category != CategoryApprovalSimple || askAgy.Request != "1:1" {
		t.Errorf("ask agy = %+v", askAgy)
	}

	failed := automationTarget("auto:run-3:failed", protocol.AutomationRun{
		Automation: "auto-3", Run: "run-3", Name: "Audit", Project: "rekku",
		Kind: protocol.AutomationFailed, Summary: "Failed",
		Chat: &protocol.Agent{
			Agent: "chat-3", Kind: protocol.KindClaude,
			Reason: protocol.ReasonApproval, OpenRequestID: "1:req-99",
		},
	}).notification(pushWaiting, time.Time{})
	if failed.Category != "" || failed.Request != "" {
		t.Errorf("failed automation should have no action: %+v", failed)
	}
}

func newTestAPNsClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(handler)
	t.Cleanup(ts.Close)
	c := NewClient(key, "KID", "TID", "com.example.rekku")
	c.prodHost = ts.URL
	c.sandboxHost = ts.URL
	c.httpClient = ts.Client()
	return c
}

func TestClientSendPayloadAndHeaders(t *testing.T) {
	type captured struct {
		header http.Header
		body   []byte
	}
	var got captured
	client := newTestAPNsClient(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = captured{header: r.Header.Clone(), body: body}
		w.WriteHeader(http.StatusOK)
	})

	t.Run("approval payload carries category and request at priority 10", func(t *testing.T) {
		n := newNotification(pushWaiting, protocol.Agent{
			Agent: "a1", Project: "rekku", Kind: protocol.KindClaude,
			Status: protocol.AgentWaiting, Reason: protocol.ReasonApproval,
			OpenRequestID: "1:req-1",
		}, Detail{RequestDetail: "Bash: go test ./..."}, time.Time{})
		if err := client.Send(context.Background(), "tok", false, n); err != nil {
			t.Fatal(err)
		}
		if got.header.Get("apns-priority") != "10" {
			t.Errorf("apns-priority = %q, want 10", got.header.Get("apns-priority"))
		}
		var decoded map[string]any
		if err := json.Unmarshal(got.body, &decoded); err != nil {
			t.Fatal(err)
		}
		aps, _ := decoded["aps"].(map[string]any)
		if aps["category"] != CategoryApproval {
			t.Errorf("aps.category = %v, want %q", aps["category"], CategoryApproval)
		}
		if decoded["request"] != "1:req-1" {
			t.Errorf("request = %v, want 1:req-1", decoded["request"])
		}
	})

	t.Run("passive silent done push uses priority 5 and omits request", func(t *testing.T) {
		n := newNotification(pushDone, protocol.Agent{
			Agent: "a2", Project: "rekku", Kind: protocol.KindClaude, Status: protocol.AgentDone,
		}, Detail{}, time.Time{})
		n.Silent = true
		if err := client.Send(context.Background(), "tok", false, n); err != nil {
			t.Fatal(err)
		}
		if got.header.Get("apns-priority") != "5" {
			t.Errorf("apns-priority = %q, want 5", got.header.Get("apns-priority"))
		}
		if strings.Contains(string(got.body), `"request"`) || strings.Contains(string(got.body), `"sound"`) {
			t.Errorf("unexpected fields in done payload: %s", got.body)
		}
	})

	t.Run("collapse id caps on UTF-8 rune boundary at 64 bytes", func(t *testing.T) {
		n := Notification{
			Title:      "rekku",
			Body:       "ok",
			Agent:      "a1",
			CollapseID: strings.Repeat("🔥", 30),
		}
		if err := client.Send(context.Background(), "tok", false, n); err != nil {
			t.Fatal(err)
		}
		cid := got.header.Get("apns-collapse-id")
		if len(cid) > maxCollapseIDBytes || !utf8.ValidString(cid) {
			t.Errorf("collapse-id len=%d valid=%v value=%q", len(cid), utf8.ValidString(cid), cid)
		}
	})

	t.Run("caps marshaled alert JSON at 4096 bytes with emoji", func(t *testing.T) {
		huge := strings.Repeat("🚀", 1500)
		n := Notification{
			Title:    huge,
			Subtitle: huge,
			Body:     huge,
			ThreadID: huge,
			Agent:    "a1",
		}
		if err := client.Send(context.Background(), "tok", false, n); err != nil {
			t.Fatal(err)
		}
		if len(got.body) > maxAPNsPayloadBytes {
			t.Errorf("alert JSON length = %d, want <= %d", len(got.body), maxAPNsPayloadBytes)
		}
		var decoded map[string]any
		if err := json.Unmarshal(got.body, &decoded); err != nil {
			t.Fatalf("capped alert JSON invalid: %v", err)
		}
	})
}
