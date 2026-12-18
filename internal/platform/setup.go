package platform

import (
	"crypto/hmac"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
)

// Deployment contains startup overrides. Only endpoints are persisted.
type Deployment struct {
	Origin, AdminOrigin, Proxy, IPHeader, Demo, Password, Fallback string
	TLS, Recovery                                                  bool
}
type endpoints struct {
	Origin, AdminOrigin, Proxy, IPHeader string
	IPDisabled                           bool
}
type installation struct {
	options  Deployment
	selected endpoints
	proxy    proxyPolicy
	live     atomic.Pointer[http.Handler]
}

func (d Deployment) resolve(v endpoints) endpoints {
	if d.Origin != "" {
		v.Origin = d.Origin
		v.AdminOrigin = d.Origin
	}
	if d.AdminOrigin != "" {
		v.AdminOrigin = d.AdminOrigin
	}
	if d.Proxy != "" {
		v.Proxy = d.Proxy
	}
	if d.IPHeader != "" {
		v.IPHeader = d.IPHeader
	}
	return v
}
func (d Deployment) validate(v endpoints) (proxyPolicy, error) {
	if !checkOrigin(v.Origin, true) || !checkOrigin(v.AdminOrigin, true) {
		return proxyPolicy{}, errors.New("请填写完整的 HTTP 或 HTTPS 来源，不含路径和末尾斜杠")
	}
	https := strings.HasPrefix(v.Origin, "https:")
	if https != strings.HasPrefix(v.AdminOrigin, "https:") || d.TLS && !https {
		return proxyPolicy{}, errors.New("请使用相同的协议，启用 TLS 后请填写 HTTPS 地址")
	}
	if d.Demo == "on" && !validOrigin(v.Origin) {
		return proxyPolicy{}, errors.New("演示站需要 HTTPS 或本机 HTTP 地址")
	}
	if https && !d.TLS && v.Proxy == "" {
		return proxyPolicy{}, errors.New("使用 HTTPS 时请填写反向代理 IP 或配置 TLS 证书")
	}
	proxy, err := parseProxy(v.Proxy, v.IPHeader)
	if v.IPDisabled {
		proxy.config.Enabled = false
	}
	return proxy, err
}
func (d Deployment) demo(v endpoints) bool {
	return d.Demo == "on" || d.Demo == "auto" && v.Proxy == "" && strings.HasPrefix(v.Origin, "http:") && validOrigin(v.Origin)
}
func (a *App) applyEndpoints(d Deployment, v endpoints, proxy proxyPolicy) {
	a.Origin, a.AdminOrigin, a.TrustedProxy, a.Demo = v.Origin, v.AdminOrigin, v.Proxy, d.demo(v)
	a.IPHeader = v.IPHeader
	a.proxyOverride = d.Proxy != "" || d.IPHeader != ""
	a.proxy.Store(&proxy)
}

// Configure runs once, before Start. A disabled owner still counts as installed.
func (a *App) Configure(d Deployment) (http.Handler, bool, error) {
	if d.Demo != "auto" && d.Demo != "off" && d.Demo != "on" {
		return nil, false, errors.New("demo must be auto, on or off")
	}
	var count int
	if err := a.db.read.QueryRow("SELECT count(*) FROM users").Scan(&count); err != nil {
		return nil, false, err
	}
	v := endpoints{Origin: d.Fallback, AdminOrigin: d.Fallback}
	raw, err := a.db.meta("deployment")
	if err == nil {
		if err = json.Unmarshal([]byte(raw), &v); err != nil {
			return nil, false, err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return nil, false, err
	}
	if d.Recovery || (count == 0 && errors.Is(err, sql.ErrNoRows)) {
		if updateHeld() {
			return nil, false, errors.New("升级期间无法进入安装向导")
		}
		if d.Recovery {
			if count == 0 {
				return nil, false, errors.New("no existing accounts to recover")
			}
			d.Origin, d.AdminOrigin, d.Proxy, d.IPHeader, d.Demo = d.Fallback, d.Fallback, "", "", "off"
		}
		if _, err = a.db.write.Exec("DELETE FROM invites WHERE role='owner'"); err != nil {
			return nil, false, err
		}
		i := &installation{options: d}
		return i.handler(a), true, nil
	}
	v = d.resolve(v)
	proxy, err := d.validate(v)
	if err != nil {
		return nil, false, err
	}
	a.applyEndpoints(d, v, proxy)
	if a.Demo {
		if err = a.ensureDemo(); err != nil {
			return nil, false, err
		}
	}
	return a.deployedHandler(), false, nil
}

func (i *installation) handler(a *App) http.Handler {
	d := i.options
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h := i.live.Load(); h != nil {
			(*h).ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if d.Recovery && (!localHost(clientIP(r)) || d.Fallback != requestOrigin(r)) {
			fail(w, denied)
			return
		}
		p := r.URL.Path
		if r.Method == "GET" {
			switch {
			case p == "/":
				http.Redirect(w, r, "/admin", http.StatusFound)
			case p == "/admin" || p == "/admin/" || p == "/mark.svg" || strings.HasPrefix(p, "/assets/"):
				a.servePage(w, r)
			case p == "/healthz":
				a.mu.RLock()
				defer a.mu.RUnlock()
				if a.db.read.PingContext(r.Context()) != nil {
					fail(w, busy)
					return
				}
				jsonResponse(w, 200, object{"ok": true})
			case p == "/api/session":
				jsonResponse(w, 200, object{
					"setup": true, "origin": d.Origin, "adminOrigin": d.resolve(endpoints{}).AdminOrigin,
					"proxy": d.Proxy, "ipHeader": d.IPHeader, "protected": d.Password != "", "recovery": d.Recovery,
				})
			default:
				http.NotFound(w, r)
			}
			return
		}
		if r.Method != "POST" || (p != "/api/setup" && p != "/api/setup/enroll") {
			http.NotFound(w, r)
			return
		}
		origin := r.Header.Get("Origin")
		if !checkOrigin(origin, true) || (origin != "http://"+r.Host && origin != "https://"+r.Host) || r.Header.Get("X-Pow-Request") != "1" {
			fail(w, denied)
			return
		}
		if !a.limiter.allow("setup:"+clientIP(r), 20, time.Minute) {
			fail(w, limited)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 8192)
		var b struct {
			credentials
			Origin, AdminOrigin, Proxy, IPHeader, SetupPassword string
		}
		if err := decode(r, &b); err != nil {
			fail(w, err)
			return
		}
		if !hmac.Equal([]byte(d.Password), []byte(b.SetupPassword)) {
			fail(w, invalid("安装密码错误"))
			return
		}
		if !nameRE.MatchString(b.Name) {
			fail(w, invalid("账号需为 3 至 40 位，以字母或数字开头，可包含 . _ -"))
			return
		}
		if b.AdminOrigin == "" {
			b.AdminOrigin = origin
		}
		if d.Recovery {
			b.Proxy, b.IPHeader = "", ""
		}
		v := d.resolve(endpoints{Origin: b.Origin, AdminOrigin: b.AdminOrigin, Proxy: b.Proxy, IPHeader: b.IPHeader})
		proxy, err := d.validate(v)
		if err != nil {
			fail(w, invalid(err.Error()))
			return
		}
		r, proxied, err := proxy.resolve(r)
		if err != nil {
			fail(w, err)
			return
		}
		proxiedTLS := proxied && requestHTTPS(r, proxied)
		if origin != requestOrigin(r) && !(origin == "https://"+r.Host && proxiedTLS) {
			fail(w, invalid("请确认代理 IP 和 X-Forwarded-Proto 配置"))
			return
		}
		if p == "/api/setup/enroll" {
			token := random(32)
			secret := a.inviteOTP("setup/" + token)
			jsonResponse(w, 200, object{"token": token, "name": b.Name, "secret": secret, "uri": "otpauth://totp/ProofGate:" + url.PathEscape(b.Name) + "?secret=" + secret + "&issuer=ProofGate&digits=6&period=30"})
			return
		}
		if len(b.Token) != 43 {
			fail(w, invalid("请重新绑定验证器"))
			return
		}
		b.Token = "setup/" + b.Token
		// Serialize final submissions only after reading and validating the body.
		a.mu.Lock()
		defer a.mu.Unlock()
		if i.live.Load() != nil {
			fail(w, denied)
			return
		}
		i.selected, i.proxy = v, proxy
		result, err := a.activate(w, r, b.credentials, i)
		if err != nil {
			fail(w, err)
			return
		}
		jsonResponse(w, 200, result)
	})
}
func requestOrigin(r *http.Request) string {
	if r.TLS != nil {
		return "https://" + r.Host
	}
	return "http://" + r.Host
}
func (i *installation) commit(a *App, t *sql.Tx, name string) error {
	if i.options.Recovery {
		var exists bool
		if err := t.QueryRow("SELECT EXISTS(SELECT 1 FROM users WHERE name=?)", name).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return invalid("请使用新的管理员账号")
		}
		if _, err := t.Exec("UPDATE users SET active=0; DELETE FROM sessions; DELETE FROM invites; DELETE FROM approvals; DELETE FROM ceremonies; DELETE FROM recovery_codes; DELETE FROM passkeys; DELETE FROM meta WHERE name='security'"); err != nil {
			return err
		}
		if _, err := t.Exec(securitySchema); err != nil {
			return err
		}
		return a.audit(t, "local", "", "owner.recovery", object{"name": name})
	}
	var exists bool
	if err := t.QueryRow("SELECT EXISTS(SELECT 1 FROM users)").Scan(&exists); err != nil {
		return err
	}
	if exists {
		return denied
	}
	if _, err := t.Exec("INSERT INTO meta VALUES('deployment',?)", asJSON(i.selected)); err != nil {
		return err
	}
	if i.options.demo(i.selected) {
		return a.ensureDemoTx(t, i.selected.Origin)
	}
	return nil
}
func (i *installation) publish(a *App) {
	a.applyEndpoints(i.options, i.selected, i.proxy)
	h := a.deployedHandler()
	i.live.Store(&h)
}

// A wildcard listener must not expose a local-only console or demo to clients
// sending a forged loopback Host after installation.
func (a *App) deployedHandler() http.Handler {
	h := a.Handler()
	local := make(map[string]bool)
	for _, origin := range []string{a.AdminOrigin, a.Origin} {
		u, _ := url.Parse(origin)
		if localHost(u.Hostname()) {
			local[u.Host] = true
		}
	}
	if len(local) == 0 {
		return h
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if local[r.Host] && !localHost(clientIP(r)) {
			http.Error(w, "invalid host", 421)
			return
		}
		h.ServeHTTP(w, r)
	})
}
