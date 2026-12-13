package platform

import (
	altcha "github.com/altcha-org/altcha-lib-go/v2"
	"testing"
)

func TestWorkProfiles(t *testing.T) {
	for name, profile := range profiles {
		t.Run(name, func(t *testing.T) {
			a := testApp(t)
			s, e := loadSite(a.db.read, demoID)
			must(t, e)
			s.Policy.Algorithm = name
			s.Policy.Work = 120
			s.Policy.MobileBudget = 3000
			s.Policy.MobileDuty = 65
			must(t, s.validate())
			_, e = a.db.write.Exec("UPDATE sites SET policy=?", asJSON(s.Policy))
			must(t, e)
			input := demoInput()
			v, e := a.issue(t.Context(), s, input)
			must(t, e)
			ch := v.(altcha.Challenge)
			if !profile.matches(ch.Parameters) || ch.Parameters.Data["mobileMs"] != "3000" || ch.Parameters.Data["duty"] != "65" {
				t.Fatal("incorrect profile")
			}
			answer, e := altcha.SolveChallenge(altcha.SolveChallengeOptions{Challenge: ch, DeriveKey: profile.derive})
			must(t, e)
			if answer == nil || answer.Counter >= profile.steps(120) {
				t.Fatal("wrong candidate limit")
			}
			proof := proofBody{Challenge: ch, Solution: *answer, Device: "mobile"}
			result, e := a.solve(t.Context(), proof)
			must(t, e)
			_, e = a.verify(t.Context(), s, verifyBody{input.binding, result.(object)["token"].(string)}, false)
			must(t, e)
		})
	}
}
func TestProfileValidation(t *testing.T) {
	p := standard()
	p.Algorithm = "unknown"
	if p.validate() == nil {
		t.Fatal("invalid algorithm")
	}
	p.Algorithm = ""
	p.MobileDuty = 101
	if p.validate() == nil {
		t.Fatal("invalid duty")
	}
	p.MobileDuty = 0
	p.MobileBudget = 6000
	if p.validate() == nil {
		t.Fatal("invalid budget")
	}
	p.MobileBudget = 0
	if p.validate() != nil || p.profile().name != algorithm {
		t.Fatal("V1 fallback")
	}
}
