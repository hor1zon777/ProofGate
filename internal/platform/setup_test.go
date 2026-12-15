package platform

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
)

func setupRequest(h http.Handler, origin, path string, b object) *httptest.ResponseRecorder {
	method := "GET"
	if b != nil {
		method = "POST"
	}
	r := httptest.NewRequest(method, origin+path, strings.NewReader(asJSON(b)))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", origin)
	r.Header.Set("X-Pow-Request", "1")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}
func enrollSetup(t *testing.T, h http.Handler, origin string, b object) string {
	t.Helper()
	out := parse[object](t, setupRequest(h, origin, "/api/setup/enroll", b))
	secret := out["secret"].(string)
	code, err := totp.GenerateCode(secret, time.Now().Add(-30*time.Second))
	must(t, err)
	b["code"], b["token"], b["password"] = code, out["token"], random(24)
	return secret
}
func TestPublicSetup(t *testing.T) {
	cfg := Config{Origin: localOrigin, Data: t.TempDir()}
	d := Deployment{Demo: "auto", Fallback: localOrigin, Password: random(16)}
	a, err := Open(cfg)
	must(t, err)
	defer func() {
		if a != nil {
			a.Close()
		}
	}()
	h, setup, err := a.Configure(d)
	must(t, err)
	if !setup {
		t.Fatal("missing setup")
	}
	const ip = "http://203.0.113.8:8787"
	const other = "http://other.example:8787"
	for _, origin := range []string{ip, other, "http://[2001:db8::2]:8787"} {
		out := parse[object](t, setupRequest(h, origin, "/api/session", nil))
		if out["setup"] != true || out["protected"] != true {
			t.Fatal(out)
		}
		if setupRequest(h, origin, "/api/login", object{}).Code != 404 {
			t.Fatal("exposed login")
		}
	}
	r := httptest.NewRequest("POST", ip+"/api/setup/enroll", nil)
	r.Header.Set("Origin", other)
	r.Header.Set("X-Pow-Request", "1")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("cross-origin setup", w.Code)
	}
	b := object{"origin": ip, "name": "operator"}
	if setupRequest(h, ip, "/api/setup/enroll", b).Code != 400 {
		t.Fatal("missing password accepted")
	}
	b["setupPassword"] = d.Password
	enrollSetup(t, h, ip, b)
	code := b["code"]
	b["code"] = "invalid"
	if setupRequest(h, ip, "/api/setup", b).Code != 400 {
		t.Fatal("bad code accepted")
	}
	b["code"] = code
	results := make(chan int, 2)
	for range 2 {
		go func() { results <- setupRequest(h, ip, "/api/setup", b).Code }()
	}
	if (<-results == 200) == (<-results == 200) {
		t.Fatal("expected exactly one owner")
	}
	check := func() {
		if setupRequest(h, other, "/api/session", nil).Code != 421 || setupRequest(h, ip, "/api/setup", b).Code == 200 || a.Demo {
			t.Fatal("installation still open")
		}
		if parse[object](t, setupRequest(h, ip, "/api/session", nil))["setup"] == true {
			t.Fatal("unexpected wizard")
		}
	}
	check()
	_, err = a.db.write.Exec("UPDATE users SET active=0")
	must(t, err)
	a.Close()
	a, err = Open(cfg)
	must(t, err)
	h, setup, err = a.Configure(d)
	must(t, err)
	if setup {
		t.Fatal("reopened setup")
	}
	check()
}
func TestSetupSeparateDomains(t *testing.T) {
	a := testApp(t)
	const admin = "https://admin.example"
	const widget = "https://widget.example"
	h, _, err := a.Configure(Deployment{Demo: "off", Fallback: localOrigin})
	must(t, err)
	b := object{"name": "root", "origin": widget, "adminOrigin": admin, "proxy": "127.0.0.1"}
	enrollSetup(t, h, localOrigin, b)
	w := setupRequest(h, localOrigin, "/api/setup", b)
	if parse[object](t, w)["redirect"] != admin+"/admin" || len(w.Result().Cookies()) != 0 {
		t.Fatal("session exposed on installation host")
	}
	if setupRequest(h, widget, "/api/session", nil).Code != 404 || setupRequest(h, admin, "/api/session", nil).Code != 200 || setupRequest(h, localOrigin, "/api/session", nil).Code != 421 {
		t.Fatal("domain isolation")
	}
}

func TestProxySetup(t *testing.T) {
	a := testApp(t)
	h, _, err := a.Configure(Deployment{Demo: "auto", Fallback: localOrigin})
	must(t, err)
	const admin = "https://admin.example"
	b := object{"origin": admin, "proxy": "127.0.0.1", "name": "admin"}
	send := func(path, peer string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "http://admin.example"+path, strings.NewReader(asJSON(b)))
		r.RemoteAddr = peer
		r.Header.Set("X-Forwarded-Proto", "https")
		r.Header.Set("Origin", admin)
		r.Header.Set("X-Pow-Request", "1")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if send("/api/setup/enroll", "192.0.2.10:1234").Code != 400 {
		t.Fatal("untrusted proxy")
	}
	out := parse[object](t, send("/api/setup/enroll", "127.0.0.1:1234"))
	code, err := totp.GenerateCode(out["secret"].(string), time.Now())
	must(t, err)
	b["code"], b["password"], b["token"] = code, random(24), out["token"]
	w := send("/api/setup", "127.0.0.1:1234")
	parse[object](t, w)
	if !w.Result().Cookies()[0].Secure || a.TrustedProxy != "127.0.0.1" {
		t.Fatal("missing HTTPS protection")
	}
	if setupRequest(h, "http://admin.example", "/api/session", nil).Code != 400 {
		t.Fatal("allowed HTTP")
	}
}
func TestLocalRecovery(t *testing.T) {
	a := testApp(t)
	owner(t, a)
	h, _, err := a.Configure(Deployment{Recovery: true, Demo: "off", Fallback: localOrigin})
	must(t, err)
	if setupRequest(h, localOrigin, "/api/session", nil).Code != 403 {
		t.Fatal("remote recovery")
	}
	local := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.RemoteAddr = "127.0.0.1:4321"
		h.ServeHTTP(w, r)
	})
	b := object{"name": "replacement"}
	enrollSetup(t, local, localOrigin, b)
	parse[object](t, setupRequest(local, localOrigin, "/api/setup", b))
	var name string
	must(t, a.db.read.QueryRow("SELECT group_concat(name) FROM users WHERE active=1").Scan(&name))
	if name != "replacement" || setupRequest(h, localOrigin, "/api/session", nil).Code != 421 {
		t.Fatal("recovery did not isolate owner")
	}
}
