package platform

import (
	"github.com/pquerna/otp/totp"
	"testing"
	"time"

	altcha "github.com/altcha-org/altcha-lib-go/v2"
)

func TestRulePriorityAndSimulation(t *testing.T) {
	a := testApp(t)
	cookie, secret := ownerFixture(t, a)
	s, e := loadSite(a.db.read, demoID)
	must(t, e)
	b := demoInput()
	ch, e := a.issue(t.Context(), s, b)
	must(t, e)
	id := dataString(ch.(altcha.Challenge).Parameters.Data, "id")
	path := "/api/sites/" + s.ID
	parse[object](t, request(a, "POST", path+"/decisions/"+id+"/review", object{"label": "legitimate"}, "", cookie))
	other := standard()
	other.Rules = []rule{
		{Name: "observe", Match: "all", Conditions: []condition{{"score", "gte", 0}}, Effect: "boost", Enabled: true, Observe: true},
		{Name: "require-mfa", Match: "any", Conditions: []condition{{"session", "gte", 0}, {"abuse", "gte", 1}}, Effect: "step_up", Enabled: true},
		{Name: "deny", Match: "all", Conditions: []condition{{"score", "gte", 0}}, Effect: "deny", Enabled: true},
	}
	s.Policy.Overrides = map[string]policy{"demo": other}
	result := parse[object](t, request(a, "POST", path+"/simulate", object{"policy": s.Policy, "action": "demo", "days": 7}, "", cookie))
	if result["sample"] != 1.0 || result["affected"] != 1.0 || result["after"].(object)["step_up"] != 1.0 || result["observed"].(object)["observe"] != 1.0 {
		t.Fatal(result)
	}
	// Simulation cannot publish, spend quotas or modify the decision sample.
	stored, e := loadSite(a.db.read, s.ID)
	must(t, e)
	if stored.Policy.Overrides != nil {
		t.Fatal("simulation published")
	}
	if w := request(a, "POST", path, s, "", cookie); w.Code != 400 {
		t.Fatal("publication without OTP")
	}
	code, e := totp.GenerateCode(secret, time.Now())
	must(t, e)
	input, e := jsonValue[object](asJSON(s))
	must(t, e)
	input["code"] = code
	s = parse[site](t, request(a, "POST", path, input, "", cookie))
	b.Operation = random(16)
	if _, err := a.issue(t.Context(), s, b); err == nil || err.Error() != "step_up_required" {
		t.Fatal(err)
	}
	var effect, ruleName string
	must(t, a.db.read.QueryRow("SELECT effect,rule FROM decisions WHERE version=2").Scan(&effect, &ruleName))
	if effect != "step_up" || ruleName != "custom/require-mfa" {
		t.Fatal(effect, ruleName)
	}
	other.Rollout = 0
	d := decide(other, signals{"score": 100, "session": 0})
	if d.Effect != "allow" || len(d.Observed) != 2 {
		t.Fatal(d)
	}
	other.Rules[2].Name = other.Rules[0].Name
	if other.validate() == nil {
		t.Fatal("duplicate names allowed")
	}
}
func TestActionBudgetsAndTTL(t *testing.T) {
	a := testApp(t)
	s, e := loadSite(a.db.read, demoID)
	must(t, e)
	s.Actions = []string{"demo", "contact"}
	p := standard()
	p.PerDay = 1
	p.TTL = 45
	s.Policy.PerDay = 2
	s.Policy.Overrides = map[string]policy{"demo": p}
	_, e = a.db.write.Exec("UPDATE sites SET policy=?, actions=?", asJSON(s.Policy), asJSON(s.Actions))
	must(t, e)
	b := demoInput()
	before := time.Now().Unix()
	c, e := a.issue(t.Context(), s, b)
	must(t, e)
	if t1 := c.(altcha.Challenge).Parameters.ExpiresAt; t1 < before+45 || t1 > stamp()+45 {
		t.Fatal(t1)
	}
	sol := solveTest(t, c.(altcha.Challenge))
	r, e := a.solve(t.Context(), sol)
	must(t, e)
	if ttl := r.(object)["ttl"].(int64); ttl < 40 || ttl > 45 {
		t.Fatal(ttl)
	}
	if _, e = a.issue(t.Context(), s, demoInput()); e != limited {
		t.Fatal(e)
	}
	other := demoInput()
	other.Action = "contact"
	_, e = a.issue(t.Context(), s, other)
	must(t, e)
	other.Operation = random(18)
	if _, e = a.issue(t.Context(), s, other); e != limited {
		t.Fatal("shared daily limit lost")
	}
}
