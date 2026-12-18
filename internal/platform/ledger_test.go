package platform

import (
	altcha "github.com/altcha-org/altcha-lib-go/v2"
	"testing"
	"time"
)

func TestLedgerAndMatureWindow(t *testing.T) {
	a := testApp(t)
	cookie := owner(t, a)
	v := parse[struct {
		Site   site
		Secret string
	}](t, request(a, "POST", "/api/sites", object{"name": "ledger", "origins": []string{localOrigin}, "actions": []string{"contact"}}, "", cookie))
	id := v.Site.ID
	input := demoInput()
	input.Site = id
	input.Action = "contact"
	ch := parse[altcha.Challenge](t, request(a, "POST", "/v1/challenges", input, v.Secret, nil))
	p := ch.Parameters
	flow := dataString(p.Data, "id")
	parse[object](t, request(a, "POST", "/v1/observations", object{"method": p.Algorithm, "id": flow, "proof": p.Data["measurement"], "device": "mobile", "outcome": "unsupported"}, "", nil))
	report := func() object {
		t.Helper()
		return parse[struct{ Items []object }](t, request(a, "GET", "/api/analysis?section=experiments&site="+id+"&action=contact&version=1", nil, "", cookie)).Items[0]
	}
	mature := func() results {
		t.Helper()
		return parse[struct{ Items []comparison }](t, request(a, "GET", "/api/analysis?section=experiments&window=mature&site="+id, nil, "", cookie)).Items[0].After
	}
	if report()["pending"] != 1.0 || mature().Sample != 0 {
		t.Fatal("wrong live/mature boundary")
	}
	_, err := a.db.write.Exec("UPDATE decisions SET at=at-7200 WHERE id=?", flow)
	must(t, err)
	_, err = a.db.write.Exec("UPDATE flows SET created=created-7200 WHERE id=?", flow)
	must(t, err)
	refresh := func() {
		t.Helper()
		expected := asJSON(report())
		must(t, a.db.refreshReports(t.Context(), 12))
		if got := asJSON(report()); got != expected {
			t.Fatal("rollup mismatch", got, expected)
		}
	}
	refresh()
	post := func(body object, want int) {
		t.Helper()
		body["site"] = id
		body["operation"] = input.Operation
		w := request(a, "POST", "/v1/feedback", body, v.Secret, nil)
		if w.Code != want {
			t.Fatalf("want %d got %d: %s", want, w.Code, w.Body)
		}
	}
	done := object{"kind": "business", "result": "completed", "event": random(18)}
	post(done, 200)
	post(done, 200)
	post(object{"kind": "business", "result": "unknown", "event": random(18)}, 200)
	post(object{"kind": "business", "result": "failed", "event": random(18)}, 409)
	post(object{"kind": "completed", "event": random(18)}, 404)
	if result := report(); result["completed"] != 1.0 || result["verified"] != 0.0 || result["pending"] != 0.0 || result["alternative"] != 1.0 {
		t.Fatal(result)
	}
	var n int
	must(t, a.db.read.QueryRow("SELECT count(*) FROM flows f JOIN outcomes o ON o.flow=f.id WHERE f.id=? AND f.solved IS NULL AND f.verified IS NULL AND f.ticket IS NULL AND o.outcome='unsupported'", flow).Scan(&n))
	if n != 1 {
		t.Fatal("business result changed original PoW")
	}
	must(t, a.db.read.QueryRow(`SELECT count(*) FROM spent_operations s JOIN flows f
 ON s.site=f.site AND s.operation=f.operation WHERE f.id=? AND s.expires=f.created+2592000`, flow).Scan(&n))
	if n != 1 {
		t.Fatal("old rollback images cannot recover the independent completion")
	}
	refresh()
	review := func(label, previous string) {
		parse[object](t, request(a, "POST", "/api/sites/"+id+"/decisions/"+flow+"/review", object{"label": label, "previous": previous}, "", cookie))
	}
	review("legitimate", "")
	if m := mature(); m.Completed != 1 || m.AllCompleted != 1 || m.Alternative != 1 || m.Pending != 0 || m.NormalIssued != 1 || report()["normalCompleted"] != 1.0 {
		t.Fatal(m)
	}
	refresh()
	review("", "legitimate")
	if report()["normalCompleted"] != 0.0 {
		t.Fatal("stale review")
	}
	refresh()
	lookup := func(body object) object {
		body["site"] = id
		return parse[object](t, request(a, "POST", "/api/reconciliation", body, "", cookie))
	}
	day := time.Now().UTC().Add(-2 * time.Hour).Format("2006-01-02")
	summary := func() object { return lookup(object{"date": day, "action": "contact"})["items"].([]any)[0].(object) }
	if summary()["missing"] != 1.0 {
		t.Fatal("expected unsettled")
	}
	first, second := random(18), random(18)
	original := object{"event": first, "kind": "cost", "smsMicros": 50000, "computeMicros": 100, "otherMicros": 0}
	fix := object{"event": second, "previous": first, "kind": "adjust", "smsMicros": 48000, "computeMicros": 100, "otherMicros": 0}
	post(fix, 409)
	post(original, 200)
	post(original, 200)
	if summary()["missing"] != 0.0 || report()["costCoverage"] != 1.0 {
		t.Fatal("late charge")
	}
	refresh()
	// Mirror a legacy invoice: no revision is stored until its first correction.
	_, err = a.db.write.Exec("DELETE FROM cost_revisions WHERE flow=?", flow)
	must(t, err)
	if len(lookup(object{"operation": input.Operation})["history"].([]any)) != 1 {
		t.Fatal("legacy invoice lookup")
	}
	post(fix, 200)
	post(fix, 200)
	post(original, 200)
	fix["event"] = random(18)
	post(fix, 409)
	fix["previous"] = second
	fix["smsMicros"] = 47000
	post(fix, 200)
	if report()["smsMicros"] != 47000.0 || summary()["sms"] != 47000.0 {
		t.Fatal("wrong corrected total")
	}
	refresh()
	history := lookup(object{"operation": input.Operation})["history"].([]any)
	if len(history) != 3 || history[0].(object)["sms"] != 50000.0 || history[2].(object)["previous"] != second {
		t.Fatal(history)
	}
	must(t, a.db.read.QueryRow("SELECT count(*) FROM audit WHERE action='cost.adjust' AND site=?", id).Scan(&n))
	if n != 2 {
		t.Fatal("adjustment audit count", n)
	}
	must(t, a.verifyAudit(t.Context()))
	for _, status := range []string{"failed", "abandoned", "unknown"} {
		input.Operation = random(18)
		parse[altcha.Challenge](t, request(a, "POST", "/v1/challenges", input, v.Secret, nil))
		post(object{"kind": "business", "result": status, "event": random(18)}, 200)
	}
	if got := report(); got["failed"] != 1.0 || got["abandoned"] != 1.0 || got["pending"] != 1.0 || got["completed"] != 1.0 {
		t.Fatal(got)
	}
	post(object{"kind": "business", "result": "completed", "event": random(18)}, 200)
	if got := report(); got["pending"] != 0.0 || got["completed"] != 2.0 {
		t.Fatal(got)
	}
	refresh()
	_, err = a.db.write.Exec("UPDATE users SET role='reader',site=?", demoID)
	must(t, err)
	if request(a, "POST", "/api/reconciliation", object{"site": id, "operation": input.Operation}, "", cookie).Code != 403 {
		t.Fatal("cross site access")
	}
}
