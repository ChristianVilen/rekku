package chasm

// The JSON in this file is written by hand from Chasm's Rust types, because
// the fake agents report no usage.

import (
	"reflect"
	"strings"
	"testing"

	"rekku/internal/protocol"
)

func daemonRow(usage ...string) string {
	return `{"Daemon":{"phase":{"Ready":{}},"usage":[` + strings.Join(usage, ",") + `]}}`
}

func planUsage(harness, windows string) string {
	return `{"harness":"` + harness + `","usage":{"at_ms":1800000000500,"windows":[` + windows + `]},"account":{"email":"private@example.com","plan":"Max"}}`
}

func TestUsage(t *testing.T) {
	const fiveHours = `{"span":"FiveHours","used_pct":42,"resets_at_ms":1800003600000}`
	plan := func(kind protocol.AgentKind, windows ...protocol.UsageWindow) protocol.UsagePlan {
		return protocol.UsagePlan{Kind: kind, At: 1800000000, Windows: windows}
	}
	window := protocol.UsageWindow{Span: "fiveHours", Used: 42, Ends: 1800003600}
	for _, tt := range []struct {
		name  string
		usage []string
		want  []protocol.UsagePlan
	}{
		{"none", nil, []protocol.UsagePlan{}},
		{
			"both kinds",
			[]string{
				planUsage("Claude", fiveHours+`,{"span":"SevenDays","used_pct":104,"resets_at_ms":1800500000000}`),
				planUsage("Agy", `{"span":"FiveHours","used_pct":0,"resets_at_ms":1800003600000,"group":"Gemini Models"}`),
			},
			[]protocol.UsagePlan{
				plan("claude", window, protocol.UsageWindow{Span: "sevenDays", Used: 104, Ends: 1800500000}),
				plan("agy", protocol.UsageWindow{Span: "fiveHours", Ends: 1800003600, Group: "Gemini Models"}),
			},
		},
		{
			"no end", []string{planUsage("Claude", `{"span":"FiveHours","used_pct":1},{"span":"SevenDays","used_pct":2,"resets_at_ms":null}`)},
			[]protocol.UsagePlan{plan("claude",
				protocol.UsageWindow{Span: "fiveHours", Used: 1, Ends: 1800000000 + 5*3600},
				protocol.UsageWindow{Span: "sevenDays", Used: 2, Ends: 1800000000 + 7*86400})},
		},
		{"another harness", []string{planUsage("Codex", fiveHours), planUsage("Claude", fiveHours)}, []protocol.UsagePlan{plan("claude", window)}},
		{
			"unreadable parts",
			[]string{`17`, `{"harness":"Claude"}`, `{"harness":{"New":{}},"usage":3}`, planUsage("Claude", `5,{"span":"OneMonth","used_pct":1},{"span":"SevenDays"},`+fiveHours)},
			[]protocol.UsagePlan{plan("claude", window)},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := indexOf(t, daemonRow(tt.usage...)).usage; !reflect.DeepEqual(got, tt.want) {
				t.Errorf("usage = %+v\nwant %+v", got, tt.want)
			}
		})
	}
}

func TestUsageChanges(t *testing.T) {
	x := indexOf(t)
	report := planUsage("Claude", `{"span":"FiveHours","used_pct":42}`)
	upsert := func(row string) bool {
		return x.apply(parse(t, `{"Delta":{"ops":[`+upsertRow(row)+`]}}`))
	}
	if !upsert(daemonRow(report)) || len(x.usage) != 1 {
		t.Errorf("the first report is no change: %+v", x.usage)
	}
	if upsert(daemonRow(report)) {
		t.Error("the same report is a change")
	}
	if upsert(`{"Daemon":{}}`) || len(x.usage) != 1 {
		t.Errorf("an unreadable row changed the usage: %+v", x.usage)
	}
	if !upsert(daemonRow()) || len(x.usage) != 0 {
		t.Errorf("the usage is still there: %+v", x.usage)
	}
}

func TestClientPublishesUsage(t *testing.T) {
	log := captureLog(t)
	ct := newClientTest(t, nil)
	ct.start()
	ct.connected()
	last := func() (int, []protocol.UsagePlan) {
		ct.mu.Lock()
		defer ct.mu.Unlock()
		if len(ct.usage) == 0 {
			return 0, nil
		}
		return len(ct.usage), ct.usage[len(ct.usage)-1]
	}
	ct.eventually("the first usage", func() bool { n, plans := last(); return n == 1 && plans != nil })
	report := func(used string) string {
		return indexDelta(upsertRow(daemonRow(planUsage("Claude", `{"span":"FiveHours","used_pct":`+used+`},{"span":"Invented","used_pct":1}`))))
	}
	ct.say(report("42"), report("42"), report("43"))
	ct.eventually("the last report", func() bool { _, plans := last(); return len(plans) == 1 && plans[0].Windows[0].Used == 43 })
	if n, _ := last(); n != 3 {
		t.Errorf("the phone got the usage %d times, want 3", n)
	}
	ct.stop()
	if !strings.Contains(log.String(), "usage") || strings.Contains(log.String(), "private") {
		t.Errorf("log = %s", log)
	}
}
