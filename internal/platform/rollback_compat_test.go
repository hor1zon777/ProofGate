package platform

import (
	"io/fs"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/pquerna/otp/totp"
)

func versionAssets(version string) fs.FS {
	return fstest.MapFS{"version.txt": {Data: []byte(version)}}
}

func TestProgramRollback(t *testing.T) {
	a := testApp(t)
	c, secret := ownerFixture(t, a)
	a.Web = versionAssets("v1.11")
	a.updateDir = t.TempDir()
	dir := t.TempDir()
	t.Setenv("PROOFGATE_EVENTS", dir)
	source := random(12)
	prev := updatePlan{Kind: "upgrade", Result: "updated", Before: "v1.10", Latest: "v1.11", Job: source, Last: stamp() - 75}
	must(t, os.WriteFile(filepath.Join(dir, "events"), []byte(source+" 123 backup\n"), 0600))
	must(t, os.WriteFile(filepath.Join(dir, "previous"), []byte(source), 0600))
	must(t, a.archiveUpdate(prev))
	a.updateSeen = time.Now()
	code, e := totp.GenerateCode(secret, time.Now())
	must(t, e)
	post := func(mode string) *httptest.ResponseRecorder {
		return request(a, "POST", "/api/updates/rollback", object{"source": source, "mode": mode, "code": code}, "", c)
	}
	if post("unknown").Code == 200 {
		t.Fatal("unknown mode")
	}
	// A snapshot approval for this exact job must not authorize program mode.
	_, e = a.db.write.Exec("UPDATE meta SET value=json_set(value,'$.restore',json('true')) WHERE name='security'")
	must(t, e)
	_, e = a.db.write.Exec("INSERT INTO approvals(id,applicant,action,target,expires,state) SELECT ?,id,'update.rollback',?,?,'approved' FROM users WHERE role='owner'", random(16), asJSON(object{"operation": "docker.rollback", "id": source, "version": "v1.10", "mode": "snapshot", "snapshot": 123}), stamp()+600)
	must(t, e)
	if res := post("program"); res.Code != 409 || !strings.Contains(res.Body.String(), "approval_required") {
		t.Fatal("approval did not bind mode", res.Body.String())
	}
	_, e = a.db.write.Exec("UPDATE approvals SET state='approved',reviewer='second-owner' WHERE action='update.rollback' AND state='pending'")
	must(t, e)
	code, e = totp.GenerateCode(secret, time.Now().Add(30*time.Second))
	must(t, e)
	plan := parse[struct{ Plan updatePlan }](t, post("program")).Plan
	if plan.Mode != "program" || plan.Enabled {
		t.Fatal(plan)
	}
	worker := a.updateWorker()
	call := func(method, path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		worker.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		return w
	}
	if call("POST", "/poll").Body.String() != plan.Job+" program "+source {
		t.Fatal("wrong worker mode")
	}
	path := "/ready/" + plan.Job + "?source=" + source
	hash, e := RollbackSchema()
	must(t, e)
	if call("GET", path).Code == 200 || call("GET", path+"&mode=program&schema=wrong").Code == 200 || call("GET", path+"&mode=program&schema="+hash).Code != 200 {
		t.Fatal("schema/mode authorization")
	}
	_, e = a.db.write.Exec("INSERT INTO meta VALUES('after-upgrade','must remain')")
	must(t, e)
	generation := a.generation()
	a.Close()
	copyDir := filepath.Join(t.TempDir(), "copy")
	must(t, os.CopyFS(copyDir, os.DirFS(a.Data)))
	assets := versionAssets("v1.10")
	if CheckRollbackData(copyDir, plan.Job, versionAssets("v1.9")) == nil {
		t.Fatal("wrong target accepted")
	}
	must(t, CheckRollbackData(copyDir, plan.Job, assets))
	if CheckRollbackData(copyDir, random(12), assets) == nil {
		t.Fatal("wrong task accepted")
	}
	cfg := a.Config
	cfg.Web = assets
	live, e := Open(cfg)
	must(t, e)
	defer live.Close()
	if v, e := live.db.meta("after-upgrade"); e != nil || v != "must remain" || live.generation() != generation {
		t.Fatal("data was replaced")
	}
	if request(live, "GET", "/api/updates", nil, "", c).Code != 200 {
		t.Fatal("session invalidated")
	}
	live.updateDir = a.updateDir
	w := httptest.NewRecorder()
	live.updateWorker().ServeHTTP(w, httptest.NewRequest("POST", "/result/"+plan.Job+"/rolledback", nil))
	if w.Code != 204 {
		t.Fatal(w.Body.String())
	}
	history := parse[struct{ Items []updateRecord }](t, request(live, "GET", "/api/updates/history", nil, "", c))
	if len(history.Items) != 2 || history.Items[0].Mode != "program" || history.Items[0].After != "v1.10" {
		t.Fatal(history)
	}
	for _, change := range []string{
		"PRAGMA user_version=999",
		"ALTER TABLE users ADD COLUMN unsupported TEXT",
		"UPDATE sites SET policy=json_set(policy,'$.futureField',1)",
		"UPDATE audit SET detail='modified'",
	} {
		t.Run(strings.Fields(change)[0], func(t *testing.T) {
			trial := filepath.Join(t.TempDir(), "test")
			must(t, os.CopyFS(trial, os.DirFS(copyDir)))
			db, e := openDB(filepath.Join(trial, "db", generation, "platform.sqlite"), false)
			must(t, e)
			res, e := db.write.Exec(change)
			must(t, e)
			if strings.HasPrefix(change, "UPDATE") {
				n, e := res.RowsAffected()
				must(t, e)
				if n == 0 {
					t.Fatal("missing fixture")
				}
			}
			must(t, db.close())
			if CheckRollbackData(trial, plan.Job, assets) == nil {
				t.Fatal("unsafe database accepted", change)
			}
		})
	}
}
