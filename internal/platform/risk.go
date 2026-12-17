package platform

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"math"
	"math/big"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

type binding struct {
	Site      string `json:"site"`
	Origin    string `json:"origin"`
	Action    string `json:"action"`
	Operation string `json:"operation"`
}
type issueBody struct {
	binding
	RemoteIP string `json:"remoteIp"`
	Session  string `json:"session"`
	Subject  string `json:"subject"`
}

func (a *App) caller(r *http.Request, id string) (site, error) {
	if !a.limiter.allow("v1:"+clientIP(r), 3000, time.Minute) {
		return site{}, limited
	}
	auth, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !bearer || id == demoID || !strings.HasPrefix(auth, "sk_") || len(auth) != 46 {
		return site{}, denied
	}
	s, e := loadSite(a.db.read, id)
	if e != nil && !errors.Is(e, notFound) {
		return s, e
	}
	if e != nil || !s.Active || s.Secret == "" {
		return s, denied
	}
	var perms string
	if e = a.db.read.QueryRowContext(r.Context(), "SELECT version,permissions FROM key_versions WHERE site=? AND purpose='service' AND fingerprint=? AND "+validKey, id, digest(auth)).Scan(&s.credential, &perms); e != nil || !grant(perms, strings.TrimPrefix(r.URL.Path, "/v1/")) {
		return s, denied
	}
	return s, nil
}
func (s site) accepts(b binding) bool {
	return s.Active && s.ID == b.Site && slices.Contains(s.Origins, b.Origin) && slices.Contains(s.Actions, b.Action) && opRE.MatchString(b.Operation)
}
func (s site) current(t *sql.Tx) error {
	var ok int
	e := t.QueryRow("SELECT count(*) FROM sites WHERE id=? AND active=1 AND version=? AND key_rev=?", s.ID, s.Version, s.KeyRev).Scan(&ok)
	if e != nil {
		return e
	}
	if ok == 0 {
		return denied
	}
	if s.credential != 0 {
		res, e := t.Exec("UPDATE key_versions SET uses=uses+1,last_used=unixepoch() WHERE site=? AND purpose='service' AND version=? AND "+validKey, s.ID, s.credential)
		if e != nil {
			return e
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return denied
		}
	}
	return nil
}

type riskDecision struct {
	Level, Rule, Effect string
	Features            signals
	Observed            []string
	Work                int
	Tags                []string
	Reject              error
}
type quota struct {
	id               string
	capacity, period int
	kind             string
}

// Refill independently for each dimension. Changes are committed together only
// after all quotas permit this operation. Daily quota resets at midnight UTC.
func checkQuotas(t *sql.Tx, qs []quota, now time.Time, record ...signals) (int, string, error) {
	type change struct {
		q     quota
		spent float64
	}
	changes := make([]change, 0, len(qs))
	highest := 0
	for _, q := range qs {
		var last int64
		var spent float64
		e := t.QueryRow("SELECT spent,last FROM buckets WHERE id=?", q.id).Scan(&spent, &last)
		if e != nil && !errors.Is(e, sql.ErrNoRows) {
			return 0, "", e
		}
		size := float64(q.capacity)
		// Store usage, so publishing a lower cap takes effect immediately.
		if q.kind == "day" {
			if last/86400000 < now.Unix()/86400 {
				spent = 0
			}
		} else {
			spent = max(0, spent-max(0, float64(now.UnixMilli()-last))*size/(float64(q.period)*1000))
		}
		if spent+1 > size {
			return 100, q.kind, nil
		}
		if q.kind == "subject" || q.kind == "session" || q.kind == "ip" {
			used := int(math.Round(100 * spent / size))
			highest = max(highest, used)
			if len(record) > 0 {
				record[0][q.kind] = used
			}
		}
		changes = append(changes, change{q, spent + 1})
	}
	for _, c := range changes {
		_, e := t.Exec(`INSERT INTO buckets VALUES(?,?,?,?) ON CONFLICT(id) DO UPDATE SET spent=excluded.spent,last=excluded.last,expires=excluded.expires`, c.q.id, c.spent, now.UnixMilli(), now.Unix()+int64(c.q.period)+1)
		if e != nil {
			return 0, "", e
		}
	}
	return highest, "", nil
}

func isBanned(t *sql.Tx, site, tags string) (bool, error) {
	var n int
	e := t.QueryRow("SELECT EXISTS(SELECT 1 FROM bans WHERE site=? AND subject IN (SELECT value FROM json_each(?)) AND until_at>?)", site, tags, stamp()).Scan(&n)
	return n != 0, e
}
func (a *App) assess(t *sql.Tx, s site, b issueBody) (riskDecision, error) {
	p := s.Policy.forAction(b.Action)
	d := riskDecision{Level: "normal", Rule: "baseline", Work: p.Work}
	ip := net.ParseIP(b.RemoteIP)
	if ip == nil || !opRE.MatchString(b.Session) || b.Subject != "" && !opRE.MatchString(b.Subject) {
		return d, invalid("需提供正确来源 IP 与匿名会话标识")
	}
	if (b.Action == "login" || b.Action == "sms") && b.Subject == "" {
		return d, invalid("该动作需要匿名业务对象标识")
	}
	tags := []string{a.subject(s.ID, "ip", ip.String()), a.subject(s.ID, "session", b.Session)}
	if b.Subject != "" {
		tags = append(tags, a.subject(s.ID, "subject", b.Subject))
	}
	d.Tags = tags
	banned, e := isBanned(t, s.ID, asJSON(tags))
	if e != nil {
		return d, e
	}
	if banned {
		d.Level = "blocked"
		d.Rule = "banned"
		d.Reject = denied
		return d, nil
	}
	prefix := s.ID + ":" + b.Action + ":"
	qs := []quota{
		{s.ID + ":day", s.Policy.PerDay, 86400, "day"},
		{s.ID + ":minute", s.Policy.PerMinute, 60, "minute"},
		{prefix + tags[0], p.PerIP, 60, "ip"},
		{prefix + tags[1], p.PerSession, 60, "session"},
	}
	if _, ok := s.Policy.Overrides[b.Action]; ok {
		qs = append(qs, quota{prefix + "day", p.PerDay, 86400, "day"}, quota{prefix + "minute", p.PerMinute, 60, "minute"})
	}
	if len(tags) > 2 {
		qs = append(qs, quota{prefix + tags[2], p.PerSubject, 60, "subject"})
	}
	if p.Cooldown > 0 {
		qs = append(qs, quota{prefix + "cool:" + tags[len(tags)-1], 1, p.Cooldown, "cooldown"})
	}
	input := signals{}
	_, rule, e := checkQuotas(t, qs, time.Now(), input)
	if e != nil {
		return d, e
	}
	if rule != "" {
		d.Level = "blocked"
		d.Rule = rule
		d.Reject = limited
		return d, nil
	}
	var recent, abuse, legitimate int
	e = t.QueryRow(`WITH history AS (
 SELECT coalesce(nullif(d.review,''),f.verdict) AS label,f.expires,f.solved FROM flows f LEFT JOIN decisions d ON d.id=f.id
 WHERE f.site=? AND f.action=? AND f.created>? AND json_extract(f.tags,'$[#-1]')=?)
 SELECT count(*) FILTER (WHERE label='abuse' OR (expires<=? AND solved IS NULL AND label!='legitimate')),
 count(*) FILTER (WHERE label='abuse'),count(*) FILTER(WHERE label='legitimate') FROM history`, s.ID, b.Action, stamp()-600, tags[len(tags)-1], stamp()).Scan(&recent, &abuse, &legitimate)
	if e != nil {
		return d, e
	}
	input["recent"] = recent
	if abuse+legitimate > 0 {
		input["abuse"] = abuse
		input["legitimate"] = legitimate
	}
	scoreRisk(p, input)
	input["group"] = int(keyed(a.key("rollout"), tags[1])[0]) * 100 / 256
	d = decide(p, input)
	d.Tags = tags
	return d, nil
}

func chooseCounter(work int) (int, error) {
	n, e := rand.Int(rand.Reader, big.NewInt(int64(work)))
	if e != nil {
		return 0, e
	}
	return int(n.Int64()), nil
}

func (a *App) challengeData(s site, b binding, id string) map[string]any {
	return object{"site": s.ID, "origin": b.Origin, "operation": b.Operation, "action": b.Action, "version": strconv.Itoa(s.Version), "revision": strconv.Itoa(s.KeyRev), "id": id}
}
func dataString(m map[string]any, k string) string { v, _ := m[k].(string); return v }

func event(t *sql.Tx, s site, action, id, stage, rule, level string, ms int64, device string) error {
	now := stamp()
	_, e := t.Exec(`INSERT INTO events(id,at,site,action,version,flow,stage,reason,risk,ms,device)
 VALUES(max(coalesce((SELECT max(id) FROM events),0),CAST((SELECT value FROM meta WHERE name='rollup') AS INTEGER))+1,?,?,?,?,?,?,?,?,?,?)`, now, s.ID, action, s.Version, id, stage, rule, level, ms, device)
	return e
}
