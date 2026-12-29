package push

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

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
			got := newNotification(tt.kind, tt.agent, PushDetail{}, time.Time{})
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

func TestAPNsPayloadMarshaling(t *testing.T) {
	withAction, err := json.Marshal(apnsPayload{
		APS: apnsAPS{
			Alert:             apnsAlert{Title: "rekku", Body: "Run tests"},
			Sound:             "default",
			Category:          CategoryApproval,
			InterruptionLevel: "active",
		},
		Agent:   "a1",
		Request: "1:req-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(withAction, &decoded); err != nil {
		t.Fatal(err)
	}
	aps, _ := decoded["aps"].(map[string]any)
	if aps["category"] != CategoryApproval {
		t.Errorf("aps.category = %v, want %q", aps["category"], CategoryApproval)
	}
	if decoded["request"] != "1:req-1" {
		t.Errorf("request = %v, want %q", decoded["request"], "1:req-1")
	}

	withoutAction, err := json.Marshal(apnsPayload{
		APS: apnsAPS{
			Alert:             apnsAlert{Title: "rekku", Body: "The last turn failed"},
			Sound:             "default",
			InterruptionLevel: "active",
		},
		Agent: "a2",
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(withoutAction), `"category"`) || strings.Contains(string(withoutAction), `"request"`) {
		t.Errorf("expected category and request to be omitted: %s", withoutAction)
	}
}
