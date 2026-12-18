package platform

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
)

func TestCDNHeaders(t *testing.T) {
	const proxies = "127.0.0.1, 192.0.2.0/24\n2001:db8:1::/48"
	for _, tc := range []struct {
		name, peer, header string
		values             []string
		want               string
	}{
		{"legacy", "127.0.0.1:80", "", []string{"198.51.100.9"}, "198.51.100.9"},
		{"missing on new network", "192.0.2.1:80", "", nil, ""},
		{"cloudflare", "[::ffff:192.0.2.1]:443", "cf-connecting-ip", []string{" 2001:db8::5 "}, "2001:db8::5"},
		{"ipv6 proxy", "[2001:db8:1::1]:123", "True-Client-IP", []string{"::ffff:198.51.100.1"}, "198.51.100.1"},
		{"port", "192.0.2.9:443", "CloudFront-Viewer-Address", []string{"[2001:db8::6]:4545"}, "2001:db8::6"},
		{"custom", "192.0.2.9:80", "X-Origin-Visitor", []string{"198.51.100.7:123"}, "198.51.100.7"},
		{"chain", "127.0.0.1:80", "x-forwarded-for", []string{"203.0.113.5, 198.51.100.8", "2001:db8:1::2,192.0.2.10"}, "198.51.100.8"},
		{"untrusted hop", "127.0.0.1:80", "X-Forwarded-For", []string{"invalid, 203.0.113.4"}, "203.0.113.4"},
		{"outside range", "192.0.3.1:80", "CF-Connecting-IP", []string{"127.0.0.1"}, "192.0.3.1"},
		{"missing", "127.0.0.1:80", "CF-Connecting-IP", nil, ""},
		{"duplicate", "127.0.0.1:80", "True-Client-IP", []string{"198.51.100.1", "198.51.100.2"}, ""},
		{"multiple addresses", "127.0.0.1:80", "CF-Connecting-IP", []string{"198.51.100.1, 198.51.100.2"}, ""},
		{"zone", "127.0.0.1:80", "CF-Connecting-IP", []string{"fe80::1%eth0"}, ""},
		{"invalid hop", "127.0.0.1:80", "X-Forwarded-For", []string{"198.51.100.9, unknown, 192.0.2.8"}, ""},
		{"all proxies", "127.0.0.1:80", "X-Forwarded-For", []string{"192.0.2.16, 192.0.2.8"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := parseProxy(proxies, tc.header)
			must(t, err)
			r := httptest.NewRequest("GET", localOrigin, nil)
			r.RemoteAddr = tc.peer
			header := tc.header
			if header == "" {
				header = "X-Real-IP"
			} else {
				r.Header.Set("X-Real-IP", "203.0.113.10")
			}
			for _, value := range tc.values {
				r.Header.Add(header, value)
			}
			req, _, err := p.resolve(r)
			if tc.want == "" {
				if err == nil {
					t.Fatal("accepted invalid forwarding data")
				}
				return
			}
			must(t, err)
			if clientIP(req) != tc.want || req.RemoteAddr != tc.peer {
				t.Fatalf("client %q, peer %q", clientIP(req), req.RemoteAddr)
			}
		})
	}
	for _, raw := range []string{"", "*", "0.0.0.0/0", "::/0", "192.0.2.1/24", "127.0.0.1,invalid"} {
		if _, err := parseProxy(raw, "X-Forwarded-For"); err == nil {
			t.Errorf("accepted invalid trusted proxies %q", raw)
		}
	}
	if _, err := parseProxy(proxies, "bad header"); err == nil {
		t.Fatal("invalid IP header name")
	}
}

func TestCDNSetupAndAccess(t *testing.T) {
	cfg := Config{Data: filepath.Join(t.TempDir(), "data"), Origin: localOrigin}
	a, err := Open(cfg)
	must(t, err)
	defer func() {
		if a != nil {
			a.Close()
		}
	}()
	d := Deployment{Fallback: localOrigin, Demo: "off"}
	h, _, err := a.Configure(d)
	must(t, err)
	const origin = "https://admin.example"
	const visitor = "198.51.100.9"
	const edge = "192.0.2.15:8888"
	send := func(path, peer, ip string, body object, cookie *http.Cookie) *httptest.ResponseRecorder {
		method := "GET"
		if body != nil {
			method = "POST"
		}
		r := httptest.NewRequest(method, "http://admin.example"+path, strings.NewReader(asJSON(body)))
		r.RemoteAddr = peer
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", origin)
		r.Header.Set("X-Pow-Request", "1")
		r.Header.Set("X-Forwarded-Proto", "https")
		r.Header.Set("CF-Connecting-IP", ip)
		r.Header.Set("X-Real-IP", "203.0.113.10")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	b := object{"name": "admin", "origin": origin, "proxy": "192.0.2.0/24", "ipHeader": "CF-Connecting-IP"}
	enrolled := parse[object](t, send("/api/setup/enroll", edge, visitor, b, nil))
	code, err := totp.GenerateCode(enrolled["secret"].(string), time.Now())
	must(t, err)
	b["token"], b["password"], b["code"] = enrolled["token"], random(24), code
	w := send("/api/setup", edge, visitor, b, nil)
	parse[object](t, w)
	cookie := w.Result().Cookies()[0]
	_, err = a.db.write.Exec("UPDATE meta SET value=json_set(value,'$.networks',?) WHERE name='security'", visitor+"/32")
	must(t, err)
	a.Close()
	a, err = Open(cfg)
	must(t, err)
	h, _, err = a.Configure(d)
	must(t, err)
	data := parse[struct{ History []object }](t, send("/api/security", edge, visitor, nil, cookie))
	if len(data.History) != 1 || data.History[0]["ip"] != visitor {
		t.Fatal("activation IP missing from security history")
	}
	if send("/api/session", edge, "203.0.113.1", nil, nil).Code != 403 ||
		send("/api/session", edge, "bad", nil, nil).Code != 400 ||
		send("/api/session", "203.0.113.1:88", visitor, nil, nil).Code != 400 {
		t.Fatal("incorrect proxy or network access decision")
	}
	// Visitors sharing a CDN node must not share the proof verification budget.
	for range 120 {
		a.limiter.allow("solve:"+visitor, 120, time.Minute)
	}
	if send("/v1/solutions", edge, visitor, object{}, nil).Code != 429 ||
		send("/v1/solutions", edge, "198.51.100.8", object{}, nil).Code == 429 {
		t.Fatal("solution limiter did not use the resolved IP")
	}
	// Removing the TLS terminator from the trust list would reject this very
	// request after saving, even with an unrestricted management network.
	_, err = a.db.write.Exec("UPDATE meta SET value=json_set(value,'$.networks','') WHERE name='security'")
	must(t, err)
	other := cdnConfig{true, "203.0.113.1", "CF-Connecting-IP"}
	check := parse[ipPreview](t, send(cdnPath+"/preview", edge, visitor, object{
		"enabled": true, "proxy": other.Proxy, "ipHeader": other.IPHeader,
	}, cookie))
	if !strings.Contains(check.Problem, "HTTPS") {
		t.Fatal("missing TLS lockout warning", check)
	}
	code, err = totp.GenerateCode(enrolled["secret"].(string), time.Now().Add(30*time.Second))
	must(t, err)
	if send(cdnPath, edge, visitor, object{"config": other, "code": code}, cookie).Code != 400 {
		t.Fatal("removed active TLS proxy")
	}
	parse[object](t, send(cdnPath, edge, visitor, object{"config": cdnConfig{}, "code": code}, cookie))
	if send("/api/session", edge, "bad", nil, cookie).Code != 200 ||
		send("/api/session", "203.0.113.1:9999", visitor, nil, cookie).Code != 400 {
		t.Fatal("disabling IP forwarding changed HTTPS proxy trust")
	}
	a.Close()
	a, err = Open(cfg)
	must(t, err)
	h, _, err = a.Configure(d)
	must(t, err)
	if a.proxy.Load().config.Enabled || send("/api/session", edge, "bad", nil, cookie).Code != 200 {
		t.Fatal("restart lost the disabled state or the trusted HTTPS terminator")
	}
}

func TestCDNChallengeIP(t *testing.T) {
	a := testApp(t)
	admin := owner(t, a)
	v := parse[struct {
		Site   site
		Secret string
	}](t, request(a, "POST", "/api/sites",
		object{"name": "edge", "origins": []string{localOrigin}, "actions": []string{"contact"}}, "", admin))
	proxy, err := parseProxy("192.0.2.0/24", "CF-Connecting-IP")
	must(t, err)
	a.proxy.Store(&proxy)
	for _, explicit := range []string{"", "203.0.113.5"} {
		b := demoInput()
		b.Site, b.Action, b.RemoteIP = v.Site.ID, "contact", explicit
		send := func(peer string) *httptest.ResponseRecorder {
			r := httptest.NewRequest("POST", localOrigin+"/v1/challenges", strings.NewReader(asJSON(b)))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Authorization", "Bearer "+v.Secret)
			r.Header.Set("CF-Connecting-IP", "198.51.100.10")
			r.RemoteAddr = peer
			w := httptest.NewRecorder()
			a.Handler().ServeHTTP(w, r)
			return w
		}
		if explicit == "" && send("203.0.113.1:443").Code != 400 {
			t.Fatal("accepted a visitor header from a direct caller")
		}
		parse[object](t, send("192.0.2.1:443"))
		want := explicit
		if want == "" {
			want = "198.51.100.10"
		}
		var tag string
		must(t, a.db.read.QueryRow("SELECT json_extract(tags,'$[0]') FROM flows WHERE operation=?", b.Operation).Scan(&tag))
		if tag != a.subject(v.Site.ID, "ip", want) {
			t.Fatal("unexpected IP used by risk policy")
		}
	}
}
