package platform

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
)

func trustFixture(t *testing.T) (*App, string, string, *http.Cookie) {
	t.Helper()
	a := testApp(t)
	h, _, err := a.Configure(Deployment{Demo: "auto", Fallback: localOrigin})
	must(t, err)
	body := object{"origin": localOrigin, "name": "admin"}
	secret := enrollSetup(t, h, localOrigin, body)
	w := setupRequest(h, localOrigin, "/api/setup", body)
	parse[object](t, w)
	code, err := totp.GenerateCode(secret, time.Now())
	must(t, err)
	return a, body["password"].(string), code, w.Result().Cookies()[0]
}

func TestTrustedDeviceLoginAndReauthentication(t *testing.T) {
	a, password, code, initial := trustFixture(t)
	body := object{"name": "admin", "password": password, "trustDevice": true}
	login := func(want int, cookies ...*http.Cookie) []*http.Cookie {
		t.Helper()
		w := request(a, "POST", "/api/login", body, "", cookies...)
		if w.Code != want {
			t.Fatalf("login returned %d, want %d", w.Code, want)
		}
		return w.Result().Cookies()
	}
	if len(login(401)) != 0 {
		t.Fatal("cookie issued without second factor")
	}
	body["code"] = code
	cookies := login(200)
	session, device := cookies[0], cookies[1]
	if !device.HttpOnly || device.SameSite != http.SameSiteStrictMode || device.MaxAge != trustLifetime || device.Value == session.Value {
		t.Fatal("unexpected device cookie")
	}
	checkOperation := func(want int, cookies ...*http.Cookie) {
		t.Helper()
		w := request(a, "POST", "/api/security/codes", object{}, "", cookies...)
		if w.Code != want {
			t.Fatalf("sensitive operation returned %d, want %d", w.Code, want)
		}
	}
	checkOperation(401, device)
	checkOperation(400, session)
	checkOperation(400, initial, device)
	checkOperation(200, session, device)
	parse[object](t, request(a, "POST", "/api/logout", object{}, "", session, device))
	if info := parse[object](t, request(a, "GET", "/api/session", nil, "", device)); info["user"] != nil || info["trustedName"] != "admin" {
		t.Fatal("device did not survive logout or authenticated without password")
	}
	delete(body, "code")
	body["password"] = random(24)
	login(401, device)
	body["password"] = password
	_, err := a.db.write.Exec("UPDATE trusted_devices SET expires=unixepoch()+120")
	must(t, err)
	next := login(200, device)
	if next[1].Value == device.Value || next[1].MaxAge > 120 || next[1].MaxAge <= 0 {
		t.Fatal("remembered login did not rotate the token with a fixed expiry")
	}
	login(401, device)
	checkOperation(200, next...)
	security := request(a, "GET", "/api/security", nil, "", next...)
	if strings.Contains(security.Body.String(), next[1].Value) || strings.Contains(security.Body.String(), a.deviceHash(next[1].Value)) {
		t.Fatal("device secret exposed in security response")
	}
	devices := parse[struct {
		Devices []struct {
			ID      string
			Current int
		}
	}](t, security).Devices
	if len(devices) != 1 || devices[0].Current != 1 {
		t.Fatal("missing device")
	}
	parse[object](t, request(a, "POST", "/api/security/forget", object{"id": devices[0].ID}, "", initial))
	checkOperation(400, next...)
	login(401, next[1])
}

func TestTrustedDeviceInvalidation(t *testing.T) {
	for _, mode := range []string{"expired", "password", "disable", "revoke", "restore", "opt-out"} {
		t.Run(mode, func(t *testing.T) {
			a, password, code, _ := trustFixture(t)
			body := object{"name": "admin", "password": password, "trustDevice": true, "code": code}
			w := request(a, "POST", "/api/login", body, "")
			parse[object](t, w)
			cookies := w.Result().Cookies()
			switch mode {
			case "expired":
				_, err := a.db.write.Exec("UPDATE trusted_devices SET expires=unixepoch()")
				must(t, err)
			case "password":
				next := random(24)
				parse[object](t, request(a, "POST", "/api/password", object{"old": password, "password": next}, "", cookies...))
				body["password"] = next
			case "disable":
				_, err := a.db.write.Exec("UPDATE users SET active=0; UPDATE users SET active=1")
				must(t, err)
			case "revoke":
				parse[object](t, request(a, "POST", "/api/security/revoke", object{"id": "all"}, "", cookies...))
			case "restore":
				backup, err := a.createBackup("manual", "trusted device")
				must(t, err)
				must(t, a.restore(backup.ID))
			case "opt-out":
				codes := parse[struct{ Codes []string }](t, request(a, "POST", "/api/security/codes", object{}, "", cookies...))
				body["code"], body["trustDevice"] = codes.Codes[0], false
				parse[object](t, request(a, "POST", "/api/login", body, "", cookies...))
			}
			if request(a, "POST", "/api/security/codes", object{}, "", cookies...).Code == 200 {
				t.Fatal("stale trust authorized a sensitive operation")
			}
			delete(body, "code")
			body["trustDevice"] = true
			if request(a, "POST", "/api/login", body, "", cookies[1]).Code != 401 {
				t.Fatal("stale trust authorized login")
			}
		})
	}
}

func TestTrustIsAccountScopedAndKeepsApprovals(t *testing.T) {
	a, password, code, _ := trustFixture(t)
	body := object{"name": "admin", "password": password, "code": code, "trustDevice": true}
	w := request(a, "POST", "/api/login", body, "")
	parse[object](t, w)
	admin := w.Result().Cookies()
	invite := object{"name": "reviewer", "role": "backup", "grants": []string{"approve"}}
	link := parse[object](t, request(a, "POST", "/api/users/invite", invite, "", admin...))["link"].(string)
	_, token, _ := strings.Cut(link, "#invite=")
	otp, err := totp.GenerateCode(a.inviteOTP(token), time.Now())
	must(t, err)
	reg := request(a, "POST", "/api/register", object{"password": password, "token": token, "code": otp}, "")
	parse[object](t, reg)
	reviewer := reg.Result().Cookies()[0]
	if request(a, "POST", "/api/login", object{"name": "reviewer", "password": password}, "", admin[1]).Code != 401 {
		t.Fatal("device trusted another user")
	}
	if request(a, "POST", "/api/security/codes", object{}, "", reviewer, admin[1]).Code != 400 {
		t.Fatal("device exempted another user from MFA")
	}
	settings := securityPolicy{Idle: 30, Hours: 8, Members: true}
	parse[object](t, request(a, "POST", "/api/security/settings", object{"settings": settings}, "", admin...))
	invite["name"] = "another"
	if request(a, "POST", "/api/users/invite", invite, "", admin...).Code != 409 {
		t.Fatal("device bypassed required approval")
	}
}
