package chasm

import (
	"cmp"
	"time"

	"rekku/internal/protocol"
)

// harnessUsage is an entry of usage in the Daemon row. Chasm also has the
// account there. It is private, so this type must not have it.
type harnessUsage struct {
	Harness string `json:"harness"`
	Usage   struct {
		AtMs    int64 `json:"at_ms"`
		Windows []struct {
			Span       variant `json:"span"`
			UsedPct    *int    `json:"used_pct"`
			ResetsAtMs int64   `json:"resets_at_ms"`
			Group      string  `json:"group"`
		} `json:"windows"`
	} `json:"usage"`
}

var usageSpans = map[string]struct {
	span   protocol.UsageSpan
	length time.Duration
}{
	"FiveHours": {protocol.SpanFiveHours, 5 * time.Hour},
	"SevenDays": {protocol.SpanSevenDays, 7 * 24 * time.Hour},
}

// usagePlans returns the usage for the phone, without what it cannot show.
func usagePlans(list []harnessUsage, log *onceLog) []protocol.UsagePlan {
	plans := []protocol.UsagePlan{}
	for _, h := range list {
		kind, known := harnessKinds[h.Harness]
		if !known {
			continue
		}
		if h.Usage.AtMs <= 0 {
			log.skip("usage", h.Harness)
			continue
		}
		plan := protocol.UsagePlan{Kind: kind, At: seconds(h.Usage.AtMs), Windows: []protocol.UsageWindow{}}
		for _, w := range h.Usage.Windows {
			s, known := usageSpans[w.Span.name]
			if !known || w.UsedPct == nil {
				log.skip("usage window", w.Span.name)
				continue
			}
			ends := cmp.Or(max(w.ResetsAtMs, 0), h.Usage.AtMs+s.length.Milliseconds())
			plan.Windows = append(plan.Windows, protocol.UsageWindow{
				Span: s.span, Used: *w.UsedPct, Ends: seconds(ends), Group: w.Group,
			})
		}
		plans = append(plans, plan)
	}
	return plans
}
