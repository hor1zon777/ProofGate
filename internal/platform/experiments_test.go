package platform

import (
	"database/sql"
	altcha "github.com/altcha-org/altcha-lib-go/v2"
	"testing"
)

func TestComputeVersions(t *testing.T) {
	for name, v2 := range profilesV2 {
		t.Run(name, func(t *testing.T) {
			a := testApp(t)
			s, e := loadSite(a.db.read, demoID)
			must(t, e)
			p := standard()
			p.Algorithm = name
			p.AlgorithmVersion = 2
			p.Work = 100
			p.LowPower = true
			p.DesktopBudget = 1700
			must(t, p.validate())
			s.Policy = p
			_, e = a.db.write.Exec("UPDATE sites SET policy=?", asJSON(p))
			must(t, e)
			raw, e := a.issue(t.Context(), s, demoInput())
			must(t, e)
			ch := raw.(altcha.Challenge)
			data := ch.Parameters.Data
			if !v2.matches(ch.Parameters) || data["profile"] != "2" || data["desktopMs"] != "1700" || data["duty"] != "40" || data["lowPower"] != "true" {
				t.Fatal("wrong profile")
			}
			sol, e := altcha.SolveChallenge(altcha.SolveChallengeOptions{Challenge: ch, DeriveKey: v2.derive})
			must(t, e)
			if sol == nil || sol.Counter >= v2.steps(100) {
				t.Fatal("counter")
			}
			proof := proofBody{Challenge: ch, Solution: *sol}
			data["profile"] = "1"
			if _, e = a.solve(t.Context(), proof); e != wrongProof {
				t.Fatal("changed version accepted")
			}
			data["profile"] = "2"
			_, e = a.solve(t.Context(), proof)
			must(t, e)
			p.MemoryKiB = 1024
			if name != "pbkdf2" && p.validate() == nil {
				t.Fatal("memory cap")
			}
			p.MemoryKiB = 2048
			p.AlgorithmVersion = 3
			if p.validate() == nil {
				t.Fatal("unknown version")
			}
			p.AlgorithmVersion = 1
			p.DesktopBudget = 5001
			if p.validate() == nil {
				t.Fatal("time budget")
			}
		})
	}
}
func TestExperimentCostsAndGroups(t *testing.T) {
	a := testApp(t)
	cookie := owner(t, a)
	created := parse[struct {
		Site   site
		Secret string
	}](t, request(a, "POST", "/api/sites", object{"name": "billing", "origins": []string{localOrigin}, "actions": []string{"register"}}, "", cookie))
	siteID := created.Site.ID
	input := demoInput()
	input.Site = siteID
	input.Action = "register"
	ch := parse[altcha.Challenge](t, request(a, "POST", "/v1/challenges", input, created.Secret, nil))
	id := dataString(ch.Parameters.Data, "id")
	path := "/api/analysis?section=experiments&site=" + siteID + "&action=register"
	read := func(extra string) []object {
		t.Helper()
		return parse[struct{ Items []object }](t, request(a, "GET", path+extra, nil, "", cookie)).Items
	}
	cost := object{"site": siteID, "operation": input.Operation, "event": random(18), "kind": "cost", "computeMicros": 100, "smsMicros": 50000, "otherMicros": 10000}
	post := func(want int) {
		t.Helper()
		w := request(a, "POST", "/v1/feedback", cost, created.Secret, nil)
		if w.Code != want {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	post(200)
	post(200)
	cost["computeMicros"] = 999
	post(409)
	cost["computeMicros"] = -1
	post(400)
	delete(cost, "computeMicros")
	post(400)
	first := read("")[0]
	if first["insufficient"] != true || first["completionRate"] != nil || first["computePerThousand"] != nil || first["costSamples"] != 1.0 || first["verified"] != 0.0 {
		t.Fatal(first)
	}
	must(t, a.db.tx(t.Context(), func(tx *sql.Tx) error {
		for i := range 62 {
			flow := random(18)
			bucket := 15
			if i >= 31 {
				bucket = 85
			}
			label, effect := "legitimate", "allow"
			if i == 30 {
				effect = "deny"
			}
			if i == 61 {
				label = "abuse"
				effect = "step_up"
			}
			if _, e := tx.Exec(`INSERT INTO decisions(id,at,site,action,version,features,effect,rule,observations,review)
   VALUES(?,unixepoch(),?,'register',2,?,?,'baseline','[]',?)`, flow, siteID, asJSON(signals{"group": bucket, "rollout": 50}), effect, label); e != nil {
				return e
			}
			if effect != "allow" {
				continue
			}
			if _, e := tx.Exec(`INSERT INTO flows(id,site,action,origin,operation,version,key_rev,risk,reason,tags,created,expires,completed,verified)
   VALUES(?,?,'register',?,?,2,1,'normal','baseline','[]',unixepoch(),unixepoch()+60,unixepoch(),unixepoch())`, flow, siteID, localOrigin, random(18)); e != nil {
				return e
			}
			if _, e := tx.Exec("INSERT INTO business_costs VALUES(?,100,50000,10000)", flow); e != nil {
				return e
			}
		}
		return nil
	}))
	arms := read("&split=rollout&version=2")
	if len(arms) != 2 || arms[0]["arm"] != "control" || arms[0]["intercepted"] != 1.0 || arms[1]["falseReject"] != 1.0 || arms[1]["completionRate"] != 30.0/31 || arms[1]["abuseRate"] != 0.0 {
		t.Fatal(arms)
	}
	group := read("&version=2")[0]
	if group["sample"] != 62.0 || group["coverage"] != 1.0 || group["computePerThousand"] != 6.0/62 || group["smsPerThousand"] != 3000.0/62 || group["costPerValidRegistration"] != 0.0601 {
		t.Fatal(group)
	}
	var missing string
	must(t, a.db.read.QueryRow("SELECT operation FROM flows WHERE version=2 LIMIT 1").Scan(&missing))
	_, e := a.db.write.Exec("DELETE FROM business_costs WHERE flow=(SELECT id FROM flows WHERE site=? AND operation=?)", siteID, missing)
	must(t, e)
	if read("&version=2")[0]["computePerThousand"] != nil {
		t.Fatal("missing fee counted as zero")
	}
	cost["operation"], cost["event"], cost["computeMicros"] = missing, random(18), 100
	post(200)
	post(200)
	if got := read("&version=2")[0]; got["computePerThousand"] != group["computePerThousand"] || got["costCoverage"] != 1.0 {
		t.Fatal("missing invoice not reconciled", got)
	}
	_, e = a.db.write.Exec("UPDATE users SET role='reader',site=?", demoID)
	must(t, e)
	if request(a, "GET", path, nil, "", cookie).Code != 403 {
		t.Fatal("reader crossed site boundary")
	}
	var n int
	must(t, a.db.read.QueryRow("SELECT count(*) FROM business_costs WHERE flow=?", id).Scan(&n))
	if n != 1 {
		t.Fatal("duplicate cost")
	}
}

func TestComputeOutcomesAndWait(t *testing.T) {
	a := testApp(t)
	cookie := owner(t, a)
	s, e := loadSite(a.db.read, demoID)
	must(t, e)
	for _, status := range []string{"timeout", "failed", "unsupported", "cancelled", "solved", "expired", "pending", "resource_timeout", "network_timeout"} {
		raw, e := a.issue(t.Context(), s, demoInput())
		must(t, e)
		ch := raw.(altcha.Challenge)
		p := ch.Parameters
		b := object{"method": p.Algorithm, "id": p.Data["id"], "proof": p.Data["measurement"], "device": "mobile", "tier": "limited", "outcome": status, "waitMs": 820, "timings": object{"issueMs": 24, "wasmMs": 0, "pausedMs": 110, "verifyMs": 61}}
		send := func() { parse[object](t, request(a, "POST", "/v1/observations", b, "", nil)) }
		switch status {
		case "expired":
			_, e = a.db.write.Exec("UPDATE flows SET expires=unixepoch()-1 WHERE id=?", p.Data["id"])
			must(t, e)
			continue
		case "pending":
			b["outcome"] = "solved"
			send()
			continue
		case "solved":
			proof := solveTest(t, ch)
			proof.Solution.Time = 215
			_, e = a.solve(t.Context(), proof)
			must(t, e)
		}
		send()
		b["waitMs"] = 9
		send()
	}
	results := parse[map[string][]deviceGroup](t, request(a, "GET", "/api/analysis?section=devices", nil, "", cookie))
	d := results["total"][0]
	if d.Total != 9 || d.Resource != 1 || d.Network != 1 || d.Phases["issue"]["p95"] != 24.0 || d.Phases["verify"]["p95"] != 61.0 || d.Solved != 1 || d.Timeout != 1 || d.Unsupported != 1 || d.Cancelled != 1 || d.Failed != 1 || d.Unreported != 1 || d.Pending != 1 || d.Timing["p95"] != 215.0 || d.Waiting["p95"] != 820.0 {
		t.Fatal(d)
	}
	if results["profile"][0].Name != "PBKDF2/SHA-256 v1" || results["tier"][0].Name != "limited" {
		t.Fatal(results)
	}
}
