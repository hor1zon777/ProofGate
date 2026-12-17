package platform

import (
	"context"
	"net/http"
	"strings"
)

// CNY millionths. Missing values are different from an explicitly free operation.
type feedbackBody struct {
	Result, Previous                      string
	Site, Operation, Event, Kind          string
	ComputeMicros, SMSMicros, OtherMicros *int64
}

func (b feedbackBody) validate() error {
	if !opRE.MatchString(b.Operation) || !opRE.MatchString(b.Event) {
		return invalid("业务反馈无效")
	}
	if b.Kind != "business" && b.Result != "" || b.Kind != "adjust" && b.Previous != "" {
		return invalid("反馈字段与事件不匹配")
	}
	switch b.Kind {
	case "cost", "adjust":
		if b.Kind == "adjust" && (!opRE.MatchString(b.Previous) || b.Event == b.Previous) {
			return invalid("冲正需要不同的前序事件编号")
		}
		for _, v := range []*int64{b.ComputeMicros, b.SMSMicros, b.OtherMicros} {
			if v == nil || *v < 0 || *v > 1_000_000_000 {
				return invalid("请提供完整的非负整数费用，每项不超过 10 亿微元")
			}
		}
	case "business", "completed", "legitimate", "abuse":
		if b.Kind == "business" && b.Result != "completed" && b.Result != "failed" && b.Result != "abandoned" && b.Result != "unknown" {
			return invalid("独立业务结果无效")
		}
		if b.ComputeMicros != nil || b.SMSMicros != nil || b.OtherMicros != nil {
			return invalid("费用需使用独立成本事件")
		}
	default:
		return invalid("业务反馈无效")
	}
	return nil
}

const minExperimentSamples = 30

func (a *App) experiments(ctx context.Context, r *http.Request, f filter) (any, error) {
	// Apply the same role-scoped filter as other reports, before joining
	// optional downstream data. A rejected decision has no flow.
	f.where = strings.Replace(f.where, "created", "at", 1)
	if window := r.URL.Query().Get("window"); window != "" && window != "live" {
		return nil, invalid("未知观察窗口")
	}
	split := r.URL.Query().Get("split")
	if split != "" && split != "version" && split != "rollout" {
		return nil, invalid("未知实验分组")
	}
	stmt, args := reportQuery(f, split)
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
		rate("costCoverage", n("costSamples"), n("issued"), 1)
		rate("allTimeoutRate", n("timeouts"), n("issued"), minExperimentSamples)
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
	return object{"items": items, "window": "live", "includesHard": true, "minimum": minExperimentSamples, "truncated": truncated, "from": f.since, "to": f.now}, nil
}
