package platform

import (
	"database/sql"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	altcha "github.com/altcha-org/altcha-lib-go/v2"
)

func TestAnalyticsCohorts(t *testing.T) {
	a := testApp(t)
	cookie := owner(t, a)
	s, e := loadSite(a.db.read, demoID)
	must(t, e)
	input := demoInput()
	ch, e := a.issue(t.Context(), s, input)
	must(t, e)
	params := ch.(altcha.Challenge).Parameters
	report := object{"method": params.Algorithm, "id": params.Data["id"], "proof": params.Data["measurement"], "device": "mobile", "outcome": "timeout"}
	for range 2 {
		parse[object](t, request(a, "POST", "/v1/observations", report, "", nil))
	}
	type groups map[string][]deviceGroup
	read := func() deviceGroup {
		t.Helper()
		body := parse[groups](t, request(a, "GET", "/api/analysis?section=devices&site=local_demo", nil, "", cookie))
		if len(body["total"]) != 1 {
			t.Fatal(body)
		}
		return body["total"][0]
	}
	if v := read(); v.Timeout != 1 || v.Total != 1 || v.Solved != 0 {
		t.Fatal(v)
	}
	report["proof"] = "invalid"
	if code := request(a, "POST", "/v1/observations", report, "", nil).Code; code != 403 {
		t.Fatal(code)
	}
	proof := solveTest(t, ch.(altcha.Challenge))
	proof.Solution.Time = 250
	proof.agent = describeAgent("Mozilla/5.0 (Linux; Android) Chrome/140 Safari/600")
	token, e := a.solve(t.Context(), proof)
	must(t, e)
	_, e = a.verify(t.Context(), s, verifyBody{input.binding, token.(object)["token"].(string)}, true)
	must(t, e)
	if v := read(); v.Timeout != 0 || v.Solved != 1 || v.Timing["p95"] != float64(250) {
		t.Fatal(v)
	}
	parse[object](t, request(a, "POST", "/api/sites/local_demo/decisions/"+params.Data["id"].(string)+"/review", object{"label": "legitimate"}, "", cookie))
	for _, key := range []string{"business", "risk", "rules"} {
		got := parse[struct{ Items []object }](t, request(a, "GET", "/api/analysis?section="+key+"&action=demo&site=local_demo&version=1", nil, "", cookie))
		if len(got.Items) != 1 || got.Items[0]["normal"] != float64(1) || got.Items[0]["completed"] != float64(1) {
			t.Fatalf("%s: %#v", key, got)
		}
	}
	untouched := parse[groups](t, request(a, "GET", "/api/analysis?section=devices&site=unrelated", nil, "", cookie))
	if len(untouched["total"]) != 0 {
		t.Fatal("unexpected results")
	}
	overview := parse[struct{ Counts map[string]int }](t, request(a, "GET", "/api/dashboard", nil, "", cookie))
	if overview.Counts["reviewed"] != 1 {
		t.Fatal(overview.Counts)
	}
}
func TestClassificationAndPercentiles(t *testing.T) {
	h := histogram{5: 10, 13: 84, 40: 1, 100: 5}
	if h.stats()["p50"] != 13 || h.stats()["p95"] != 40 {
		t.Fatal(h.stats())
	}
	if v := describeAgent("SomeBrowser iPhone CrIOS/78 Safari/23"); v.os != "iOS" || v.browser != "Chrome" {
		t.Fatal(v)
	}
	if v := describeAgent("Windows NT Chrome/138.2 Edg/138"); v.os != "Windows" || v.browser != "Edge" {
		t.Fatal(v)
	}
}
func TestAlertTransitions(t *testing.T) {
	a := testApp(t)
	c := owner(t, a)
	now := stamp()
	cfg := defaultAlerts()
	req := sample{At: now, Free: 30 << 30, Requests: requestTotals{Hits: 50, Denied: 29, Peak: 501}, P95: object{"verify": float64(510)}}
	must(t, a.reconcile(t.Context(), conditions(cfg, req), now))
	must(t, a.reconcile(t.Context(), conditions(cfg, req), now+1))
	type listing struct {
		Items []struct {
			ID          string
			Ack, Closed int64
		}
		Count int
	}
	list := func() listing { return parse[listing](t, request(a, "GET", "/api/alerts", nil, "", c)) }
	v := list()
	if v.Count != 3 || len(v.Items) != 3 {
		t.Fatal(v)
	}
	path := "/api/alerts/" + v.Items[0].ID + "/ack"
	parse[object](t, request(a, "POST", path, object{}, "", c))
	if list().Count != 2 || request(a, "POST", path, object{}, "", c).Code != 409 {
		t.Fatal("acknowledgement did not stick")
	}
	must(t, a.reconcile(t.Context(), map[string]alarm{}, now+2))
	v = list()
	if v.Count != 0 || len(v.Items) != 3 || v.Items[0].Closed == 0 {
		t.Fatal(v)
	}
	must(t, a.reconcile(t.Context(), conditions(cfg, req), now+3))
	v = list()
	if v.Count != 3 || len(v.Items) != 6 {
		t.Fatal(v)
	}
	cfg.CPU = 101
	if request(a, "POST", "/api/alerts/config", cfg, "", c).Code != 400 {
		t.Fatal("invalid configuration accepted")
	}
}
func TestMonitorAndAlertScope(t *testing.T) {
	a := testApp(t)
	viewer := principal{Role: "reader", Site: demoID}
	a.health.track("/v1/siteverify", time.Now(), nil)
	a.health.track("/v1/solutions", time.Now(), wrongProof)
	a.health.track("/v1/challenges", time.Now(), errors.New("test"))
	now := stamp()
	totals := a.health.minute(now)
	if totals.Success != 1 || totals.Denied != 1 || totals.Failures != 1 || totals.Hits != 3 || a.health.minute(now+61).Hits != 0 {
		t.Fatal(totals)
	}
	must(t, a.evaluate(t.Context()))
	must(t, a.evaluate(t.Context()))
	r := httptest.NewRequest("GET", "/api/monitor", nil)
	w := httptest.NewRecorder()
	basic, e := a.monitor(w, r, viewer)
	must(t, e)
	if _, ok := basic.(object)["samples"]; ok {
		t.Fatal("resource data exposed")
	}
	if _, e = a.monitor(w, httptest.NewRequest("GET", "/api/monitor?site=other", nil), viewer); e != denied {
		t.Fatal(e)
	}
	if _, e = a.analysis(w, httptest.NewRequest("GET", "/api/analysis?section=rules&site=other", nil), viewer); e != denied {
		t.Fatal(e)
	}
	if _, e = a.alerts(w, r, viewer); e != denied {
		t.Fatal(e)
	}
	full, e := a.monitor(w, r, principal{Role: "owner"})
	must(t, e)
	body := asJSON(full)
	if !strings.Contains(body, "samples") || len(full.(object)["samples"].([]sample)) != 2 {
		t.Fatal(body)
	}
}
func recordIndependentOperation(t *testing.T, a *App, result string) issueBody {
	t.Helper()
	s, err := loadSite(a.db.read, demoID)
	must(t, err)
	input := demoInput()
	_, err = a.issue(t.Context(), s, input)
	must(t, err)
	must(t, a.db.tx(t.Context(), func(tx *sql.Tx) error {
		return a.independentResult(tx, feedbackBody{
			Site: s.ID, Operation: input.Operation, Event: random(18), Kind: "business", Result: result,
		})
	}))
	return input
}

func TestPostSnapshotOperationsStaySpentWithoutChangingReport(t *testing.T) {
	a := testApp(t)
	backup, e := a.createBackup("manual", "snapshot before transaction")
	must(t, e)
	s, ticket, _ := makeTicket(t, a)
	_, e = a.verify(t.Context(), s, ticket, true)
	must(t, e)
	completed := recordIndependentOperation(t, a, "completed")
	failed := recordIndependentOperation(t, a, "failed")
	var expires int64
	must(t, a.db.read.QueryRow("SELECT created+2592000 FROM flows WHERE operation=? AND verified IS NULL", completed.Operation).Scan(&expires))
	// Simulate a completion recorded before the dual write was introduced.
	_, e = a.db.write.Exec("DELETE FROM spent_operations WHERE operation=?", completed.Operation)
	must(t, e)
	for range 2 {
		must(t, a.restore(backup.ID))
		var total int
		must(t, a.db.read.QueryRow("SELECT count(*) FROM flows").Scan(&total))
		if total != 0 {
			t.Fatal("business row leaked into snapshot")
		}
		s, e = loadSite(a.db.read, demoID)
		must(t, e)
		for _, op := range []string{ticket.Operation, completed.Operation} {
			request := demoInput()
			request.Operation = op
			if _, e = a.issue(t.Context(), s, request); e == nil || e.Error() != "duplicate_operation" {
				t.Fatalf("post-backup operation was reusable: %v", e)
			}
		}
		var retainedUntil int64
		must(t, a.db.read.QueryRow("SELECT expires FROM spent_operations WHERE operation=?", completed.Operation).Scan(&retainedUntil))
		if retainedUntil != expires {
			t.Fatal("restore changed the retention window")
		}
		_, e = a.issue(t.Context(), s, failed)
		must(t, e)
	}
}
func TestMonitoringAlongsideWorkers(t *testing.T) {
	a := testApp(t)
	a.Start()
	cookie := owner(t, a)
	_, e := a.queueBackup("test", "manual", "monitor during backup")
	must(t, e)
	for range 5 {
		parse[object](t, request(a, "GET", "/api/monitor", nil, "", cookie))
		parse[object](t, request(a, "GET", "/api/alerts", nil, "", cookie))
	}
}
