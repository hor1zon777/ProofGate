package platform

import (
	"context"
	"database/sql"
	"net/http"
	"strings"
)

// CNY millionths. Missing values are different from an explicitly free operation.
type feedbackBody struct {
	Site, Operation, Event, Kind          string
	ComputeMicros, SMSMicros, OtherMicros *int64
}

func (b feedbackBody) validate() error {
	if !opRE.MatchString(b.Operation) || !opRE.MatchString(b.Event) {
		return invalid("业务反馈无效")
	}
	switch b.Kind {
	case "cost":
		for _, v := range []*int64{b.ComputeMicros, b.SMSMicros, b.OtherMicros} {
			if v == nil || *v < 0 || *v > 1_000_000_000 {
				return invalid("请提供完整的非负整数费用，每项不超过 10 亿微元")
			}
		}
	case "completed", "legitimate", "abuse":
		if b.ComputeMicros != nil || b.SMSMicros != nil || b.OtherMicros != nil {
			return invalid("费用需使用独立成本事件")
		}
	default:
		return invalid("业务反馈无效")
	}
	return nil
}

// Cost accounting includes issued challenges that never reached verification.
// It cannot update the ticket, business completion or review verdict.
func (b feedbackBody) cost(t *sql.Tx) error {
	var flow string
	if e := t.QueryRow("SELECT id FROM flows WHERE site=? AND operation=?", b.Site, b.Operation).Scan(&flow); e != nil {
		if e == sql.ErrNoRows {
			return notFound
		}
		return e
	}
	res, e := t.Exec("INSERT INTO feedback VALUES(?,?,?,?,?) ON CONFLICT DO NOTHING", b.Site, b.Event, b.Operation, b.Kind, stamp())
	if e != nil {
		return e
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var exact bool
		if e = t.QueryRow(`SELECT EXISTS(SELECT 1 FROM feedback f JOIN business_costs c ON c.flow=?
   WHERE f.site=? AND f.event=? AND f.operation=? AND f.kind='cost' AND c.compute=? AND c.sms=? AND c.other=?)`,
			flow, b.Site, b.Event, b.Operation, *b.ComputeMicros, *b.SMSMicros, *b.OtherMicros).Scan(&exact); e != nil {
			return e
		}
		if !exact {
			return problem(409, "duplicate_feedback", "费用事件与已入账记录不一致")
		}
		return nil
	}
	_, e = t.Exec("INSERT INTO business_costs VALUES(?,?,?,?)", flow, *b.ComputeMicros, *b.SMSMicros, *b.OtherMicros)
	return e
}

const minExperimentSamples = 30

func (a *App) experiments(ctx context.Context, r *http.Request, f filter) (any, error) {
	// Apply the same role-scoped filter as other reports, before joining
	// optional downstream data. A rejected decision has no flow.
	f.where = strings.Replace(f.where, "created", "at", 1)
	split := r.URL.Query().Get("split")
	if split != "" && split != "version" && split != "rollout" {
		return nil, invalid("未知实验分组")
	}
	stmt := `WITH samples AS (
 SELECT d.site,d.action,d.version,d.effect,d.at,
 CASE WHEN ?='version' THEN 'all'
      WHEN json_extract(d.features,'$.rollout') BETWEEN 1 AND 99 AND json_extract(d.features,'$.group') IS NOT NULL THEN
       CASE WHEN json_extract(d.features,'$.group')<json_extract(d.features,'$.rollout') THEN 'treatment' ELSE 'control' END
      ELSE 'unassigned' END arm,
 coalesce(nullif(d.review,''),f.verdict,'') label, f.id flow,f.completed,f.verified,o.outcome,
 c.compute,c.sms,c.other
 FROM (SELECT * FROM decisions WHERE ` + f.where + `) d
 LEFT JOIN flows f ON f.id=d.id LEFT JOIN outcomes o ON o.flow=d.id LEFT JOIN business_costs c ON c.flow=d.id
 )
 SELECT site,action,version,arm,min(at) AS first,max(at) AS last,count(*) sample,count(flow) issued,count(verified) verified,count(completed) completed,
 count(*) FILTER(WHERE label IN ('legitimate','abuse')) reviewed,
 count(*) FILTER(WHERE label='legitimate') normal,
 count(flow) FILTER(WHERE label='legitimate') normalIssued,
 count(completed) FILTER(WHERE label='legitimate') normalCompleted,
 count(*) FILTER(WHERE label='legitimate' AND outcome='timeout') normalTimeout,
 count(*) FILTER(WHERE label='legitimate' AND effect IN ('hard','deny')) falseReject,
 count(*) FILTER(WHERE label='legitimate' AND effect='step_up') normalStepUp,
 count(*) FILTER(WHERE label='abuse') abuse,
 count(*) FILTER(WHERE label='abuse' AND effect IN ('hard','deny','step_up')) intercepted,
 count(compute) costSamples,sum(compute) computeMicros,sum(sms) smsMicros,sum(other) otherMicros
 FROM samples GROUP BY site,action,version,arm ORDER BY site,action,version DESC,arm LIMIT 501`
	if split == "" {
		split = "version"
	}
	args := append([]any{split}, f.args...)
	rows, e := a.db.read.QueryContext(ctx, stmt, args...)
	if e != nil {
		return nil, e
	}
	items, e := rowJSON(rows)
	if e != nil {
		return nil, e
	}
	truncated := len(items) > 500
	if truncated {
		items = items[:500]
	}
	for _, row := range items {
		n := func(key string) int64 { v, _ := row[key].(int64); return v }
		rate := func(key string, num, den, min int64) {
			row[key] = nil
			if den >= min {
				row[key] = float64(num) / float64(den)
			}
		}
		rate("coverage", n("reviewed"), n("sample"), 1)
		rate("abuseRate", n("abuse"), n("reviewed"), minExperimentSamples)
		rate("completionRate", n("normalCompleted"), n("normal"), minExperimentSamples)
		rate("falseRejectRate", n("falseReject"), n("normal"), minExperimentSamples)
		rate("timeoutRate", n("normalTimeout"), n("normalIssued"), minExperimentSamples)
		row["insufficient"] = n("reviewed") < minExperimentSamples || n("normal") < minExperimentSamples
		row["computePerThousand"], row["smsPerThousand"], row["costPerValidRegistration"] = nil, nil, nil
		// Only issued operations can incur PoW or downstream SMS fees.
		// Normalize their reported cost by all decisions, including rejections.
		if n("costSamples") == n("issued") && n("issued") >= minExperimentSamples {
			row["computePerThousand"] = float64(n("computeMicros")) / 1000 / float64(n("sample"))
			row["smsPerThousand"] = float64(n("smsMicros")) / 1000 / float64(n("sample"))
			if row["action"] == "register" && n("normalCompleted") >= minExperimentSamples {
				row["costPerValidRegistration"] = (float64(n("computeMicros")) + float64(n("smsMicros")) + float64(n("otherMicros"))) / 1e6 / float64(n("normalCompleted"))
			}
		}
	}
	return object{"items": items, "minimum": minExperimentSamples, "truncated": truncated, "from": f.since, "to": f.now}, nil
}
