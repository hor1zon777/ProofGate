package platform

import (
	"database/sql"
	"testing"
	"time"
)

func TestNestedRulesAndSignals(t *testing.T) {
	templates := businessTemplates()
	if len(templates) != 7 {
		t.Fatal("missing templates")
	}
	for _, p := range templates {
		must(t, p.validate())
	}
	p := templates["sms"]
	in := signals{"session": 15, "ip": 8, "abuse": 1, "recent": 1}
	scoreRisk(p, in)
	if in["score"] != 65 || in["historyPoints"] != 25 {
		t.Fatal(in)
	}
	if _, ok := in["subject"]; ok {
		t.Fatal("unknown treated as zero")
	}
	at := time.Date(2026, 12, 10, 23, 30, 0, 0, time.UTC).Unix()
	r := rule{Name: "night", Enabled: true, Match: "all", Effect: "step_up", Starts: at, Expires: at + 86400, From: "22:00", Until: "02:00",
		Conditions: []condition{{"score", "gte", 60}},
		Groups:     []group{{Match: "any", Conditions: []condition{{"subject", "unknown", 0}, {"ip", "gte", 50}}}}}
	p.Rules = []rule{r}
	must(t, p.validate())
	for delta, hit := range map[int64]bool{-1: false, 0: true, 3600: true, 9000: false, 86400: false} {
		if (decideAt(p, in, at+delta).Effect == "step_up") != hit {
			t.Fatal(delta)
		}
	}
	in["subject"] = 0
	if decideAt(p, in, at).Effect == "step_up" {
		t.Fatal("known subject matched unknown")
	}
	p.Rules[0].Groups[0].Groups = []group{{Match: "all", Groups: []group{{Match: "any", Conditions: r.Conditions}}}}
	if p.validate() == nil {
		t.Fatal("excessive depth")
	}
	p = standard()
	in = signals{"ip": 55, "session": 5, "legitimate": 4}
	scoreRisk(p, in)
	if in["score"] != 49 {
		t.Fatal(in)
	}
	if _, known := in["cost"]; known {
		t.Fatal("cost should be unknown")
	}
	in["recent"] = 6
	scoreRisk(p, in)
	if decide(p, in).Effect != "deny" {
		t.Fatal(in)
	}
}
func TestGrayRollback(t *testing.T) {
	for _, cause := range []string{"timeout_rise", "completion_drop"} {
		t.Run(cause, func(t *testing.T) {
			a := testApp(t)
			cookie, secret := ownerFixture(t, a)
			codes := freshCodes(t, a, cookie, secret)
			old, e := loadSite(a.db.read, demoID)
			must(t, e)
			endpoint := "/api/sites/" + demoID
			proposed := old
			proposed.Policy.Rollout = 50
			proposed.Policy.Work = 900
			proposed.Policy.Guard = &rollbackGuard{Minimum: 5, CompletionDrop: 20, TimeoutRise: 20}
			body, e := jsonValue[object](asJSON(proposed))
			must(t, e)
			body["code"] = codes[0]
			next := parse[site](t, request(a, "POST", endpoint, body, "", cookie))
			if next.Version != 2 {
				t.Fatal(next)
			}
			// Generate two mature cohorts, one out-of-group sample and one pending sample.
			sample := func(ver, bucket int, failed bool, age int64) {
				t.Helper()
				id := random(18)
				var completed any = stamp() - age
				if failed {
					completed = nil
				}
				_, e := a.db.write.Exec(`INSERT INTO decisions(id,at,site,action,version,features,effect,rule,observations,review) VALUES(?,?,?,'demo',?,?,'allow','baseline','[]','legitimate')`, id, stamp()-age, demoID, ver, asJSON(signals{"group": bucket, "session": 10, "score": 10}))
				must(t, e)
				_, e = a.db.write.Exec(`INSERT INTO flows(id,site,action,origin,operation,version,key_rev,risk,reason,tags,created,expires,completed) VALUES(?,?,'demo',?,?,?,1,'normal','baseline','[]',?,?,?)`, id, demoID, localOrigin, random(18), ver, stamp()-age, stamp()-age+120, completed)
				must(t, e)
				if failed && cause == "timeout_rise" {
					_, e = a.db.write.Exec("UPDATE decisions SET review='' WHERE id=?", id)
					must(t, e)
					_, e = a.db.write.Exec("INSERT INTO outcomes VALUES(?,'pbkdf2','mobile','','','timeout')", id)
					must(t, e)
				}
			}
			for range 5 {
				sample(1, 10, false, 1200)
			}
			for range 4 {
				sample(2, 10, true, 600)
			}
			sample(2, 51, true, 600)
			sample(2, 10, true, 0)
			must(t, a.checkRollbacks(t.Context()))
			current, e := loadSite(a.db.read, demoID)
			must(t, e)
			if current.Version != 2 {
				t.Fatal("insufficient sample triggered rollback")
			}
			sample(2, 10, false, 600)
			summary := parse[struct{ Items []comparison }](t, request(a, "GET", endpoint+"/evaluation", nil, "", cookie))
			if len(summary.Items) != 1 || summary.Items[0].Reason != cause || summary.Items[0].After.Sample != 5 {
				t.Fatal(summary)
			}
			must(t, a.checkRollbacks(t.Context()))
			must(t, a.checkRollbacks(t.Context()))
			current, e = loadSite(a.db.read, demoID)
			must(t, e)
			if current.Version != 3 || asJSON(current.Policy) != asJSON(old.Policy) {
				t.Fatal(current)
			}
			var count int
			must(t, a.db.read.QueryRow("SELECT count(*) FROM audit WHERE action='policy.auto_rollback' AND json_extract(detail,'$.metrics.reason')=?", cause).Scan(&count))
			if count != 1 {
				t.Fatal("missing or repeated audit", count)
			}
		})
	}
}
func TestReadOnlyReplay(t *testing.T) {
	a := testApp(t)
	cookie := owner(t, a)
	s, e := loadSite(a.db.read, demoID)
	must(t, e)
	_, e = a.issue(t.Context(), s, demoInput())
	must(t, e)
	_, e = a.db.write.Exec("UPDATE decisions SET at=?,review='legitimate'", stamp()-1200)
	must(t, e)
	must(t, a.db.tx(t.Context(), func(tx *sql.Tx) error { return recordDecision(tx, s, "demo", random(18), riskDecision{Rule: "day"}) }))
	var before, after float64
	must(t, a.db.read.QueryRow("SELECT sum(spent) FROM buckets").Scan(&before))
	p := businessTemplates()["sms"]
	r := rule{Name: "expired", Enabled: true, Observe: true, Effect: "boost", Match: "all", Conditions: []condition{{"cost", "gte", 20}}, Expires: stamp() - 600}
	p.Rules = []rule{r}
	result := parse[object](t, request(a, "POST", "/api/sites/"+demoID+"/simulate", object{"policy": p, "days": 1}, "", cookie))
	must(t, a.db.read.QueryRow("SELECT sum(spent) FROM buckets").Scan(&after))
	if before != after || result["observed"].(object)["expired"] != 1.0 || result["hard"] != 1.0 || result["changed"] != 0.0 || result["reviewed"] != 1.0 || result["unsimulated"] == nil {
		t.Fatal(result, before, after)
	}
}
