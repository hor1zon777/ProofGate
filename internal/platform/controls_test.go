package platform

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
)

func TestQuotaChangesAndExpiry(t *testing.T) {
	a := testApp(t)
	now := time.Date(2026, 12, 13, 23, 59, 58, 0, time.UTC)
	check := func(now time.Time, want string, capacity int) {
		t.Helper()
		must(t, a.db.tx(t.Context(), func(tx *sql.Tx) error {
			_, rule, e := checkQuotas(tx, []quota{{"daily", capacity, 86400, "day"}, {"session", 2, 60, "session"}}, now)
			if rule != want {
				t.Fatalf("rule %q, wanted %q", rule, want)
			}
			return e
		}))
	}
	check(now, "", 10)
	check(now, "day", 1)
	check(now, "", 3)
	check(now, "session", 3)
	check(now.Add(time.Minute), "", 1)
	check(now.Add(time.Minute), "day", 1)
}

func TestRiskDecisions(t *testing.T) {
	a := testApp(t)
	s, e := loadSite(a.db.read, demoID)
	must(t, e)
	s.Policy.PerSession = 4
	s.Policy.StepUp = 70
	s.Policy.Boost = 40
	body := demoInput()
	assess := func(expect string) {
		t.Helper()
		must(t, a.db.tx(t.Context(), func(tx *sql.Tx) error {
			d, e := a.assess(tx, s, body)
			if e != nil {
				return e
			}
			if d.Rule != expect {
				t.Fatalf("got %s, expected %s", d.Rule, expect)
			}
			return nil
		}))
	}
	assess("baseline")
	assess("baseline")
	assess("boost")
	assess("step_up")
	assess("session")
	body = demoInput()
	s.Policy.Rollout = 0
	assess("baseline")
	assess("baseline")
	assess("observe")
	assess("observe")
	assess("session")
	body = demoInput()
	s.Policy.Cooldown = 60
	assess("baseline")
	assess("cooldown")
}

func TestExpirationAndPolicyBinding(t *testing.T) {
	a := testApp(t)
	s, token, proof := makeTicket(t, a)
	if _, e := a.db.write.Exec("UPDATE flows SET deadline=? WHERE site=?", stamp()-1, s.ID); e != nil {
		t.Fatal(e)
	}
	if _, e := a.verify(t.Context(), s, token, false); e != invalidTicket {
		t.Fatalf("expired token: %v", e)
	}
	malformed := proof
	malformed.Challenge.Parameters.Cost++
	if _, e := a.solve(t.Context(), malformed); e != wrongProof {
		t.Fatal(e)
	}
	s, token, _ = makeTicket(t, a)
	_, e := a.db.write.Exec("UPDATE sites SET version=version+1")
	must(t, e)
	if _, e = a.verify(t.Context(), s, token, false); e != denied {
		t.Fatal(e)
	}
	s, e = loadSite(a.db.read, demoID)
	must(t, e)
	if _, e = a.verify(t.Context(), s, token, false); e != invalidTicket {
		t.Fatal(e)
	}
}

func TestBanAppliesToInFlightOperation(t *testing.T) {
	a := testApp(t)
	s, v, _ := makeTicket(t, a)
	b := a.subject(s.ID, "ip", "127.0.0.1")
	_, e := a.db.write.Exec("INSERT INTO bans VALUES(?,?,?,?,?,?,?)", random(16), s.ID, "ip", b, stamp()+30, "", stamp())
	must(t, e)
	if _, e = a.verify(t.Context(), s, v, false); e != invalidTicket {
		t.Fatal(e)
	}
	if _, e = a.issue(t.Context(), s, demoInput()); e != denied {
		t.Fatal(e)
	}
}

func TestMemberBoundaries(t *testing.T) {
	a := testApp(t)
	link, e := a.Bootstrap(false)
	must(t, e)
	_, token, _ := strings.Cut(link, "#invite=")
	now := time.Now()
	auth := func(token string, offset int) string {
		t.Helper()
		code, e := totp.GenerateCode(a.inviteOTP(token), now.Add(time.Duration(offset)*30*time.Second))
		must(t, e)
		return code
	}
	register := func(token string) *http.Cookie {
		t.Helper()
		req := request(a, "POST", "/api/register", object{"token": token, "password": random(20), "code": auth(token, -1)}, "", nil)
		parse[object](t, req)
		return req.Result().Cookies()[0]
	}
	admin := register(token)
	body := object{"name": "reader1", "role": "reader", "site": demoID, "code": auth(token, 0)}
	invitation := parse[object](t, request(a, "POST", "/api/users/invite", body, "", admin))
	_, newToken, _ := strings.Cut(invitation["link"].(string), "#invite=")
	user := register(newToken)
	if request(a, "GET", "/api/dashboard?site="+demoID, nil, "", user).Code != 200 {
		t.Fatal("no own dashboard")
	}
	for _, endpoint := range []string{"dashboard?site=other", "events?site=other", "sites/other/history", "audit", "backups", "users"} {
		if r := request(a, "GET", "/api/"+endpoint, nil, "", user); r.Code != 403 {
			t.Fatalf("%s should require permission; status %d", endpoint, r.Code)
		}
	}
	if r := request(a, "POST", "/api/sites/"+demoID, object{}, "", user); r.Code != 403 {
		t.Fatal("reader has edit permission")
	}
	body["name"] = "backup1"
	if r := request(a, "POST", "/api/users/invite", body, "", admin); r.Code != 400 {
		t.Fatal("OTP reuse")
	}
	body["role"] = "backup"
	body["code"] = auth(token, 1)
	invitation = parse[object](t, request(a, "POST", "/api/users/invite", body, "", admin))
	_, newToken, _ = strings.Cut(invitation["link"].(string), "#invite=")
	backupUser := register(newToken)
	if request(a, "GET", "/api/backups", nil, "", backupUser).Code != 200 {
		t.Fatal("no list access")
	}
	for _, path := range []string{"backups", "backups/" + random(16) + "/restore", "backups/" + random(16) + "/export", "backups/plan"} {
		if r := request(a, "POST", "/api/"+path, object{}, "", backupUser); r.Code != 403 {
			t.Fatalf("unexpected permission on %s", path)
		}
	}
}

func TestOriginsAndDemoIsolation(t *testing.T) {
	for _, v := range []string{"http://127.0.0.1:9000", "https://portal.example", "http://[::1]:3000"} {
		if !validOrigin(v) {
			t.Error(v)
		}
	}
	for _, v := range []string{"*", "https://example.com/path", "http://public.example", "https://example.com?test", "https://example.com:443", "https://example.com:99999"} {
		if validOrigin(v) {
			t.Error(v)
		}
	}
	a, e := Open(Config{Data: t.TempDir(), Origin: localOrigin, AdminOrigin: "http://localhost:9090"})
	must(t, e)
	defer a.Close()
	if request(a, "GET", "/api/session", nil, "", nil).Code != 404 {
		t.Fatal("admin visible on public host")
	}
	if request(a, "POST", "/demo/challenge", object{}, "", nil).Code != 404 {
		t.Fatal("demo must be opt-in")
	}
	r := httptest.NewRequest("POST", a.AdminOrigin+"/api/logout", strings.NewReader("{}"))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", localOrigin)
	r.Header.Set("X-Pow-Request", "1")
	res := httptest.NewRecorder()
	a.Handler().ServeHTTP(res, r)
	if res.Code != 403 {
		t.Fatal("mismatched origin")
	}
}

func TestArchiveFormats(t *testing.T) {
	original := bytes.Repeat([]byte("payload"), blockSize/3)
	info := archiveInfo{random(16), random(12), stamp(), "manual", "", int64(len(original)), schemaVersion, 1}
	var out bytes.Buffer
	key := bytesN(32)
	must(t, writeArchive(&out, key, info, bytes.NewReader(original)))
	check := func(raw, key []byte) error {
		stream := bytes.NewReader(raw)
		env, box, e := readHeader(stream, key)
		if e != nil {
			return e
		}
		var dst bytes.Buffer
		if e = transferChunks(&dst, stream, env, box, false); e != nil {
			return e
		}
		if !bytes.Equal(original, dst.Bytes()) {
			t.Fatal("roundtrip mismatch")
		}
		return nil
	}
	content := out.Bytes()
	must(t, check(content, key))
	if check(content, bytesN(32)) == nil {
		t.Fatal("wrong key accepted")
	}
	for _, sample := range [][]byte{content[:3], content[:len(content)-1], append(bytes.Clone(content), 0)} {
		if check(sample, key) == nil {
			t.Fatal("incomplete or appended content accepted")
		}
	}
	for _, i := range []int{15, blockSize, len(content) - 1} {
		altered := bytes.Clone(content)
		altered[i] ^= 1
		if check(altered, key) == nil {
			t.Fatal("altered archive accepted")
		}
	}
}

func TestPlanAndPruning(t *testing.T) {
	a := testApp(t)
	p := defaultPlan()
	now := time.Date(2026, 1, 10, 20, 0, 0, 0, time.UTC)
	last, next, e := p.window(now)
	must(t, e)
	if last != now.Add(-time.Hour).Unix() || next != now.Add(23*time.Hour).Unix() {
		t.Fatal(last, next)
	}
	p.Every = 6
	p.Daily = 1
	p.Weekly = 0
	_, next, e = p.window(now)
	must(t, e)
	if next != now.Add(5*time.Hour).Unix() {
		t.Fatal("wrong interval")
	}
	p.Zone = "unknown zone"
	if _, _, e = p.window(now); e == nil {
		t.Fatal("invalid zone")
	}
	p.Zone = "Asia/Shanghai"
	manual, e := a.createBackup("manual", "keep")
	must(t, e)
	pinned, e := a.createBackup("auto", "pin")
	must(t, e)
	flags := a.flags(pinned.ID)
	flags.Pinned = true
	must(t, a.saveFlags(pinned.ID, flags))
	for range 3 {
		_, e = a.createBackup("auto", "auto")
		must(t, e)
	}
	must(t, a.prune(p))
	items, e := a.entries()
	must(t, e)
	if len(items) != 3 || a.readEntry(manual.ID).Broken || !a.readEntry(pinned.ID).Pinned {
		t.Fatal("incorrect retention", items)
	}
	p.Since = 1
	_, e = a.db.write.Exec("UPDATE meta SET value=? WHERE name='schedule'", asJSON(p))
	must(t, e)
	a.scheduled(t.Context())
	a.workers.Wait()
	last = a.lastAuto()
	if last < stamp()-10 {
		t.Fatal("missed backup not caught up")
	}
	a.scheduled(t.Context())
	a.workers.Wait()
	if a.lastAuto() != last || len(a.recentJobs()) < 1 {
		t.Fatal("unexpected scheduling state")
	}
}

func TestRollbackAndSafety(t *testing.T) {
	a := testApp(t)
	_, _, _ = makeTicket(t, a)
	prev := a.generation()
	must(t, atomicFile(a.path("SWITCH"), []byte(prev)))
	must(t, a.db.close())
	if e := a.switchTo(random(16), true); e == nil {
		t.Fatal("unavailable candidate opened")
	}
	must(t, a.switchTo(prev, false))
	if a.generation() != prev {
		t.Fatal("previous db missing")
	}
	if _, e := os.Stat(a.path("SWITCH")); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("pending journal")
	}
	must(t, checkIntegrity(a.db.read))
	file, e := a.createBackup("manual", "")
	must(t, e)
	if OfflineRestore(a.Data, a.backupPath(file.ID), a.path("master.key")) == nil {
		t.Fatal("existing directory reused")
	}
	fkey := filepath.Join(t.TempDir(), "test.key")
	must(t, os.WriteFile(fkey, bytesN(32), 0600))
	if OfflineRestore(filepath.Join(t.TempDir(), "new"), a.backupPath(file.ID), fkey) == nil {
		t.Fatal("incorrect key accepted")
	}
}

func TestBackupWhileWriting(t *testing.T) {
	a := testApp(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		for i := 0; i < 60; i++ {
			e := a.db.tx(ctx, func(tx *sql.Tx) error { return audit(tx, "test", "", "snapshot", i) })
			if e != nil {
				done <- e
				return
			}
		}
		done <- nil
	}()
	info, e := a.createBackup("manual", "concurrent")
	must(t, e)
	must(t, <-done)
	_, e = a.preview(info.ID)
	must(t, e)
}
