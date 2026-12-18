package platform

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/pquerna/otp/totp"
)

func TestUpdateSocket(t *testing.T) {
	a := testApp(t)
	path := filepath.Join(t.TempDir(), "u.sock")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	must(t, a.startUpdateSocket(ctx, path))
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", path)
	}}
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, Timeout: 3 * time.Second}
	r, e := client.Post("http://localhost/poll", "text/plain", nil)
	must(t, e)
	r.Body.Close()
	if r.StatusCode != 204 {
		t.Fatal(r.Status)
	}
	r, e = client.Get("http://localhost/healthz")
	must(t, e)
	r.Body.Close()
	if r.StatusCode != 200 {
		t.Fatal(r.Status)
	}
}

func TestUpdateSchedule(t *testing.T) {
	now := time.Date(2026, 12, 31, 16, 5, 0, 0, time.UTC)
	p := updatePlan{Enabled: true, Time: "00:06"}
	must(t, p.schedule(now))
	if p.Next != now.Add(time.Minute).Unix() {
		t.Fatal(p)
	}
	must(t, p.schedule(now.Add(time.Minute)))
	if p.Next != now.Add(24*time.Hour+time.Minute).Unix() {
		t.Fatal(p)
	}
	p.Enabled = false
	must(t, p.schedule(now))
	if p.Next != 0 {
		t.Fatal(p)
	}
	for _, p.Time = range []string{"", "4:15", "24:00", "04:60", "04:15:00", "* * * * *"} {
		if p.schedule(now) == nil {
			t.Fatal(p)
		}
	}
}

func TestUpgradeEventsAndRollback(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PROOFGATE_EVENTS", dir)
	a := testApp(t)
	cookie := owner(t, a)
	p := updatePlan{Enabled: true, Next: stamp() + 100, Time: "03:00"}
	p.start("auto", time.Now())
	p.Verified, p.Availability = true, "available"
	must(t, a.saveUpdate(t.Context(), p, "system", "update.check"))
	events := "another 100 building\n" + p.Job + " 101 checking\n" + p.Job + " 102 raw text secret\n" + p.Job + " 103 built\n" + p.Job + " 104 backup"
	must(t, os.WriteFile(filepath.Join(dir, "events"), []byte(events), 0600))
	s := parse[struct{ Events []updateEvent }](t, request(a, "GET", "/api/updates", nil, "", cookie))
	if len(s.Events) != 2 || s.Events[1].Code != "built" || s.Events[0].At != 101 {
		t.Fatal(s)
	}
	worker := a.updateWorker()
	call := func(method, path string) int {
		w := httptest.NewRecorder()
		worker.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		return w.Code
	}
	if updateHeld() || call("GET", "/probe/"+p.Job) == 200 {
		t.Fatal("probe accepted without hold")
	}
	must(t, os.WriteFile(filepath.Join(dir, "hold"), []byte(p.Job), 0600))
	a.updateHold.Store(updateHeld())
	if request(a, "GET", "/api/updates", nil, "", cookie).Code != 200 || request(a, "GET", "/api/updates", nil, "", nil).Code == 200 ||
		request(a, "GET", "/healthz", nil, "", nil).Code != 503 || request(a, "POST", "/api/updates/check", object{}, "", cookie).Code != 503 {
		t.Fatal("during cutover only owners may access the read-only progress API")
	}
	if call("GET", "/probe/"+p.Job) != 200 || call("GET", "/probe/wrong") == 200 || call("GET", "/healthz") == 200 {
		t.Fatal("candidate isolation")
	}
	a.updateHold.Store(false)
	if call("POST", "/result/"+p.Job+"/rolledback") != 204 {
		t.Fatal("rollback report")
	}
	p, e := a.updatePlan()
	must(t, e)
	if p.Enabled || p.Next != 0 || p.Result != "rolledback" {
		t.Fatal(p)
	}
}

func TestUpdateControl(t *testing.T) {
	a := testApp(t)
	cookie, secret := ownerFixture(t, a)
	const path = "/api/updates"
	type status struct {
		Online bool
		Plan   updatePlan
	}
	get := func() status { return parse[status](t, request(a, "GET", path, nil, "", cookie)) }
	if s := get(); s.Online || s.Plan.Enabled || s.Plan.Time != "04:15" {
		t.Fatal(s)
	}
	for _, method := range []string{"GET", "POST"} {
		if _, err := a.updates(nil, httptest.NewRequest(method, path, nil), principal{Role: "backup", Grants: "plan"}); err != denied {
			t.Fatal(err)
		}
	}
	if request(a, "POST", "/poll", nil, "", cookie).Code == 200 {
		t.Fatal("worker route exposed")
	}
	if request(a, "GET", path, nil, "", nil).Code == 200 {
		t.Fatal("missing session")
	}
	post := func(enabled bool, clock, code string) *httptest.ResponseRecorder {
		return request(a, "POST", path, object{"enabled": enabled, "time": clock, "code": code}, "", cookie)
	}
	if post(true, "04:30", "").Code == 200 {
		t.Fatal("enabled offline")
	}
	worker := a.updateWorker()
	call := func(method, url string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		worker.ServeHTTP(w, httptest.NewRequest(method, url, nil))
		return w
	}
	poll := func() string {
		w := call("POST", "/poll")
		if w.Code != 200 && w.Code != 204 {
			t.Fatal(w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	if poll() != "" || !get().Online {
		t.Fatal("worker presence")
	}
	if post(true, "04:30", "").Code == 200 || post(true, "23:60", "").Code == 200 {
		t.Fatal("validation")
	}
	otp := func(offset int) string {
		v, e := totp.GenerateCode(secret, time.Now().Add(time.Duration(offset)*30*time.Second))
		must(t, e)
		return v
	}
	parse[status](t, post(true, "04:30", otp(0)))
	plan := get().Plan
	if !plan.Enabled || plan.Time != "04:30" || plan.Next <= stamp() || poll() != "" {
		t.Fatal(plan)
	}
	due := func(at int64) {
		plan.Next = at
		_, e := a.db.write.Exec("UPDATE meta SET value=? WHERE name='docker-updates'", asJSON(plan))
		must(t, e)
	}
	due(stamp() - 120)
	if poll() != "" || get().Plan.Result != "missed" {
		t.Fatal("outside maintenance window")
	}
	due(stamp())
	job := poll()
	if job == "" || poll() != "" || get().Plan.Result != "running" {
		t.Fatal("expected one job")
	}
	if call("POST", "/release/"+job+"/v1.11/"+strings.Repeat("a", 40)+"/available").Code != 204 {
		t.Fatal("release")
	}
	if call("GET", "/ready/"+job).Code != http.StatusOK {
		t.Fatal("not ready")
	}
	a.jobs.current.Status = "running"
	if call("GET", "/ready/"+job).Code == 200 {
		t.Fatal("backup in progress")
	}
	a.jobs.current.Status = ""
	if call("POST", "/result/0/updated").Code == 204 {
		t.Fatal("wrong id")
	}
	if call("POST", "/result/"+job+"/updated").Code != 204 || get().Plan.Result != "updated" {
		t.Fatal("missing result")
	}
	if call("POST", "/result/"+job+"/failed").Code == 204 {
		t.Fatal("duplicate result")
	}
	a.updateSeen = time.Time{}
	parse[status](t, post(false, "04:30", otp(1)))
	if s := get(); s.Plan.Enabled || s.Plan.Next != 0 || s.Plan.Result != "updated" {
		t.Fatal(s)
	}
	due(stamp())
	if poll() == "" {
		t.Fatal("expected new job")
	}
	call("POST", "/poll?resume")
	if get().Plan.Result != "failed" {
		t.Fatal("interrupted worker")
	}
	call("POST", "/poll?pending")
	if s := get(); s.Plan.Result != "blocked" || s.Plan.Enabled || s.Plan.Next != 0 {
		t.Fatal(s)
	}
	if poll() != "" || get().Plan.Result != "failed" || get().Plan.Enabled {
		t.Fatal("clearing a pending marker must not resume the schedule")
	}
}

func TestManualUpdate(t *testing.T) {
	a := testApp(t)
	cookie, secret := ownerFixture(t, a)
	a.Web = fstest.MapFS{"version.txt": &fstest.MapFile{Data: []byte("v1.10")}}
	worker := a.updateWorker()
	call := func(method, path, body string, expected int) string {
		t.Helper()
		w := httptest.NewRecorder()
		worker.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		if w.Code != expected {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	post := func(action string, body object) *httptest.ResponseRecorder {
		return request(a, "POST", "/api/updates/"+action, body, "", cookie)
	}
	type status struct {
		Current string
		Plan    updatePlan
	}
	get := func() status { return parse[status](t, request(a, "GET", "/api/updates", nil, "", cookie)) }
	if get().Current != "v1.10" || post("check", object{}).Code == 200 {
		t.Fatal("offline")
	}
	if _, err := a.manualUpdate(nil, nil, principal{Role: "operator"}); err != denied {
		t.Fatal("non-owner")
	}
	call("POST", "/poll", "", 204)
	rev := strings.Repeat("b", 40)
	release := "/v1.11/" + rev + "/available"
	notes := "- 修复显示问题\n- <script>untrusted</script>"
	for attempt := range 2 {
		check := parse[status](t, post("check", object{})).Plan
		if check.Enabled || check.Result != "queued" || post("check", object{}).Code != 409 {
			t.Fatal(check)
		}
		if call("POST", "/poll", "", 200) != check.Job+" check" {
			t.Fatal("check action")
		}
		call("POST", "/release/"+check.Job+release, notes, 204)
		call("GET", "/ready/"+check.Job, "", http.StatusServiceUnavailable)
		call("POST", "/result/"+check.Job+"/checked", "", 204)
		if p := get().Plan; p.Latest != "v1.11" || p.Notes != notes || p.Result != "available" || p.Enabled {
			t.Fatal(p)
		}
		if post("upgrade", object{"tag": "v1.11", "revision": rev}).Code == 200 {
			t.Fatal("missing MFA")
		}
		code, e := totp.GenerateCode(secret, time.Now().Add(time.Duration(attempt)*30*time.Second))
		must(t, e)
		if post("upgrade", object{"tag": "v1.12", "revision": rev, "code": code}).Code == 200 {
			t.Fatal("unapproved target")
		}
		upgrade := parse[status](t, post("upgrade", object{"tag": "v1.11", "revision": rev, "code": code})).Plan
		if call("POST", "/poll", "", 200) != upgrade.Job+" upgrade" {
			t.Fatal("upgrade action")
		}
		if attempt == 0 {
			call("POST", "/release/"+upgrade.Job+"/v1.11/"+strings.Repeat("c", 40)+"/available", notes, 409)
			call("POST", "/result/"+upgrade.Job+"/failed", "", 204)
			if get().Plan.Result != "changed" {
				t.Fatal("changed target not reported")
			}
			continue
		}
		call("POST", "/release/"+upgrade.Job+release, notes, 204)
		call("GET", "/ready/"+upgrade.Job, "", 200)
		call("POST", "/result/"+upgrade.Job+"/updated", "", 204)
	}
	if p := get().Plan; p.Enabled || p.Next != 0 || p.Result != "updated" {
		t.Fatal(p)
	}
}
