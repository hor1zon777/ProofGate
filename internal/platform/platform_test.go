package platform

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	altcha "github.com/altcha-org/altcha-lib-go/v2"
	"github.com/pquerna/otp/totp"
)

const localOrigin = "http://127.0.0.1:8787"

func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func testApp(t *testing.T) *App {
	t.Helper()
	a, e := Open(Config{Data: filepath.Join(t.TempDir(), "临时 & data"), Origin: localOrigin, Demo: true, Replica: t.TempDir()})
	must(t, e)
	t.Cleanup(a.Close)
	return a
}
func demoInput() issueBody {
	return issueBody{binding: binding{demoID, localOrigin, "demo", random(18)}, Session: random(16), RemoteIP: "127.0.0.1"}
}
func request(a *App, method, path string, body any, secret string, cookie *http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, localOrigin+path, strings.NewReader(asJSON(body)))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", localOrigin)
	r.Header.Set("X-Pow-Request", "1")
	if secret != "" {
		r.Header.Set("Authorization", "Bearer "+secret)
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, r)
	return w
}
func parse[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	if w.Code != 200 {
		t.Fatalf("HTTP %d %s", w.Code, w.Body.String())
	}
	var out T
	must(t, json.Unmarshal(w.Body.Bytes(), &out))
	return out
}
func solveTest(t *testing.T, c altcha.Challenge) proofBody {
	t.Helper()
	solution, e := altcha.SolveChallenge(altcha.SolveChallengeOptions{Challenge: c, DeriveKey: altcha.DeriveKeyPBKDF2(), Timeout: 5 * time.Second})
	must(t, e)
	if solution == nil {
		t.Fatal("solution timed out")
	}
	return proofBody{Challenge: c, Solution: *solution, Device: "mobile"}
}
func makeTicket(t *testing.T, a *App) (site, verifyBody, proofBody) {
	t.Helper()
	s, e := loadSite(a.db.read, demoID)
	must(t, e)
	b := demoInput()
	raw, e := a.issue(t.Context(), s, b)
	must(t, e)
	proof := solveTest(t, raw.(altcha.Challenge))
	token, e := a.solve(t.Context(), proof)
	must(t, e)
	return s, verifyBody{b.binding, token.(object)["token"].(string)}, proof
}
func TestPoWExactlyOnce(t *testing.T) {
	a := testApp(t)
	s, e := loadSite(a.db.read, demoID)
	must(t, e)
	b := demoInput()
	out, e := a.issue(t.Context(), s, b)
	must(t, e)
	proof := solveTest(t, out.(altcha.Challenge))
	var won atomic.Int32
	var token atomic.Value
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			r, e := a.solve(context.Background(), proof)
			if e == nil {
				won.Add(1)
				token.Store(r.(object)["token"])
			} else if !errors.Is(e, wrongProof) {
				t.Error(e)
			}
		})
	}
	wg.Wait()
	if won.Load() != 1 {
		t.Fatalf("tokens %d", won.Load())
	}
	input := verifyBody{b.binding, token.Load().(string)}
	wrong := input
	wrong.Operation = random(18)
	if _, e = a.verify(t.Context(), s, wrong, false); !errors.Is(e, invalidTicket) {
		t.Fatalf("wrong context: %v", e)
	}
	won.Store(0)
	for range 16 {
		wg.Go(func() {
			if _, e := a.verify(context.Background(), s, input, false); e == nil {
				won.Add(1)
			} else if !errors.Is(e, invalidTicket) {
				t.Error(e)
			}
		})
	}
	wg.Wait()
	if won.Load() != 1 {
		t.Fatalf("redemptions %d", won.Load())
	}
}

func owner(t *testing.T, a *App) *http.Cookie {
	link, e := a.Bootstrap(false)
	must(t, e)
	_, token, ok := strings.Cut(link, "#invite=")
	if !ok {
		t.Fatal("missing first setup")
	}
	result := parse[object](t, request(a, "POST", "/api/enroll", object{"token": token}, "", nil))
	otp, e := totp.GenerateCode(result["secret"].(string), time.Now())
	must(t, e)
	w := request(a, "POST", "/api/register", object{"token": token, "password": random(24), "code": otp}, "", nil)
	parse[object](t, w)
	if request(a, "POST", "/api/enroll", object{"token": token}, "", nil).Code == 200 {
		t.Fatal("invitation still active")
	}
	return w.Result().Cookies()[0]
}
func TestSiteIntegration(t *testing.T) {
	a := testApp(t)
	cookie := owner(t, a)
	created := parse[struct {
		Site   site
		Secret string
	}](t, request(a, "POST", "/api/sites", object{"name": "接入方", "origins": []string{"https://portal.example"}, "actions": []string{"login"}}, "", cookie))
	b := issueBody{binding: binding{created.Site.ID, "https://portal.example", "login", random(18)}, Session: random(20), Subject: random(20), RemoteIP: "192.0.2.5"}
	if request(a, "POST", "/v1/challenges", b, "", nil).Code != 403 {
		t.Fatal("challenge requires site credentials")
	}
	ch := parse[altcha.Challenge](t, request(a, "POST", "/v1/challenges", b, created.Secret, nil))
	sol := solveTest(t, ch)
	token := parse[object](t, request(a, "POST", "/v1/solutions", sol, "", nil))
	v := verifyBody{b.binding, token["token"].(string)}
	parse[object](t, request(a, "POST", "/v1/siteverify", v, created.Secret, nil))
	f := object{"site": b.Site, "event": random(18), "operation": b.Operation, "kind": "completed"}
	for range 2 {
		parse[object](t, request(a, "POST", "/v1/feedback", f, created.Secret, nil))
	}
	dash := parse[struct{ Counts map[string]int }](t, request(a, "GET", "/api/dashboard?site="+b.Site, nil, "", cookie))
	for _, k := range []string{"issued", "solved", "verified", "completed"} {
		if dash.Counts[k] != 1 {
			t.Error(k, dash)
		}
	}
	if request(a, "GET", "/api/dashboard", nil, "", nil).Code != 401 {
		t.Error("missing auth")
	}
	if request(a, "POST", "/api/logout", nil, "", cookie).Code != 200 {
		t.Error("logout failed")
	}
	if request(a, "GET", "/api/sites", nil, "", cookie).Code != 401 {
		t.Error("logout did not clear session")
	}
}
func TestDurableLimits(t *testing.T) {
	a := testApp(t)
	s, e := loadSite(a.db.read, demoID)
	must(t, e)
	s.Policy.PerDay = 1
	if _, e = a.db.write.Exec("UPDATE sites SET policy=?", asJSON(s.Policy)); e != nil {
		t.Fatal(e)
	}
	_, e = a.issue(t.Context(), s, demoInput())
	must(t, e)
	if next, e := Open(a.Config); e == nil {
		next.Close()
		t.Fatal("second writer allowed")
	}
	cfg := a.Config
	a.Close()
	next, e := Open(cfg)
	must(t, e)
	defer next.Close()
	_, e = next.issue(t.Context(), s, demoInput())
	if !errors.Is(e, limited) {
		t.Fatalf("expected limit, got %v", e)
	}
}
func TestBackupLifecycle(t *testing.T) {
	a := testApp(t)
	cookie := owner(t, a)
	s, token, proof := makeTicket(t, a)
	archive, e := a.createBackup("manual", "试验")
	must(t, e)
	path := a.backupPath(archive.ID)
	if a.readEntry(archive.ID).Replica != "copied" {
		t.Fatal("replica not confirmed")
	}
	raw, e := os.ReadFile(path)
	must(t, e)
	if bytes.Contains(raw, []byte("SQLite format 3")) {
		t.Fatal("plaintext backup")
	}
	if _, e = a.preview(archive.ID); e != nil {
		t.Fatal(e)
	}
	_, e = a.verify(t.Context(), s, token, false)
	must(t, e)
	_, e = a.db.write.Exec("UPDATE sites SET name='changed',secret_hash='',key_rev=3")
	must(t, e)
	prev := a.generation()
	oldEpoch := a.epoch
	must(t, a.restore(archive.ID))
	if prev == a.generation() || oldEpoch == a.epoch {
		t.Fatal("generation not switched")
	}
	s, e = loadSite(a.db.read, demoID)
	must(t, e)
	if s.Name != "本地体验站" || s.KeyRev != 4 {
		t.Fatal("unexpected configuration", s)
	}
	if _, e = a.verify(t.Context(), s, token, false); !errors.Is(e, invalidTicket) {
		t.Fatal("stale ticket available", e)
	}
	if _, e = a.solve(t.Context(), proof); !errors.Is(e, wrongProof) {
		t.Fatal("old challenge available", e)
	}
	if request(a, "GET", "/api/sites", nil, "", cookie).Code != 401 {
		t.Error("restored session available")
	}
	list, e := a.entries()
	must(t, e)
	if len(list) != 2 {
		t.Fatal("safety backup missing")
	}
	_, v, _ := makeTicket(t, a)
	_, e = a.verify(t.Context(), s, v, false)
	must(t, e)
	target := filepath.Join(t.TempDir(), "new")
	must(t, OfflineRestore(target, path, a.path("master.key")))
	offline, e := Open(Config{Data: target, Origin: localOrigin})
	must(t, e)
	defer offline.Close()
	restored, e := loadSite(offline.db.read, demoID)
	must(t, e)
	if restored.Active {
		t.Fatal("offline copy reactivated site")
	}
	raw[len(raw)-1] ^= 1
	must(t, os.WriteFile(path, raw, 0600))
	before := a.generation()
	if e = a.restore(archive.ID); e == nil || a.generation() != before || a.maintaining.Load() {
		t.Fatal("corrupt archive changed active state")
	}
}
func TestForeignKeyChecks(t *testing.T) {
	a := testApp(t)
	tmp := filepath.Join(t.TempDir(), "bad.sqlite")
	must(t, snapshot(a.db, tmp))
	db, e := sql.Open("sqlite", tmp)
	must(t, e)
	_, e = db.Exec("PRAGMA foreign_keys=OFF; INSERT INTO sessions VALUES('mock','missing',0,0)")
	must(t, e)
	must(t, db.Close())
	if _, e = inspect(tmp); e == nil {
		t.Fatal("missing reference accepted")
	}
}
func TestInterruptedRestore(t *testing.T) {
	a := testApp(t)
	gen := a.generation()
	cfg := a.Config
	a.Close()
	must(t, atomicFile(a.path("SWITCH"), []byte(gen)))
	must(t, atomicFile(a.path("ACTIVE"), []byte(random(16))))
	b, e := Open(cfg)
	must(t, e)
	defer b.Close()
	if b.generation() != gen {
		t.Fatal("failed to recover")
	}
}
