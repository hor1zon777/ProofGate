package platform

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"time"

	altcha "github.com/altcha-org/altcha-lib-go/v2"
)

const algorithm = "PBKDF2/SHA-256"
const iterations = 2500

func (a *App) signingKey(v int, part string) string {
	if v != 1 {
		part += "/v" + strconv.Itoa(v)
	}
	return encode(a.key(part + "/" + a.epoch))
}
func (a *App) challenges(w http.ResponseWriter, r *http.Request) (any, error) {
	var b issueBody
	if e := decode(r, &b); e != nil {
		return nil, e
	}
	s, e := a.caller(r, b.Site)
	if e != nil {
		return nil, e
	}
	// A business server normally knows the visitor's IP better than the
	// platform's edge. Only fill an omitted value from a verified proxy.
	if b.RemoteIP == "" {
		b.RemoteIP, _ = r.Context().Value(forwardedIPKey{}).(string)
	}
	return a.issue(r.Context(), s, b)
}
func (a *App) issue(ctx context.Context, s site, b issueBody) (any, error) {
	if !s.accepts(b.binding) {
		return nil, denied
	}
	select {
	case a.powSlots <- struct{}{}:
		defer func() { <-a.powSlots }()
	default:
		return nil, busy
	}
	id := random(18)
	policy := s.Policy.forAction(b.Action)
	profile := policy.profile()
	if profile.name == "" {
		return nil, busy
	}
	issuedAt := time.Now()
	expiry := issuedAt.Add(time.Duration(policy.TTL) * time.Second)
	var decision riskDecision
	var signing int
	err := a.db.tx(ctx, func(t *sql.Tx) error {
		if e := s.current(t); e != nil {
			return e
		}
		var e error
		decision, e = a.assess(t, s, b)
		if e != nil {
			return e
		}
		d := decision
		if e = recordDecision(t, s, b.Action, id, d); e != nil {
			return e
		}
		if d.Reject != nil {
			return event(t, s, b.Action, id, "denied", d.Rule, d.Level, 0, "")
		}
		if signing, e = nextKey(t, "challenge"); e != nil {
			return e
		}
		res, e := t.Exec(`INSERT INTO flows(id,site,action,origin,operation,version,key_rev,risk,reason,tags,created,expires)
    SELECT ?,?,?,?,?,?,?,?,?,?,?,? WHERE NOT EXISTS(SELECT 1 FROM spent_operations WHERE site=? AND operation=? AND expires>unixepoch()) ON CONFLICT(site,operation) DO NOTHING`, id, s.ID, b.Action, b.Origin, b.Operation, s.Version, s.KeyRev, d.Level, d.Rule, asJSON(d.Tags), stamp(), expiry.Unix(), s.ID, b.Operation)
		if e != nil {
			return e
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return problem(409, "duplicate_operation", "本次操作已有挑战，请生成新的随机操作标识")
		}
		if _, e = t.Exec("INSERT INTO compute_samples(flow,algorithm,profile,steps,low_power) VALUES(?,?,?,?,?)", id, profile.name, policy.algorithmVersion(), profile.steps(d.Work), policy.LowPower); e != nil {
			return e
		}
		return event(t, s, b.Action, id, "issued", d.Rule, d.Level, 0, "")
	})
	if err != nil {
		return nil, err
	}
	if decision.Reject != nil {
		return nil, decision.Reject
	}
	counter, err := chooseCounter(profile.steps(decision.Work))
	if err != nil {
		return nil, err
	}
	data := a.challengeData(s, b.binding, id)
	data["issuedAtMs"] = strconv.FormatInt(issuedAt.UnixMilli(), 10)
	data["steps"] = strconv.Itoa(profile.steps(decision.Work))
	data["signing"] = strconv.Itoa(signing)
	policy.budgetData(data)
	data["measurement"] = a.measurement(id, profile.name)
	if decision.Level == "elevated" {
		data["interaction"] = "click"
	} else {
		data["interaction"] = "auto"
	}
	ch, err := altcha.CreateChallenge(altcha.CreateChallengeOptions{
		Algorithm: profile.name, Cost: profile.cost, MemoryCost: profile.memory, Parallelism: profile.parallel, Counter: &counter, KeyLength: 32, KeyPrefixLength: 12,
		DeriveKey: profile.derive, Data: data, ExpiresAt: &expiry,
		HMACSignatureSecret: a.signingKey(signing, "proof"), HMACKeySignatureSecret: a.signingKey(signing, "proof-answer"),
	})
	if err != nil {
		return nil, err
	}
	return ch, nil
}

type proofBody struct {
	agent     agentInfo
	Challenge altcha.Challenge `json:"challenge"`
	Solution  altcha.Solution  `json:"solution"`
	Device    string           `json:"device"`
}

func (a *App) solutions(w http.ResponseWriter, r *http.Request) (any, error) {
	if !a.limiter.allow("solve:"+clientIP(r), 120, time.Minute) {
		return nil, limited
	}
	var b proofBody
	if e := decode(r, &b); e != nil {
		return nil, e
	}
	b.agent = describeAgent(r.UserAgent())
	return a.solve(r.Context(), b)
}
func (a *App) solve(ctx context.Context, b proofBody) (any, error) {
	p := b.Challenge.Parameters
	if p.KeyLength != 32 || len(p.KeyPrefix) != 24 || len(p.KeySignature) != 64 || len(b.Solution.DerivedKey) != 64 || b.Solution.Counter < 0 || b.Solution.Counter >= 2500 || p.ExpiresAt <= stamp() {
		return nil, wrongProof
	}
	if b.Device != "mobile" && b.Device != "desktop" {
		b.Device = "unknown"
	}
	signing := 1
	if raw, ok := p.Data["signing"]; ok {
		value, ok := raw.(string)
		v, err := strconv.Atoi(value)
		if !ok || err != nil || v < 1 {
			return nil, wrongProof
		}
		signing = v
	}
	// Verify only issued, signed parameters. Work is kept outside the write transaction.
	check, err := altcha.VerifySolution(altcha.VerifySolutionOptions{
		Challenge: b.Challenge, Solution: b.Solution, HMACSignatureSecret: a.signingKey(signing, "proof"),
		HMACKeySignatureSecret: a.signingKey(signing, "proof-answer"),
	})
	if err != nil || !check.Verified {
		return nil, wrongProof
	}
	siteID := dataString(p.Data, "site")
	id := dataString(p.Data, "id")
	s, e := loadSite(a.db.read, siteID)
	if errors.Is(e, notFound) {
		return nil, wrongProof
	}
	if e != nil {
		return nil, e
	}
	action := dataString(p.Data, "action")
	cfg := s.Policy.forAction(action)
	profile := cfg.profile()
	maxSteps := profile.steps(2500)
	if _, ok := p.Data["profile"]; ok {
		steps, err := strconv.Atoi(dataString(p.Data, "steps"))
		if err != nil || steps < 1 || steps > maxSteps || dataString(p.Data, "profile") != strconv.Itoa(cfg.algorithmVersion()) {
			return nil, wrongProof
		}
		maxSteps = steps
	} else if cfg.algorithmVersion() != 1 {
		return nil, wrongProof
	}
	if !profile.matches(p) || b.Solution.Counter >= maxSteps {
		return nil, wrongProof
	}
	if !s.Active || s.ID == demoID && !a.Demo || dataString(p.Data, "version") != strconv.Itoa(s.Version) || dataString(p.Data, "revision") != strconv.Itoa(s.KeyRev) {
		return nil, wrongProof
	}
	token := random(32)
	deadline := stamp() + int64(s.Policy.forAction(action).TTL)
	ms := int64(min(max(b.Solution.Time, 0), float64(300000)))
	var rejected bool
	e = a.db.tx(ctx, func(t *sql.Tx) error {
		if e := s.current(t); e != nil {
			return e
		}
		if err := useKey(t, "challenge", signing); err != nil {
			return wrongProof
		}
		v, err := nextKey(t, "verify")
		if err != nil {
			return err
		}
		var risk, rule string
		e := t.QueryRow(`UPDATE flows SET solved=?,solve_ms=?,device=?,ticket=?,deadline=?
    WHERE id=? AND site=? AND action=? AND operation=? AND origin=? AND version=? AND key_rev=? AND expires>? AND solved IS NULL
    AND NOT EXISTS(SELECT 1 FROM bans WHERE site=flows.site AND subject IN (SELECT value FROM json_each(flows.tags)) AND until_at>?)
    RETURNING risk,reason`, stamp(), ms, b.Device, a.ticketDigest(v, token), deadline, id, s.ID, action, dataString(p.Data, "operation"), dataString(p.Data, "origin"), s.Version, s.KeyRev, stamp(), stamp()).Scan(&risk, &rule)
		if errors.Is(e, sql.ErrNoRows) {
			rejected = true
			return event(t, s, action, id, "denied", "spent_proof", "blocked", 0, "")
		}
		if e != nil {
			return e
		}
		if e = saveSuccess(t, id, p.Algorithm, b.Device, b.agent); e != nil {
			return e
		}
		return event(t, s, action, id, "solved", rule, risk, ms, b.Device)
	})
	if e != nil {
		return nil, e
	}
	if rejected {
		return nil, wrongProof
	}
	return object{"token": token, "expires": deadline, "ttl": max(0, deadline-stamp())}, nil
}

type verifyBody struct {
	binding
	Token string `json:"token"`
}

func (a *App) siteVerify(w http.ResponseWriter, r *http.Request) (any, error) {
	var b verifyBody
	if e := decode(r, &b); e != nil {
		return nil, e
	}
	s, e := a.caller(r, b.Site)
	if e != nil {
		return nil, e
	}
	return a.verify(r.Context(), s, b, false)
}
func (a *App) verify(ctx context.Context, s site, b verifyBody, demo bool) (any, error) {
	start := time.Now()
	if trace, ok := ctx.Value(txTraceKey{}).(*txTrace); ok {
		defer func() { trace.verify = time.Since(start) }()
	}
	if !s.accepts(b.binding) || len(b.Token) != 43 {
		return nil, invalidTicket
	}
	var id, risk, rule string
	var rejected bool
	e := a.db.tx(ctx, func(t *sql.Tx) error {
		if e := s.current(t); e != nil {
			return e
		}
		now := stamp()
		hash, err := a.checkTicket(t, b)
		if err != nil {
			return err
		}
		e := t.QueryRow(`UPDATE flows SET verified=?,ticket=NULL,verify_ms=?,completed=CASE WHEN ? THEN ? ELSE NULL END
    WHERE ticket=? AND site=? AND action=? AND operation=? AND origin=? AND version=? AND key_rev=?
    AND verified IS NULL AND deadline>? AND NOT EXISTS(SELECT 1 FROM bans WHERE site=flows.site AND subject IN (SELECT value FROM json_each(flows.tags)) AND until_at>?)
    RETURNING id,risk,reason`, now, time.Since(start).Milliseconds(), demo, now, hash, s.ID, b.Action, b.Operation, b.Origin, s.Version, s.KeyRev, now, now).Scan(&id, &risk, &rule)
		if errors.Is(e, sql.ErrNoRows) {
			rejected = true
			return event(t, s, b.Action, "", "denied", "invalid_ticket", "blocked", time.Since(start).Milliseconds(), "")
		}
		if e != nil {
			return e
		}
		if demo {
			if e = event(t, s, b.Action, id, "completed", "demo", risk, 0, ""); e != nil {
				return e
			}
		}
		return event(t, s, b.Action, id, "verified", rule, risk, time.Since(start).Milliseconds(), "")
	})
	if e != nil {
		return nil, e
	}
	if rejected {
		return nil, invalidTicket
	}
	return object{"success": true, "site": s.ID, "origin": b.Origin, "action": b.Action, "operation": b.Operation, "risk": risk, "id": id}, nil
}
func (a *App) feedback(w http.ResponseWriter, r *http.Request) (any, error) {
	var b feedbackBody
	if e := decode(r, &b); e != nil {
		return nil, e
	}
	s, e := a.caller(r, b.Site)
	if e != nil {
		return nil, e
	}
	if e = b.validate(); e != nil {
		return nil, e
	}
	e = a.db.tx(r.Context(), func(t *sql.Tx) error {
		if e := s.current(t); e != nil {
			return e
		}
		switch b.Kind {
		case "cost", "adjust":
			return a.settle(t, b, s.credential)
		case "business":
			return a.independentResult(t, b)
		}
		var id, action, risk string
		var ver int
		e := t.QueryRow("SELECT id,action,risk,version FROM flows WHERE site=? AND operation=? AND verified IS NOT NULL", s.ID, b.Operation).Scan(&id, &action, &risk, &ver)
		if errors.Is(e, sql.ErrNoRows) {
			return notFound
		}
		if e != nil {
			return e
		}
		res, e := t.Exec("INSERT INTO feedback VALUES(?,?,?,?,?) ON CONFLICT DO NOTHING", s.ID, b.Event, b.Operation, b.Kind, stamp())
		if e != nil {
			return e
		}
		if n, _ := res.RowsAffected(); n == 0 {
			var exact int
			if e = t.QueryRow("SELECT count(*) FROM feedback WHERE site=? AND event=? AND operation=? AND kind=?", s.ID, b.Event, b.Operation, b.Kind).Scan(&exact); e != nil {
				return e
			}
			if exact == 1 {
				return nil
			}
			return problem(409, "duplicate_feedback", "业务反馈已存在")
		}
		if b.Kind == "completed" {
			_, e = t.Exec("UPDATE flows SET completed=? WHERE id=?", stamp(), id)
		} else {
			res, e = t.Exec("UPDATE flows SET verdict=? WHERE id=? AND verdict=''", b.Kind, id)
			if e == nil {
				if n, _ := res.RowsAffected(); n != 1 {
					return invalid("已有复核结果")
				}
			}
		}
		if e != nil {
			return e
		}
		s.Version = ver
		return event(t, s, action, id, b.Kind, "feedback", risk, 0, "")
	})
	return object{"success": true}, e
}

func (a *App) demoChallenge(w http.ResponseWriter, r *http.Request) (any, error) {
	if !a.limiter.allow("demo:"+clientIP(r), 40, time.Minute) {
		return nil, limited
	}
	s, e := loadSite(a.db.read, demoID)
	if e != nil {
		return nil, e
	}
	session := random(24)
	if c, e := r.Cookie("pc_demo_session"); e == nil && opRE.MatchString(c.Value) {
		session = c.Value
	}
	secure := a.Origin[:5] == "https"
	operation := random(24)
	ch, e := a.issue(r.Context(), s, issueBody{binding: binding{demoID, a.Origin, "demo", operation}, RemoteIP: clientIP(r), Session: session})
	if e != nil {
		return nil, e
	}
	for name, value := range map[string]string{"pc_demo_session": session, "pc_demo_op": operation + "." + encode(keyed(a.key("demo"), session+":"+operation))} {
		http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/demo/", Secure: secure, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: 1800})
	}
	return ch, nil
}
func (a *App) demoSubmit(w http.ResponseWriter, r *http.Request) (any, error) {
	var b struct{ Token string }
	if e := decode(r, &b); e != nil {
		return nil, e
	}
	session, e := r.Cookie("pc_demo_session")
	if e != nil {
		return nil, invalidTicket
	}
	op, e := r.Cookie("pc_demo_op")
	if e != nil {
		return nil, invalidTicket
	}
	if len(op.Value) != 76 || op.Value[32:] != "."+encode(keyed(a.key("demo"), session.Value+":"+op.Value[:32])) {
		return nil, invalidTicket
	}
	s, e := loadSite(a.db.read, demoID)
	if e != nil {
		return nil, e
	}
	return a.verify(r.Context(), s, verifyBody{binding{demoID, a.Origin, "demo", op.Value[:32]}, b.Token}, true)
}
