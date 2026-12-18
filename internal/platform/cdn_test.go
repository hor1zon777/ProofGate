package platform

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

const cdnPath = "/api/security/cdn"

func TestCDNLiveSettings(t *testing.T) {
	a := testApp(t)
	admin, secret := ownerFixture(t, a)
	codes := freshCodes(t, a, admin, secret)
	h := a.Handler() // Keep the same handler throughout all configuration changes.
	const peer = "192.0.2.1"
	const visitor = "198.51.100.23"
	config := cdnConfig{true, "192.0.2.0/24, 2001:db8::/32", "CF-Connecting-IP"}
	call := func(path string, body any, address string) *httptest.ResponseRecorder {
		method := "POST"
		if body == nil {
			method = "GET"
		}
		r := httptest.NewRequest(method, localOrigin+path, strings.NewReader(asJSON(body)))
		r.Header.Set("Origin", localOrigin)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Pow-Request", "1")
		r.Header.Set("CF-Connecting-IP", address)
		r.Header.Set("X-Real-IP", "203.0.113.8")
		r.RemoteAddr = peer + ":8080"
		r.AddCookie(admin)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	current := func() ipPreview {
		t.Helper()
		return parse[struct{ CDN struct{ Current ipPreview } }](t, call("/api/security", nil, visitor)).CDN.Current
	}
	preview := func(c cdnConfig) ipPreview {
		t.Helper()
		return parse[ipPreview](t, call(cdnPath+"/preview", c, visitor))
	}
	save := func(c cdnConfig, code string) *httptest.ResponseRecorder {
		return call(cdnPath, object{"config": c, "code": code}, visitor)
	}
	if v := preview(config); v.Problem != "" || !v.Trusted || v.Peer != peer || v.Forwarded != visitor || v.Effective != visitor {
		t.Fatal(v)
	}
	if current().Effective != peer || save(config, "").Code != 400 {
		t.Fatal("preview changed policy or save did not require MFA")
	}
	if w := call(cdnPath+"/preview", config, "private text"); strings.Contains(w.Body.String(), "private text") || parse[ipPreview](t, w).Problem == "" {
		t.Fatal("raw non-IP data returned or accepted")
	}
	_, err := a.db.write.Exec("UPDATE meta SET value=json_set(value,'$.networks',?) WHERE name='security'", peer+"/32")
	must(t, err)
	if preview(config).Problem == "" || save(config, codes[0]).Code != 400 || current().Effective != peer {
		t.Fatal("allowlist lockout not blocked")
	}
	_, err = a.db.write.Exec("UPDATE meta SET value=json_set(value,'$.networks','') WHERE name='security'")
	must(t, err)
	parse[object](t, save(config, codes[0]))
	if current().Effective != visitor || call("/api/session", nil, "bad").Code != 400 {
		t.Fatal("running handler did not adopt new policy")
	}
	other := cdnConfig{true, "203.0.113.1", "X-Real-IP"}
	if v := preview(other); v.Trusted || v.Effective != peer || v.Forwarded != "203.0.113.8" {
		t.Fatal("preview reused old forwarded IP", v)
	}
	_, err = a.db.write.Exec("UPDATE meta SET value=json_set(value,'$.networks',?) WHERE name='security'", visitor+"/32")
	must(t, err)
	if save(cdnConfig{}, codes[1]).Code != 400 || current().Effective != visitor {
		t.Fatal("disabling would lock out the owner")
	}
	_, err = a.db.write.Exec("UPDATE meta SET value=json_set(value,'$.networks','') WHERE name='security'")
	must(t, err)
	var n int
	must(t, a.db.read.QueryRow("SELECT count(*) FROM audit WHERE action='security.cdn' AND actor='admin' AND json_extract(detail,'$.after.ipHeader')='CF-Connecting-IP'").Scan(&n))
	if n != 1 {
		t.Fatal("missing audit entry or preview logged as a change")
	}
	must(t, a.verifyAudit(t.Context()))
	cfg := a.Config
	a.Close()
	reopened, err := Open(cfg)
	must(t, err)
	defer reopened.Close()
	_, _, err = reopened.Configure(Deployment{Demo: "off", Fallback: localOrigin})
	must(t, err)
	h = reopened.Handler()
	if current().Effective != visitor {
		t.Fatal("saved configuration lost after restart")
	}
	parse[object](t, save(cdnConfig{}, codes[1]))
	if current().Effective != peer || call("/api/session", nil, "bad").Code != 200 {
		t.Fatal("disabled policy still uses forwarded IP")
	}
}

func TestCDNPermissionsAndApproval(t *testing.T) {
	a := testApp(t)
	admin, secret := ownerFixture(t, a)
	codes := freshCodes(t, a, admin, secret)
	config := cdnConfig{true, "203.0.113.55", "X-Forwarded-For"}
	if _, err := a.cdnPreview(nil, nil, principal{Role: "reader"}); err != denied {
		t.Fatal("preview accessible to reader")
	}
	if _, err := a.saveCDN(nil, nil, principal{Role: "backup"}); err != denied {
		t.Fatal("write accessible to backup operator")
	}
	if request(a, "POST", cdnPath+"/preview", config, "").Code != 401 {
		t.Fatal("anonymous preview allowed")
	}
	_, err := a.db.write.Exec("UPDATE meta SET value=json_set(value,'$.restore',json('true')) WHERE name='security'")
	must(t, err)
	save := func(code string) *httptest.ResponseRecorder {
		return request(a, "POST", cdnPath, object{"config": config, "code": code}, "", admin)
	}
	if save(codes[0]).Code != 409 || a.proxy.Load().config.Enabled {
		t.Fatal("unapproved configuration applied")
	}
	_, err = a.db.write.Exec("UPDATE approvals SET state='approved',reviewer='other' WHERE action='cdn'")
	must(t, err)
	config.IPHeader = "True-Client-IP"
	if save(codes[1]).Code != 409 || a.proxy.Load().config.Enabled {
		t.Fatal("approval not bound to header")
	}
	config.IPHeader = "X-Forwarded-For"
	parse[object](t, save(codes[2]))
	if a.proxy.Load().config != config {
		t.Fatal("approved configuration not activated")
	}
}

func TestCDNConcurrentRequests(t *testing.T) {
	a := testApp(t)
	admin, secret := ownerFixture(t, a)
	codes := freshCodes(t, a, admin, secret)
	h := a.Handler()
	var wg sync.WaitGroup
	defer wg.Wait()
	for range 4 {
		wg.Go(func() {
			for range 75 {
				r := httptest.NewRequest("GET", localOrigin+"/healthz", nil)
				r.Header.Set("X-Real-IP", "198.51.100.4")
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				if w.Code != http.StatusOK {
					t.Errorf("request during save: %d", w.Code)
					return
				}
			}
		})
	}
	for i := range 4 {
		config := cdnConfig{i%2 == 0, "192.0.2.0/24", "X-Real-IP"}
		r := httptest.NewRequest("POST", localOrigin+cdnPath, strings.NewReader(asJSON(object{"config": config, "code": codes[i]})))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", localOrigin)
		r.Header.Set("X-Pow-Request", "1")
		r.Header.Set("X-Real-IP", "198.51.100.4")
		r.AddCookie(admin)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		parse[object](t, w)
	}
}

func TestCDNAuditFailureKeepsActivePolicy(t *testing.T) {
	a := testApp(t)
	admin, secret := ownerFixture(t, a)
	codes := freshCodes(t, a, admin, secret)
	before, err := a.db.meta("deployment")
	must(t, err)
	_, err = a.db.write.Exec(`CREATE TRIGGER deny_cdn_audit BEFORE INSERT ON audit WHEN new.action='security.cdn'
 BEGIN SELECT RAISE(ABORT,'audit unavailable'); END`)
	must(t, err)
	config := cdnConfig{true, "203.0.113.4", "True-Client-IP"}
	w := request(a, "POST", cdnPath, object{"config": config, "code": codes[0]}, "", admin)
	after, err := a.db.meta("deployment")
	must(t, err)
	if w.Code != http.StatusServiceUnavailable || before != after || a.proxy.Load().config.Enabled {
		t.Fatal("failed audit published a change")
	}
}
