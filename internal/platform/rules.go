package platform

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const decisionSchema = `CREATE TABLE IF NOT EXISTS decisions(
 id TEXT PRIMARY KEY,at INTEGER NOT NULL,site TEXT NOT NULL REFERENCES sites(id),action TEXT NOT NULL,
 version INTEGER NOT NULL,features TEXT NOT NULL,effect TEXT NOT NULL,rule TEXT NOT NULL,
 observations TEXT NOT NULL,review TEXT NOT NULL DEFAULT '', reviewer TEXT NOT NULL DEFAULT '',
 reviewed INTEGER NOT NULL DEFAULT 0);
 CREATE INDEX IF NOT EXISTS decisions_window ON decisions(site,at DESC);
 CREATE INDEX IF NOT EXISTS decisions_ttl ON decisions(at);`

type condition struct {
	Signal string `json:"signal"`
	Op     string `json:"op"`
	Value  int    `json:"value"`
}
type group struct {
	Match      string      `json:"match"`
	Conditions []condition `json:"conditions"`
	Groups     []group     `json:"groups,omitempty"`
}
type rule struct {
	Groups     []group     `json:"groups,omitempty"`
	Starts     int64       `json:"starts,omitempty"`
	Expires    int64       `json:"expires,omitempty"`
	From       string      `json:"from,omitempty"`
	Until      string      `json:"until,omitempty"`
	Name       string      `json:"name"`
	Match      string      `json:"match"`
	Conditions []condition `json:"conditions"`
	Effect     string      `json:"effect"`
	Observe    bool        `json:"observe"`
	Enabled    bool        `json:"enabled"`
}
type signals map[string]int

var signalKeys = []string{"ip", "session", "subject", "recent", "abuse", "score", "cost", "legitimate", "frequency"}

func (p policy) forAction(action string) policy {
	if v, exists := p.Overrides[action]; exists {
		return v
	}
	return p
}
func (p policy) checkRules() error {
	if len(p.Rules) > 16 || len(p.Overrides) > 20 {
		return invalid("每个范围最多 16 条规则和 20 个动作")
	}
	names := map[string]bool{}
	for _, r := range p.Rules {
		if strings.TrimSpace(r.Name) != r.Name || r.Name == "" || utf8.RuneCountInString(r.Name) > 30 || names[r.Name] || strings.ContainsAny(r.Name, "\n\r\t") {
			return invalid("规则名称需唯一，长度为 1 至 30 个字符")
		}
		names[r.Name] = true
		if !slices.Contains([]string{"boost", "step_up", "deny"}, r.Effect) || !r.root().valid(1) {
			return invalid("每组需有 1–6 个条件或子组，最多嵌套三层，请检查信号与阈值")
		}
		if r.Starts < 0 || r.Expires < 0 || r.Expires != 0 && r.Expires <= r.Starts || r.Starts > 253402300799 || r.Expires > 253402300799 {
			return invalid("规则失效时间须晚于生效时间")
		}
		if r.From != "" || r.Until != "" {
			for _, clock := range []string{r.From, r.Until} {
				if _, err := time.Parse("15:04", clock); err != nil || len(clock) != 5 || r.From == r.Until {
					return invalid("请填写一对不同的 UTC 时刻")
				}
			}
		}
	}
	for k, v := range p.Overrides {
		if !actionRE.MatchString(k) || len(v.Overrides) > 0 {
			return invalid("独立动作策略不能嵌套")
		}
		if e := v.validate(); e != nil {
			return e
		}
	}
	return nil
}
func (r rule) root() group { return group{r.Match, r.Conditions, r.Groups} }
func (g group) valid(depth int) bool {
	n := len(g.Conditions) + len(g.Groups)
	if depth > 3 || n < 1 || n > 6 || g.Match != "all" && g.Match != "any" {
		return false
	}
	for _, c := range g.Conditions {
		if !slices.Contains(signalKeys, c.Signal) || !slices.Contains([]string{"gte", "lt", "eq", "unknown"}, c.Op) || c.Value < 0 || c.Value > 100000000 {
			return false
		}
	}
	for _, child := range g.Groups {
		if !child.valid(depth + 1) {
			return false
		}
	}
	return true
}
func (g group) matches(in signals) bool {
	anyMatch := g.Match == "any"
	for _, c := range g.Conditions {
		v, ok := in[c.Signal]
		hit := !ok && c.Op == "unknown" || ok && (c.Op == "gte" && v >= c.Value || c.Op == "lt" && v < c.Value || c.Op == "eq" && v == c.Value)
		if hit == anyMatch {
			return hit
		}
	}
	for _, child := range g.Groups {
		if child.matches(in) == anyMatch {
			return anyMatch
		}
	}
	return !anyMatch
}
func (r rule) matches(in signals, at int64) bool {
	if !r.Enabled || at < r.Starts || r.Expires != 0 && at >= r.Expires {
		return false
	}
	if r.From != "" {
		clock := time.Unix(at, 0).UTC().Format("15:04")
		if r.From < r.Until && (clock < r.From || clock >= r.Until) || r.From > r.Until && clock < r.From && clock >= r.Until {
			return false
		}
	}
	return r.root().matches(in)
}
func decide(p policy, in signals) riskDecision { return decideAt(p, in, stamp()) }
func decideAt(p policy, in signals, at int64) riskDecision {
	d := riskDecision{Level: "normal", Rule: "baseline", Effect: "allow", Work: p.Work, Features: in, Observed: []string{}}
	score := in["score"]
	if score >= 100 {
		d.Rule = "extreme"
		d.Effect = "deny"
	} else if score >= p.StepUp {
		d.Rule = "step_up"
		d.Effect = "step_up"
	} else if score >= p.Boost {
		d.Rule = "boost"
		d.Effect = "boost"
	}
	// The first enforcing custom match wins. A built-in step-up is a floor.
	for _, r := range p.Rules {
		if !r.matches(in, at) {
			continue
		}
		if r.Observe {
			d.Observed = append(d.Observed, r.Name)
			continue
		}
		if d.Effect != "deny" && (d.Effect != "step_up" || r.Effect != "boost") {
			d.Rule = "custom/" + r.Name
			d.Effect = r.Effect
		}
		break
	}
	if d.Effect != "allow" && in["group"] >= p.Rollout {
		d.Observed = append(d.Observed, d.Rule)
		d.Rule = "observe"
		d.Effect = "allow"
	}
	switch d.Effect {
	case "deny":
		d.Level = "blocked"
		d.Reject = denied
	case "step_up":
		d.Level = "high"
		d.Reject = problem(403, "step_up_required", "请通过业务端追加身份验证")
	case "boost":
		d.Level = "elevated"
		d.Work = min(2500, p.Work*2)
	case "allow":
		if score >= 20 {
			d.Level = "low"
		} else {
			d.Work = max(100, p.Work*3/4)
		}
	}
	return d
}
func recordDecision(t *sql.Tx, s site, action, id string, d riskDecision) error {
	if d.Features != nil {
		d.Features["rollout"] = s.Policy.forAction(action).Rollout
	}
	if d.Features == nil {
		d.Effect = "hard"
		d.Features = signals{}
		d.Observed = []string{}
	}
	_, e := t.Exec(`INSERT INTO decisions(id,at,site,action,version,features,effect,rule,observations)
 VALUES(?,?,?,?,?,?,?,?,?)`, id, stamp(), s.ID, action, s.Version, asJSON(d.Features), d.Effect, d.Rule, asJSON(d.Observed))
	return e
}
func (a *App) simulate(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
	id := r.PathValue("id")
	if !p.edit(id) {
		return nil, denied
	}
	var body struct {
		Action string
		Days   int
		Policy policy
	}
	if err := decode(r, &body); err != nil {
		return nil, err
	}
	s, e := loadSite(a.db.read, id)
	if e != nil {
		return nil, e
	}
	if body.Days < 1 || body.Days > 30 || body.Action != "" && !slices.Contains(s.Actions, body.Action) {
		return nil, invalid("模拟范围无效")
	}
	s.Policy = body.Policy
	if e = s.validate(); e != nil {
		return nil, e
	}
	return a.replay(r.Context(), s, body.Days, body.Action)
}

func (a *App) replay(ctx context.Context, s site, days int, scope string) (object, error) {
	rows, e := a.db.read.QueryContext(ctx, `SELECT d.at,d.action,d.features,d.effect,coalesce(nullif(d.review,''),f.verdict,'')
 FROM decisions d LEFT JOIN flows f ON f.id=d.id
 WHERE d.site=? AND d.at>=? AND (?='' OR d.action=?) ORDER BY d.at DESC,d.rowid DESC LIMIT 10000`, s.ID, stamp()-int64(days)*86400, scope, scope)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var sample, hard, changed, normal, affected, abuse, caught int
	before, after, hits, observed := map[string]int{}, map[string]int{}, map[string]int{}, map[string]int{}
	for rows.Next() {
		var action, raw, old, label string
		var at int64
		if e = rows.Scan(&at, &action, &raw, &old, &label); e != nil {
			return nil, e
		}
		if !slices.Contains(s.Actions, action) {
			continue
		}
		if old == "hard" {
			hard++
			continue
		}
		in, e := jsonValue[signals](raw)
		if e != nil {
			return nil, e
		}
		candidate := s.Policy.forAction(action)
		scoreRisk(candidate, in)
		next := decideAt(candidate, in, at)
		before[old]++
		after[next.Effect]++
		if next.Rule != "observe" {
			hits[next.Rule]++
		}
		sample++
		for _, name := range next.Observed {
			observed[name]++
		}
		if old != next.Effect {
			changed++
		}
		stopped := next.Effect == "deny" || next.Effect == "step_up"
		if label == "legitimate" {
			normal++
			if stopped {
				affected++
			}
		}
		if label == "abuse" {
			abuse++
			if stopped {
				caught++
			}
		}
	}
	return object{"rejected": after["deny"] + after["step_up"], "reviewed": normal + abuse, "unsimulated": []string{"硬配额与封禁", "流量变化", "计算耗时和用户行为", "业务费用"}, "sample": sample, "hard": hard, "changed": changed, "normal": normal, "affected": affected, "abuse": abuse, "caught": caught, "before": before, "after": after, "hits": hits, "observed": observed}, rows.Err()
}
func (a *App) decisions(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
	id := r.PathValue("id")
	if !p.can(id) {
		return nil, denied
	}
	q := r.URL.Query()
	rows, e := a.db.read.QueryContext(r.Context(), `SELECT d.id,d.at,d.action,d.version,d.effect,d.rule,d.observations,d.features,d.review,d.reviewer,
 coalesce(f.verdict,'') AS verdict FROM decisions d LEFT JOIN flows f ON f.id=d.id
 WHERE d.site=? AND (?='' OR d.action=?) AND (?='' OR d.id=?) AND (?='' OR d.effect=?)
 ORDER BY d.at DESC,d.rowid DESC LIMIT 100`, id, q.Get("action"), q.Get("action"), q.Get("flow"), q.Get("flow"), q.Get("effect"), q.Get("effect"))
	if e != nil {
		return nil, e
	}
	return rowJSON(rows)
}
func (a *App) review(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
	id := r.PathValue("id")
	flow := r.PathValue("flow")
	if !p.edit(id) {
		return nil, denied
	}
	var body struct{ Label, Previous string }
	if e := decode(r, &body); e != nil {
		return nil, e
	}
	if body.Label != "legitimate" && body.Label != "abuse" && body.Label != "" {
		return nil, invalid("复核结果无效")
	}
	e := a.db.tx(r.Context(), func(t *sql.Tx) error {
		var old string
		e := t.QueryRow("SELECT review FROM decisions WHERE site=? AND id=?", id, flow).Scan(&old)
		if errors.Is(e, sql.ErrNoRows) {
			return notFound
		}
		if e != nil {
			return e
		}
		if old != body.Previous {
			return problem(409, "review_changed", "复核记录已更新，请刷新后再试")
		}
		if _, e = t.Exec("UPDATE decisions SET review=?,reviewer=?,reviewed=? WHERE id=? AND site=?", body.Label, p.Name, stamp(), flow, id); e != nil {
			return e
		}
		return a.audit(t, p.Name, id, "decision.review", object{"flow": flow, "from": old, "to": body.Label})
	})
	return object{"success": true}, e
}
