package platform

import (
	"database/sql"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
)

func freshCodes(t *testing.T, a *App, cookie *http.Cookie, secret string) []string {
	t.Helper()
	code, e := totp.GenerateCode(secret, time.Now())
	must(t, e)
	return parse[struct{ Codes []string }](t, request(a, "POST", "/api/security/codes", object{"code": code}, "", cookie)).Codes
}

func TestAccountProfile(t *testing.T) {
	a := testApp(t)
	admin := owner(t, a)
	profile := userProfile{DisplayName: "林悦", Email: "lin@example.com"}
	if request(a, "POST", "/api/profile", profile, "", nil).Code != 401 {
		t.Fatal("unauthenticated profile update allowed")
	}
	parse[userProfile](t, request(a, "POST", "/api/profile", profile, "", admin))
	for _, body := range []object{
		{"email": "invalid"},
		{"displayName": strings.Repeat("字", 65)},
		{"id": "another-account", "email": "test@example.com"},
	} {
		if request(a, "POST", "/api/profile", body, "", admin).Code != 400 {
			t.Fatal("invalid profile accepted")
		}
	}
	session := parse[struct{ User object }](t, request(a, "GET", "/api/session", nil, "", admin))
	if session.User["name"] != "admin" || session.User["displayName"] != profile.DisplayName || session.User["email"] != profile.Email {
		t.Fatal("profile did not preserve account identity")
	}
}

func TestRecoveryAndSessions(t *testing.T) {
	a := testApp(t)
	h, _, e := a.Configure(Deployment{Demo: "auto", Fallback: localOrigin})
	must(t, e)
	b := object{"origin": localOrigin, "name": "admin"}
	secret := enrollSetup(t, h, localOrigin, b)
	w := setupRequest(h, localOrigin, "/api/setup", b)
	cookie := w.Result().Cookies()[0]
	codes := freshCodes(t, a, cookie, secret)
	backup, e := a.createBackup("manual", "before recovery")
	must(t, e)
	var wins atomic.Int32
	var wg sync.WaitGroup
	body := object{"name": "admin", "password": b["password"], "code": codes[0]}
	for range 2 {
		wg.Go(func() {
			if request(a, "POST", "/api/login", body, "", nil).Code == 200 {
				wins.Add(1)
			}
		})
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatal("expected one login", wins.Load())
	}
	data := parse[struct {
		Sessions []struct {
			ID      string
			Current int
		}
		Remaining int
		Alerts    []object
	}](t, request(a, "GET", "/api/security", nil, "", cookie))
	if data.Remaining != 9 || len(data.Sessions) != 2 || len(data.Alerts) == 0 {
		t.Fatal("security state")
	}
	for _, s := range data.Sessions {
		if s.Current == 1 {
			parse[object](t, request(a, "POST", "/api/security/revoke", object{"id": s.ID}, "", cookie))
		}
	}
	if request(a, "GET", "/api/sites", nil, "", cookie).Code != 401 {
		t.Fatal("revoked session")
	}
	must(t, a.restore(backup.ID))
	if request(a, "POST", "/api/login", body, "", nil).Code != 401 {
		t.Fatal("recovery code restored")
	}
}
func TestApprovalBinding(t *testing.T) {
	a := testApp(t)
	admin, secret := ownerFixture(t, a)
	codes := freshCodes(t, a, admin, secret)
	invite := parse[object](t, request(a, "POST", "/api/users/invite", object{"name": "reviewer", "role": "backup", "grants": []string{"approve"}, "code": codes[0]}, "", admin))
	_, token, _ := strings.Cut(invite["link"].(string), "#invite=")
	otp := a.inviteOTP(token)
	code, e := totp.GenerateCode(otp, time.Now().Add(-30*time.Second))
	must(t, e)
	reg := request(a, "POST", "/api/register", object{"password": random(16), "token": token, "code": code}, "", nil)
	parse[object](t, reg)
	reviewer := reg.Result().Cookies()[0]
	parse[object](t, request(a, "POST", "/api/security/settings", object{"settings": securityPolicy{30, 8, "192.0.2.0/24", true, true}, "code": codes[1]}, "", admin))
	var p principal
	must(t, a.db.read.QueryRow("SELECT id,name FROM users WHERE role='owner'").Scan(&p.ID, &p.Name))
	count := 0
	attempt := func(target string) error {
		return a.approved(t.Context(), p, "restore", target, func(*sql.Tx) error { count++; return nil })
	}
	if attempt("one") == nil {
		t.Fatal("missing consent")
	}
	var id string
	must(t, a.db.read.QueryRow("SELECT id FROM approvals").Scan(&id))
	approve := func(cookie *http.Cookie, code string) int {
		return request(a, "POST", "/api/security/approve", object{"id": id, "result": "approved", "code": code}, "", cookie).Code
	}
	if approve(admin, codes[2]) == 200 {
		t.Fatal("self approval")
	}
	code, e = totp.GenerateCode(otp, time.Now())
	must(t, e)
	if approve(reviewer, code) != 200 || attempt("two") == nil || attempt("one") != nil || attempt("one") == nil || count != 1 {
		t.Fatal("approval not bound to one execution", count)
	}
	var state string
	must(t, a.db.read.QueryRow("SELECT state FROM approvals WHERE id=?", id).Scan(&state))
	if state != "used" {
		t.Fatal(state)
	}
	if _, e = a.db.write.Exec("UPDATE meta SET value=? WHERE name='security'", asJSON(securityPolicy{30, 8, "10.0.0.0/8", true, true})); e != nil {
		t.Fatal(e)
	}
	if request(a, "GET", "/api/sites", nil, "", admin).Code != 403 {
		t.Fatal("network restriction")
	}
}
