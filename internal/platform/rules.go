package platform

import (
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strings"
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
type rule struct {
	Name       string      `json:"name"`
	Match      string      `json:"match"`
	Conditions []condition `json:"conditions"`
	Effect     string      `json:"effect"`
	Observe    bool        `json:"observe"`
	Enabled    bool        `json:"enabled"`
}
type signals map[string]int

var signalKeys = []string{"ip", "session", "subject", "recent", "abuse", "score"}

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
		if !slices.Contains([]string{"boost", "step_up", "deny"}, r.Effect) || r.Match != "all" && r.Match != "any" || len(r.Conditions) < 1 || len(r.Conditions) > 6 {
			return invalid("规则需指定匹配方式、处置和 1 至 6 个条件")
		}
		for _, c := range r.Conditions {
			if !slices.Contains(signalKeys, c.Signal) || !slices.Contains([]string{"gte", "lt", "eq"}, c.Op) || c.Value < 0 || c.Value > 100000000 {
				return invalid("规则条件或阈值无效")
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
func (r rule) matches(in signals) bool {
	if !r.Enabled {
		return false
	}
	for _, c := range r.Conditions {
		v, ok := in[c.Signal]
		matched := ok && (c.Op == "gte" && v >= c.Value || c.Op == "lt" && v < c.Value || c.Op == "eq" && v == c.Value)
		if r.Match == "all" && !matched {
			return false
		}
		if r.Match == "any" && matched {
			return true
		}
	}
	return r.Match == "all"
}
func decide(p policy, in signals) riskDecision {
	d := riskDecision{Level: "normal", Rule: "baseline", Effect: "allow", Work: p.Work, Features: in, Observed: []string{}}
	score := in["score"]
	if score >= p.StepUp {
		d.Rule = "step_up"
		d.Effect = "step_up"
	} else if score >= p.Boost {
		d.Rule = "boost"
		d.Effect = "boost"
	}
	// The first enforcing custom match wins. A built-in step-up is a floor.
	for _, r := range p.Rules {
		if !r.matches(in) {
			continue
		}
		if r.Observe {
			d.Observed = append(d.Observed, r.Name)
			continue
		}
		if d.Effect != "step_up" || r.Effect != "boost" {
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
	}
	return d
}
func recordDecision(t *sql.Tx, s site, action, id string, d riskDecision) error {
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
	rows, e := a.db.read.QueryContext(r.Context(), `SELECT d.action,d.features,d.effect,coalesce(nullif(d.review,''),f.verdict,'')
 FROM decisions d LEFT JOIN flows f ON f.id=d.id
 WHERE d.site=? AND d.at>=? AND (?='' OR d.action=?) ORDER BY d.at DESC,d.rowid DESC LIMIT 10000`, id, stamp()-int64(body.Days)*86400, body.Action, body.Action)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var sample, hard, changed, normal, affected, abuse, caught int
	before, after, hits, observed := map[string]int{}, map[string]int{}, map[string]int{}, map[string]int{}
	for rows.Next() {
		var action, raw, old, label string
		if e = rows.Scan(&action, &raw, &old, &label); e != nil {
			return nil, e
		}
		if old == "hard" {
			hard++
			continue
		}
		in, e := jsonValue[signals](raw)
		if e != nil {
			return nil, e
		}
		next := decide(body.Policy.forAction(action), in)
		before[old]++
		after[next.Effect]++
		hits[next.Rule]++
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
	return object{"sample": sample, "hard": hard, "changed": changed, "normal": normal, "affected": affected, "abuse": abuse, "caught": caught, "before": before, "after": after, "hits": hits, "observed": observed}, rows.Err()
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
		return audit(t, p.Name, id, "decision.review", object{"flow": flow, "from": old, "to": body.Label})
	})
	return object{"success": true}, e
}
