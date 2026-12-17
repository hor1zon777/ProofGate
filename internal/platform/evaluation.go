package platform

import (
	"context"
	"database/sql"
	"maps"
	"net/http"
	"reflect"
	"slices"
)

func businessTemplates() map[string]policy {
	result := map[string]policy{}
	add := func(action string, work, session, subject, cooldown, cost int) {
		p := standard()
		p.Work, p.PerSession, p.PerSubject, p.Cooldown, p.Cost = work, session, subject, cooldown, &cost
		result[action] = p
	}
	add("login", 450, 10, 8, 0, 5)
	add("register", 650, 5, 4, 10, 10)
	add("sms", 800, 3, 2, 60, 25)
	add("email", 550, 5, 3, 30, 15)
	add("download", 300, 20, 20, 0, 8)
	add("comment", 350, 12, 8, 2, 3)
	add("api", 250, 40, 40, 0, 0)
	return result
}

// Use only signals available at issue time. A missing feature stays absent,
// which lets a rule distinguish an unknown signal from a measured zero.
func scoreRisk(p policy, in signals) {
	delete(in, "cost")
	if p.Cost != nil {
		in["cost"] = *p.Cost
	}
	in["frequency"] = max(in["ip"], in["session"], in["subject"])
	in["historyPoints"] = min(in["recent"]*10+in["abuse"]*15, 60)
	if in["abuse"] == 0 {
		in["historyPoints"] -= min(in["legitimate"]*2, 6)
	}
	in["score"] = min(100, max(0, in["frequency"]+in["cost"]+in["historyPoints"]))
}

const evaluationSchema = `
CREATE INDEX IF NOT EXISTS decisions_version ON decisions(site,version,action,at DESC);
CREATE INDEX IF NOT EXISTS launches_decisions ON decisions(site,version,at DESC);
CREATE TABLE IF NOT EXISTS launches(site TEXT,version INTEGER, previous TEXT,guarded INTEGER,forecast TEXT,PRIMARY KEY(site,version));
`

type rollbackGuard struct {
	Minimum        int `json:"minimum"`
	CompletionDrop int `json:"completionDrop"`
	TimeoutRise    int `json:"timeoutRise"`
}

func (g rollbackGuard) valid(rollout int) bool {
	return rollout > 0 && rollout < 100 && g.Minimum >= 5 && g.Minimum <= 10000 && g.CompletionDrop >= 0 && g.CompletionDrop <= 100 && g.TimeoutRise >= 0 && g.TimeoutRise <= 100 && g.CompletionDrop+g.TimeoutRise > 0
}

type results struct {
	Version       int   `json:"version"`
	First         int64 `json:"first"`
	Last          int64 `json:"last"`
	NormalIssued  int   `json:"normalIssued"`
	NormalTimeout int   `json:"normalTimeout"`
	Pending       int   `json:"pending"`
	Alternative   int   `json:"alternative"`
	AllCompleted  int   `json:"allCompleted"`
	CostSamples   int   `json:"costSamples"`
	Sample        int   `json:"sample"`
	Reviewed      int   `json:"reviewed"`
	Normal        int   `json:"normal"`
	Completed     int   `json:"completed"`
	Issued        int   `json:"issued"`
	Timeout       int   `json:"timeout"`
	Rejected      int   `json:"rejected"`
}

func (g rollbackGuard) trigger(old, now results) string {
	exceeds := func(limit, x, n, y, m int) bool {
		return limit > 0 && n >= g.Minimum && m >= g.Minimum && 100*(int64(x)*int64(m)-int64(y)*int64(n)) >= int64(limit)*int64(n)*int64(m)
	}
	if exceeds(g.CompletionDrop, old.Completed, old.Normal, now.Completed, now.Normal) {
		return "completion_drop"
	}
	if exceeds(g.TimeoutRise, now.Timeout, now.Issued, old.Timeout, old.Issued) {
		return "timeout_rise"
	}
	return ""
}

// Compare the same session buckets in both versions. Use a common maturity
// horizon so that still-valid challenges and tickets do not count as failures.
func (a *App) results(ctx context.Context, id, action string, version, rollout int, since, cutoff int64) (results, error) {
	r := results{Version: version}
	e := a.db.read.QueryRowContext(ctx, `WITH cohort AS (
 SELECT d.id,d.effect,d.review,d.at FROM decisions d WHERE site=? AND version=? AND action=? AND at<=? AND at>=?
 AND effect!='hard' AND json_extract(features,'$.group')<? ORDER BY at DESC,rowid DESC LIMIT 10000
 ), classified AS (
 SELECT coalesce(nullif(d.review,''),f.verdict,'') label,d.effect,coalesce(f.completed,case when b.result='completed' then b.at end) completed,f.id AS flow,o.outcome,d.at,b.result,c.compute
 FROM cohort d LEFT JOIN flows f ON d.id=f.id LEFT JOIN outcomes o ON o.flow=d.id LEFT JOIN business_results b ON b.flow=d.id LEFT JOIN business_costs c ON c.flow=d.id)
 SELECT count(*),count(*) FILTER (WHERE label IN ('legitimate','abuse')),
 count(*) FILTER (WHERE label='legitimate'),count(completed) FILTER (WHERE label='legitimate'),
 count(flow),count(*) FILTER (WHERE outcome='timeout'),count(*) FILTER (WHERE effect IN ('deny','step_up')) ,coalesce(min(at),0),coalesce(max(at),0),count(flow) FILTER(WHERE label='legitimate'),count(*) FILTER(WHERE label='legitimate' AND outcome='timeout'),
 count(flow) FILTER(WHERE completed IS NULL AND coalesce(result,'unknown')='unknown'),count(*) FILTER(WHERE result='completed'),count(completed),count(compute)
 FROM classified`, id, version, action, cutoff, since, rollout).
		Scan(&r.Sample, &r.Reviewed, &r.Normal, &r.Completed, &r.Issued, &r.Timeout, &r.Rejected, &r.First, &r.Last, &r.NormalIssued, &r.NormalTimeout, &r.Pending, &r.Alternative, &r.AllCompleted, &r.CostSamples)
	return r, e
}

type comparison struct {
	Since   int64          `json:"since"`
	Cutoff  int64          `json:"cutoff"`
	Guard   *rollbackGuard `json:"guard,omitempty"`
	Action  string         `json:"action"`
	Rollout int            `json:"rollout"`
	Before  results        `json:"before"`
	After   results        `json:"after"`
	Reason  string         `json:"reason"`
}

// A change to another action must not arm a rollback for this action.
func guardedChange(next, previous policy, action string) bool {
	p, old := next.forAction(action), previous.forAction(action)
	if p.Guard == nil {
		return false
	}
	p.Overrides, old.Overrides = nil, nil
	return !reflect.DeepEqual(p, old)
}

func (a *App) compare(ctx context.Context, s site, action string, previous policy) (comparison, error) {
	p := s.Policy.forAction(action)
	c := comparison{Action: action, Rollout: p.Rollout}
	if c.Rollout == 0 {
		c.Rollout = 100
	}
	now := stamp()
	c.Since = now - 30*86400
	c.Cutoff = now - int64(2*max(p.TTL, previous.forAction(action).TTL))
	var e error
	if c.Before, e = a.results(ctx, s.ID, action, s.Version-1, c.Rollout, c.Since, c.Cutoff); e != nil {
		return c, e
	}
	if c.After, e = a.results(ctx, s.ID, action, s.Version, c.Rollout, c.Since, c.Cutoff); e != nil {
		return c, e
	}
	if guardedChange(s.Policy, previous, action) {
		c.Guard = p.Guard
		c.Reason = p.Guard.trigger(c.Before, c.After)
	}
	return c, nil
}
func (a *App) evaluation(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
	id := r.PathValue("id")
	if !p.can(id) {
		return nil, denied
	}
	return a.matureReport(r, id)
}
func (a *App) matureReport(r *http.Request, id string) (any, error) {
	s, e := loadSite(a.db.read, id)
	if e != nil {
		return nil, e
	}
	var raw, forecast string
	e = a.db.read.QueryRow("SELECT previous,forecast FROM launches WHERE site=? AND version=?", id, s.Version).Scan(&raw, &forecast)
	if e != nil && e != sql.ErrNoRows {
		return nil, e
	}
	previous := s.Policy
	if raw != "" {
		if previous, e = jsonValue[policy](raw); e != nil {
			return nil, e
		}
	}
	rows := []comparison{}
	for _, action := range s.Actions {
		if selected := r.URL.Query().Get("action"); selected != "" && selected != action {
			continue
		}
		c, err := a.compare(r.Context(), s, action, previous)
		if err != nil {
			return nil, err
		}
		if raw == "" {
			c.Reason = ""
		}
		rows = append(rows, c)
	}
	out := object{"version": s.Version, "window": "mature", "includesHard": false, "limit": 10000, "items": rows}
	if forecast != "" {
		predicted, err := jsonValue[object](forecast)
		if err != nil {
			return nil, err
		}
		var actual results
		err = a.db.read.QueryRowContext(r.Context(), `SELECT count(*),count(*) FILTER(WHERE effect IN ('step_up','deny')) FROM
  (SELECT effect FROM decisions WHERE site=? AND version=? AND effect!='hard' ORDER BY at DESC,rowid DESC LIMIT 10000)`, id, s.Version).Scan(&actual.Sample, &actual.Rejected)
		if err != nil {
			return nil, err
		}
		out["forecast"] = predicted
		out["actual"] = actual
	}
	return out, nil
}
func recordLaunch(t *sql.Tx, old, s site, estimate object) error {
	guarded := false
	for _, action := range s.Actions {
		if guardedChange(s.Policy, old.Policy, action) {
			guarded = true
		}
	}
	// Site configuration can remove actions. Never resurrect those overrides.
	old.Policy.Overrides = maps.Clone(old.Policy.Overrides)
	for k := range old.Policy.Overrides {
		if !slices.Contains(s.Actions, k) {
			delete(old.Policy.Overrides, k)
		}
	}
	forecast := object{"sample": estimate["sample"], "rejected": estimate["rejected"]}
	_, e := t.Exec("INSERT INTO launches VALUES(?,?,?,?,?)", s.ID, s.Version, asJSON(old.Policy), guarded, asJSON(forecast))
	return e
}

func (a *App) checkRollbacks(ctx context.Context) error {
	rows, e := a.db.read.QueryContext(ctx, `SELECT l.site,l.version,l.previous FROM launches l JOIN sites s ON s.id=l.site AND s.version=l.version WHERE l.guarded=1 AND s.active=1`)
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var id, raw string
		var version int
		if e = rows.Scan(&id, &version, &raw); e != nil {
			return e
		}
		s, err := loadSite(a.db.read, id)
		if err != nil {
			return err
		}
		if version != s.Version {
			continue
		}
		previous, err := jsonValue[policy](raw)
		if err != nil {
			return err
		}
		for _, action := range s.Actions {
			if !guardedChange(s.Policy, previous, action) {
				continue
			}
			c, err := a.compare(ctx, s, action, previous)
			if err != nil {
				return err
			}
			if c.Reason == "" {
				continue
			}
			if err = a.rollback(ctx, s, previous, c); err != nil {
				return err
			}
			break
		}
	}
	return rows.Err()
}

func (a *App) rollback(ctx context.Context, s site, previous policy, c comparison) error {
	s.Policy = previous
	if e := s.validate(); e != nil {
		return e
	}
	return a.db.tx(ctx, func(t *sql.Tx) error {
		res, e := t.Exec("UPDATE sites SET version=version+1,policy=?,updated=? WHERE id=? AND version=? AND active=1", asJSON(previous), stamp(), s.ID, s.Version)
		if e != nil {
			return e
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		if _, e = t.Exec("INSERT INTO policies VALUES(?,?,?,?,?)", s.ID, s.Version+1, asJSON(previous), "system", stamp()); e != nil {
			return e
		}
		return a.audit(t, "system", s.ID, "policy.auto_rollback", object{"failedVersion": s.Version, "restoredFrom": s.Version - 1, "version": s.Version + 1, "metrics": c})
	})
}
