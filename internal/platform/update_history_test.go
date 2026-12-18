package platform

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/pquerna/otp/totp"
)

func TestVersionHistoryAndManualRollback(t *testing.T) {
	a := testApp(t)
	c, secret := ownerFixture(t, a)
	a.updateDir = t.TempDir()
	events := t.TempDir()
	t.Setenv("PROOFGATE_EVENTS", events)
	a.Web = fstest.MapFS{"version.txt": &fstest.MapFile{Data: []byte("v1.11")}}
	set := func(name, data string) { must(t, os.WriteFile(filepath.Join(events, name), []byte(data), 0600)) }
	const source = "upgradejob000001"
	p := updatePlan{Kind: "upgrade", Verified: true, Availability: "available", Enabled: true, Time: "04:15", Next: stamp() + 60, Job: source, Result: "running", Before: "v1.10", Latest: "v1.11", Revision: strings.Repeat("a", 40), Last: stamp() - 45}
	must(t, a.saveUpdate(t.Context(), p, "system", "update.release"))
	dbCopy := filepath.Join(t.TempDir(), "pre.sqlite")
	_, e := a.db.write.Exec("VACUUM INTO ?", dbCopy)
	must(t, e)
	set("events", source+" 100 backup\n"+source+" 110 complete\n")
	set("previous", source+"\n")
	p.Result = "updated"
	must(t, a.saveUpdate(t.Context(), p, "system", "update.result"))
	completed := recordIndependentOperation(t, a, "completed")
	if _, err := a.updateHistory(nil, nil, principal{Role: "reader"}); err != denied {
		t.Fatal("history permission")
	}
	list := func() []updateRecord {
		return parse[struct{ Items []updateRecord }](t, request(a, "GET", "/api/updates/history", nil, "", c)).Items
	}
	entries := list()
	if len(entries) != 1 || entries[0].After != "v1.11" || entries[0].Finished-entries[0].Started < 45 || entries[0].Snapshot != 100 || len(entries[0].Events) != 2 {
		t.Fatal(entries)
	}
	set("events", "another 120 checking\n")
	if len(list()[0].Events) != 2 {
		t.Fatal("check replaced history")
	}
	a.updateSeen = time.Now()
	post := func(id, code string) *httptest.ResponseRecorder {
		return request(a, "POST", "/api/updates/rollback", object{"source": id, "code": code}, "", c)
	}
	if post(source, "").Code == 200 || post("invalid", "").Code == 200 {
		t.Fatal("unauthorized rollback")
	}
	code, e := totp.GenerateCode(secret, time.Now())
	must(t, e)
	_, e = a.db.write.Exec("UPDATE meta SET value=json_set(value,'$.restore',json('true')) WHERE name='security'")
	must(t, e)
	if res := post(source, code); res.Code != 409 || !strings.Contains(res.Body.String(), "approval_required") {
		t.Fatal("approval missing", res.Body.String())
	}
	_, e = a.db.write.Exec("UPDATE approvals SET state='approved',reviewer='second-owner' WHERE action='update.rollback' AND state='pending'")
	must(t, e)
	code, e = totp.GenerateCode(secret, time.Now().Add(30*time.Second))
	must(t, e)
	accepted := parse[struct{ Plan updatePlan }](t, post(source, code)).Plan
	if accepted.Enabled || accepted.Source != source || accepted.RollbackTo != "v1.10" {
		t.Fatal(accepted)
	}
	job := accepted.Job
	w := httptest.NewRecorder()
	a.updateWorker().ServeHTTP(w, httptest.NewRequest("POST", "/poll", nil))
	if w.Body.String() != job+" rollback "+source {
		t.Fatal(w.Body.String())
	}
	oldGen := a.generation()
	stage := filepath.Join(filepath.Dir(a.Data), "trial-"+job, "data")
	must(t, os.MkdirAll(filepath.Join(stage, "db", oldGen), 0700))
	must(t, os.WriteFile(filepath.Join(stage, "ACTIVE"), []byte(oldGen), 0600))
	b, e := os.ReadFile(dbCopy)
	must(t, e)
	must(t, os.WriteFile(filepath.Join(stage, "db", oldGen, "platform.sqlite"), b, 0600))
	_, e = a.db.write.Exec("INSERT INTO meta VALUES('after-upgrade','new-data')")
	must(t, e)
	_, e = a.db.write.Exec("UPDATE users SET name='latest-owner' WHERE role='owner'")
	must(t, e)
	if PrepareVersionRollback(a.Data, job) == nil {
		t.Fatal("accepted live database")
	}
	a.Close()
	if PrepareVersionRollback(a.Data, "../wrong") == nil {
		t.Fatal("invalid job accepted")
	}
	must(t, PrepareVersionRollback(a.Data, job))
	cfg := a.Config
	cfg.Web = fstest.MapFS{"version.txt": &fstest.MapFile{Data: []byte("v1.10")}}
	back, e := Open(cfg)
	must(t, e)
	defer back.Close()
	back.updateDir = a.updateDir
	if back.generation() == oldGen {
		t.Fatal("generation not switched")
	}
	if _, e = back.db.meta("after-upgrade"); e == nil {
		t.Fatal("snapshot not restored")
	}
	s, e := loadSite(back.db.read, demoID)
	must(t, e)
	if _, e = back.issue(t.Context(), s, completed); e == nil || e.Error() != "duplicate_operation" {
		t.Fatalf("snapshot rollback lost independent completion: %v", e)
	}
	if request(back, "GET", "/api/updates", nil, "", c).Code == 200 {
		t.Fatal("old session survived")
	}
	var name string
	must(t, back.db.read.QueryRow("SELECT name FROM users WHERE role='owner'").Scan(&name))
	if name != "latest-owner" {
		t.Fatal("current permissions lost")
	}
	set("events", job+" 122 prepare\n"+job+" 134 reverted\n")
	w = httptest.NewRecorder()
	back.updateWorker().ServeHTTP(w, httptest.NewRequest("POST", "/result/"+job+"/rolledback", nil))
	if w.Code != 204 {
		t.Fatal(w.Body.String())
	}
	data, e := back.updateHistory(nil, httptest.NewRequest("GET", "/api/updates/history", nil), principal{Role: "owner"})
	must(t, e)
	records := data.(object)["items"].([]updateRecord)
	if len(records) != 2 || records[0].Before != "v1.11" || records[0].After != "v1.10" || records[0].Target != "v1.10" || records[1].ID != source {
		t.Fatal(records)
	}
	must(t, back.verifyAudit(t.Context()))
}
