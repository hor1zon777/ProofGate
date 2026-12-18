package platform

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"encoding/base32"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/pquerna/otp/totp"
	"golang.org/x/crypto/argon2"
)

type bucket struct {
	remaining     float64
	last, expires time.Time
}
type limiter struct {
	mu      sync.Mutex
	entries map[string]bucket
	next    time.Time
}

func newLimiter() *limiter { return &limiter{entries: map[string]bucket{}} }
func (l *limiter) allow(k string, capacity int, period time.Duration) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if now.After(l.next) {
		for key, b := range l.entries {
			if now.After(b.expires) {
				delete(l.entries, key)
			}
		}
		l.next = now.Add(time.Minute)
	}
	b, exists := l.entries[k]
	if !exists && len(l.entries) >= 50000 {
		return false
	}
	if !exists {
		b.remaining = float64(capacity)
	} else {
		b.remaining = min(float64(capacity), b.remaining+now.Sub(b.last).Seconds()*float64(capacity)/period.Seconds())
	}
	ok := b.remaining >= 1
	if ok {
		b.remaining--
	}
	b.last = now
	b.expires = now.Add(period)
	l.entries[k] = b
	return ok
}

type principal struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Role    string `json:"role"`
	Site    string `json:"site"`
	Grants  string `json:"grants"`
	Trusted bool   `json:"trusted,omitempty"`
}

func (p principal) owner() bool           { return p.Role == "owner" }
func (p principal) can(site string) bool  { return p.owner() || (site != "" && site == p.Site) }
func (p principal) edit(site string) bool { return p.owner() || p.can(site) && p.Role == "operator" }
func (p principal) keys(site string) bool { return p.owner() || p.can(site) && p.Role == "key" }
func (p principal) backup(action string) bool {
	return p.owner() || p.Role == "backup" && grant(p.Grants, action)
}

func (a *App) cookieName() string {
	if strings.HasPrefix(a.AdminOrigin, "https:") {
		return "__Host-powadmin"
	}
	return "powadmin"
}
func (a *App) setCookie(w http.ResponseWriter, val string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: a.cookieName(), Value: val, Path: "/", Secure: strings.HasPrefix(a.AdminOrigin, "https:"), HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: maxAge})
}
func (a *App) sessionCookie(w http.ResponseWriter, token string) {
	s, e := securityConfig(a.db.read)
	if e != nil {
		a.setCookie(w, token, 0)
		return
	}
	a.setCookie(w, token, int(s.Hours)*3600)
}
func (a *App) createSession(t *sql.Tx, uid string, r *http.Request, method string) (string, error) {
	s, e := securityConfig(t)
	if e != nil {
		return "", e
	}
	if e = a.recordLogin(t, r, uid, method); e != nil {
		return "", e
	}
	token := random(32)
	if _, e := t.Exec("INSERT INTO sessions VALUES(?,?,?,?)", digest(token), uid, stamp()+s.Hours*3600, stamp()); e != nil {
		return "", e
	}
	if _, e = t.Exec("INSERT INTO session_info SELECT ?,?,?,device,ip FROM login_log WHERE user_id=? ORDER BY id DESC LIMIT 1", digest(token), random(16), stamp(), uid); e != nil {
		return "", e
	}
	_, e = t.Exec("DELETE FROM sessions WHERE user_id=? AND digest NOT IN (SELECT digest FROM sessions WHERE user_id=? ORDER BY rowid DESC LIMIT 5)", uid, uid)
	return token, e
}
func (a *App) auth(r *http.Request) (principal, error) {
	var p principal
	c, e := r.Cookie(a.cookieName())
	if e != nil || len(c.Value) != 43 {
		return p, unauth
	}
	s, e := securityConfig(a.db.read)
	if e != nil {
		return p, e
	}
	var seen int64
	hash := digest(c.Value)
	e = a.db.read.QueryRowContext(r.Context(), `SELECT u.id,u.name,u.role,u.site,u.grants,s.seen,
 EXISTS(SELECT 1 FROM trusted_devices d WHERE d.hash=? AND d.user_id=u.id AND d.session_digest=s.digest AND d.expires>unixepoch())
 FROM sessions s JOIN users u ON u.id=s.user_id JOIN session_info i ON i.digest=s.digest
 WHERE s.digest=? AND u.active=1 AND s.expires>? AND s.seen>? AND i.started>?`,
		a.deviceCookieHash(r), hash, stamp(), stamp()-60*s.Idle, stamp()-3600*s.Hours).
		Scan(&p.ID, &p.Name, &p.Role, &p.Site, &p.Grants, &seen, &p.Trusted)
	if errors.Is(e, sql.ErrNoRows) {
		return p, unauth
	}
	if e != nil {
		return p, e
	}
	if seen < stamp()-min(60, s.Idle*10) && r.URL.RawQuery != "count=1" && !a.updateHold.Load() {
		_, e = a.db.write.ExecContext(r.Context(), "UPDATE sessions SET seen=? WHERE digest=?", stamp(), hash)
	}
	return p, e
}
func (a *App) session(w http.ResponseWriter, r *http.Request) (any, error) {
	p, e := a.auth(r)
	out := object{"sdk": a.sdkDescriptor(), "origin": a.Origin, "demo": a.Demo, "user": nil}
	if e == nil {
		profile, err := a.loadProfile(r.Context(), p.ID)
		if err != nil {
			return nil, err
		}
		out["user"] = struct {
			principal
			userProfile
		}{p, profile}
	} else if !errors.Is(e, unauth) {
		return nil, e
	} else {
		name, err := a.trustedName(r)
		if err != nil {
			return nil, err
		}
		out["trustedName"] = name
	}
	return out, nil
}
func (a *App) logout(w http.ResponseWriter, r *http.Request) (any, error) {
	c, e := r.Cookie(a.cookieName())
	if e == nil {
		if _, e = a.db.write.ExecContext(r.Context(), "DELETE FROM sessions WHERE digest=?", digest(c.Value)); e != nil {
			return nil, e
		}
	}
	a.setCookie(w, "", -1)
	name, err := a.trustedName(r)
	if err != nil {
		report(err)
	}
	return object{"success": true, "trustedName": name}, nil
}

func hashPassword(password string, salt []byte) []byte {
	return argon2.IDKey([]byte(password), salt, 3, 64*1024, 2, 32)
}
func checkPassword(s string) error {
	if utf8.RuneCountInString(s) < 12 || len(s) > 256 || strings.TrimSpace(s) == "" {
		return invalid("密码至少 12 个字符，最多 256 字节")
	}
	return nil
}
func (a *App) authBudget(ip string) bool {
	if !a.limiter.allow("login:"+ip, 12, 5*time.Minute) {
		return false
	}
	select {
	case a.authSlots <- struct{}{}:
		return true
	default:
		return false
	}
}
func (a *App) inviteOTP(token string) string {
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(keyed(a.key("totp-enroll"), token)[:20])
}
func validStep(secret, code string, last int64) int64 {
	if len(code) != 6 {
		return 0
	}
	now := stamp() / 30
	for _, s := range []int64{now, now - 1, now + 1} {
		if s <= last {
			continue
		}
		v, e := totp.GenerateCode(secret, time.Unix(s*30, 0))
		if e == nil && hmac.Equal([]byte(code), []byte(v)) {
			return s
		}
	}
	return 0
}
func (a *App) enroll(w http.ResponseWriter, r *http.Request) (any, error) {
	if !a.limiter.allow("enroll:"+clientIP(r), 15, time.Minute) {
		return nil, limited
	}
	var b struct{ Token string }
	if e := decode(r, &b); e != nil {
		return nil, e
	}
	var name, role string
	if e := a.db.read.QueryRow("SELECT name,role FROM invites WHERE digest=? AND expires>?", digest(b.Token), stamp()).Scan(&name, &role); e != nil {
		return nil, invalid("邀请链接已过期或已使用")
	}
	secret := a.inviteOTP(b.Token)
	uri := "otpauth://totp/ProofGate:" + url.PathEscape(name) + "?secret=" + secret + "&issuer=ProofGate&digits=6&period=30"
	return object{"name": name, "role": role, "uri": uri, "secret": secret}, nil
}

type credentials struct{ Token, Name, Password, Code string }

var badLogin = problem(401, "access_denied", "登录信息无效或动态口令已使用")
var badOTP = problem(400, "invalid_code", "请输入新的 6 位动态口令，已用过的口令需等待刷新")

func (a *App) register(w http.ResponseWriter, r *http.Request) (any, error) {
	var b credentials
	if e := decode(r, &b); e != nil {
		return nil, e
	}
	return a.activate(w, r, b, nil)
}

func (a *App) activate(w http.ResponseWriter, r *http.Request, b credentials, install *installation) (any, error) {
	if e := checkPassword(b.Password); e != nil {
		return nil, e
	}
	if !a.authBudget(clientIP(r)) {
		return nil, limited
	}
	defer func() { <-a.authSlots }()
	secret := a.inviteOTP(b.Token)
	step := validStep(secret, b.Code, 0)
	if step == 0 {
		return nil, badOTP
	}
	uid := random(16)
	var e error
	salt := bytesN(16)
	password := hashPassword(b.Password, salt)
	var session string
	var role string
	e = a.db.tx(r.Context(), func(t *sql.Tx) error {
		var name, site, grants string
		if install != nil {
			if err := install.commit(a, t, b.Name); err != nil {
				return err
			}
			name, role = b.Name, "owner"
		} else if e := t.QueryRow("DELETE FROM invites WHERE digest=? AND expires>? RETURNING name,role,site,grants", digest(b.Token), stamp()).Scan(&name, &role, &site, &grants); e != nil {
			return invalid("邀请链接已过期或已使用")
		}
		box, err := a.encryptField(t, "otp/"+uid, []byte(secret))
		if err != nil {
			return err
		}
		_, err = t.Exec("INSERT INTO users VALUES(?,?,?,?,?,?,?,?,?,1,?,?)", uid, name, role, site, grants, salt, password, []byte(box), step, stamp(), stamp())
		if err != nil {
			return err
		}
		if install == nil || install.selected.AdminOrigin == r.Header.Get("Origin") {
			session, err = a.createSession(t, uid, r, "activation")
			if err != nil {
				return err
			}
		}
		return a.audit(t, name, site, "account.activated", role)
	})
	if e != nil {
		return nil, e
	}
	if install != nil {
		install.publish(a)
		if session == "" {
			return object{"success": true, "redirect": a.AdminOrigin + "/admin"}, nil
		}
	}
	a.sessionCookie(w, session)
	return object{"success": true}, nil
}

func (a *App) login(w http.ResponseWriter, r *http.Request) (any, error) {
	var b struct {
		credentials
		TrustDevice *bool
	}
	if e := decode(r, &b); e != nil {
		return nil, e
	}
	if !nameRE.MatchString(b.Name) || len(b.Password) > 256 {
		return nil, badLogin
	}
	enroll := b.TrustDevice != nil && *b.TrustDevice
	if enroll && !validOrigin(a.AdminOrigin) {
		return nil, invalid("信任设备需要 HTTPS 或本机回环地址")
	}
	if !a.limiter.allow("name:"+strings.ToLower(b.Name), 8, 5*time.Minute) || !a.authBudget(clientIP(r)) {
		return nil, limited
	}
	defer func() { <-a.authSlots }()
	var uid string
	var salt, hash, otp []byte
	var last int64
	e := a.db.read.QueryRow("SELECT id,salt,password,otp,last_step FROM users WHERE name=? AND active=1", b.Name).Scan(&uid, &salt, &hash, &otp, &last)
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		return nil, e
	}
	if e != nil {
		salt = bytesN(16)
	}
	pwd := hashPassword(b.Password, salt)
	secret, _ := a.decryptField("otp/"+uid, string(otp))
	step := validStep(string(secret), b.Code, last)
	method := "totp"
	if step == 0 && generationRE.MatchString(b.Code) {
		method = "recovery"
	}
	if method == "recovery" && e == nil {
		var valid bool
		if err := a.db.read.QueryRow("SELECT EXISTS(SELECT 1 FROM recovery_codes WHERE user_id=? AND hash=?)", uid, digest(b.Code)).Scan(&valid); err != nil {
			return nil, err
		}
		if !valid {
			method = "failed"
		}
	}
	previous := a.deviceCookieHash(r)
	if b.Code == "" && previous != "" && (b.TrustDevice == nil || enroll) {
		var valid bool
		if err := a.db.read.QueryRowContext(r.Context(), "SELECT EXISTS(SELECT 1 FROM trusted_devices WHERE user_id=? AND hash=? AND expires>unixepoch())", uid, previous).Scan(&valid); err != nil {
			return nil, err
		}
		if valid {
			method = "trusted"
		}
	}
	if e != nil || !hmac.Equal(pwd, hash) || step == 0 && method != "recovery" && method != "trusted" {
		report(a.db.tx(r.Context(), func(t *sql.Tx) error {
			if uid != "" {
				if err := a.recordLogin(t, r, uid, "failed"); err != nil {
					return err
				}
			}
			return a.audit(t, "system", "", "login.denied", b.Name)
		}))
		return nil, badLogin
	}
	var session, device string
	var age int
	e = a.db.tx(r.Context(), func(t *sql.Tx) error {
		if method == "recovery" {
			if err := useRecovery(t, uid, b.Code); err != nil {
				return badLogin
			}
		}
		res, err := t.Exec("UPDATE users SET last_step=max(last_step,?),last_login=? WHERE id=? AND active=1 AND (last_step<? OR ?=0) AND password=?", step, stamp(), uid, step, step, hash)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return badLogin
		}
		session, err = a.createSession(t, uid, r, method)
		if err != nil {
			return err
		}
		if method == "trusted" || enroll {
			device, age, err = a.rememberDevice(t, uid, b.Name, session, previous, method == "trusted")
			if err != nil {
				return err
			}
		} else if b.TrustDevice != nil && previous != "" {
			res, err := t.Exec("DELETE FROM trusted_devices WHERE user_id=? AND hash=?", uid, previous)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 1 {
				age = -1
			}
		}
		return a.audit(t, b.Name, "", "login.success", object{"method": method})
	})
	if e != nil {
		return nil, e
	}
	a.sessionCookie(w, session)
	if age != 0 {
		a.setDeviceCookie(w, device, age)
	}
	return object{"success": true}, nil
}

func useRecovery(t *sql.Tx, uid, code string) error {
	res, e := t.Exec("DELETE FROM recovery_codes WHERE user_id=? AND hash=?", uid, digest(code))
	if e != nil {
		return e
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return badOTP
	}
	return nil
}
func (a *App) reauth(ctx context.Context, p principal, code string) error {
	// auth checks the session and the separate device cookie on every request.
	if p.Trusted && code == "" {
		return nil
	}
	if !a.limiter.allow("mfa:"+p.ID, 8, 2*time.Minute) {
		return limited
	}
	if generationRE.MatchString(code) {
		return a.db.tx(ctx, func(t *sql.Tx) error {
			if e := useRecovery(t, p.ID, code); e != nil {
				return e
			}
			return a.audit(t, p.Name, "", "recovery.used", nil)
		})
	}
	var otp []byte
	var last int64
	if e := a.db.read.QueryRow("SELECT otp,last_step FROM users WHERE id=? AND active=1", p.ID).Scan(&otp, &last); e != nil {
		return unauth
	}
	secret, e := a.decryptField("otp/"+p.ID, string(otp))
	if e != nil {
		return e
	}
	step := validStep(string(secret), code, last)
	if step == 0 {
		return badOTP
	}
	res, e := a.db.write.ExecContext(ctx, "UPDATE users SET last_step=? WHERE id=? AND last_step<? AND active=1", step, p.ID, step)
	if e != nil {
		return e
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return badOTP
	}
	return nil
}
func (a *App) changePassword(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
	var b struct{ Code, Old, Password string }
	if e := decode(r, &b); e != nil {
		return nil, e
	}
	if e := checkPassword(b.Password); e != nil {
		return nil, e
	}
	if e := a.reauth(r.Context(), p, b.Code); e != nil {
		return nil, e
	}
	if !a.authBudget(clientIP(r)) {
		return nil, limited
	}
	defer func() { <-a.authSlots }()
	var salt, hash []byte
	if e := a.db.read.QueryRow("SELECT salt,password FROM users WHERE id=?", p.ID).Scan(&salt, &hash); e != nil {
		return nil, e
	}
	if !hmac.Equal(hashPassword(b.Old, salt), hash) {
		return nil, badLogin
	}
	salt = bytesN(16)
	newHash := hashPassword(b.Password, salt)
	err := a.db.tx(r.Context(), func(t *sql.Tx) error {
		if _, e := t.Exec("UPDATE users SET salt=?,password=? WHERE id=?", salt, newHash, p.ID); e != nil {
			return e
		}
		if _, e := t.Exec("DELETE FROM sessions WHERE user_id=?", p.ID); e != nil {
			return e
		}
		return a.audit(t, p.Name, "", "password.changed", nil)
	})
	if err != nil {
		return nil, err
	}
	a.setCookie(w, "", -1)
	a.setDeviceCookie(w, "", -1)
	return object{"success": true}, nil
}
func (a *App) users(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
	if !p.owner() {
		return nil, denied
	}
	rows, e := a.db.read.QueryContext(r.Context(), `SELECT id,name,role,site,grants,active,created,last_login,0 AS expires FROM users UNION ALL SELECT id,name,role,site,grants,-1,0,0,expires FROM invites WHERE expires>? ORDER BY created DESC`, stamp())
	if e != nil {
		return nil, e
	}
	return rowJSON(rows)
}

var backupPerms = []string{"list", "create", "export", "import", "delete", "restore", "plan", "approve"}

func (a *App) invite(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
	if !p.owner() {
		return nil, denied
	}
	var b struct {
		Name, Role, Site, Code string
		Grants                 []string
	}
	if e := decode(r, &b); e != nil {
		return nil, e
	}
	if !nameRE.MatchString(b.Name) {
		return nil, invalid("账号须使用 3 到 40 位字母、数字或 . _ -")
	}
	switch b.Role {
	case "operator", "reader", "key":
		if _, e := loadSite(a.db.read, b.Site); e != nil {
			return nil, invalid("请指定站点")
		}
		b.Grants = nil
	case "backup":
		b.Site = ""
		for _, g := range b.Grants {
			if !slices.Contains(backupPerms, g) {
				return nil, invalid("未识别的权限")
			}
		}
		if !slices.Contains(b.Grants, "list") {
			b.Grants = append(b.Grants, "list")
		}
	default:
		return nil, invalid("角色无效")
	}
	if e := a.reauth(r.Context(), p, b.Code); e != nil {
		return nil, e
	}
	token := random(32)
	expires := stamp() + 1800
	e := a.approved(r.Context(), p, "invite", object{"name": b.Name, "role": b.Role, "site": b.Site, "grants": b.Grants}, func(t *sql.Tx) error {
		if _, e := t.Exec("DELETE FROM invites WHERE expires<=?", stamp()); e != nil {
			return e
		}
		var count int
		if e := t.QueryRow("SELECT (SELECT count(*) FROM users WHERE name=?)+(SELECT count(*) FROM invites WHERE name=?)", b.Name, b.Name).Scan(&count); e != nil {
			return e
		}
		if count > 0 {
			return invalid("该账号已存在或已邀请")
		}
		if _, e := t.Exec("INSERT INTO invites VALUES(?,?,?,?,?,?,?)", digest(token), random(16), b.Name, b.Role, b.Site, strings.Join(b.Grants, ","), expires); e != nil {
			return e
		}
		return a.audit(t, p.Name, b.Site, "account.invite", object{"name": b.Name, "role": b.Role, "grants": b.Grants})
	})
	return object{"link": a.AdminOrigin + "/admin#invite=" + token, "expires": expires}, e
}
func (a *App) toggleUser(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
	uid := r.PathValue("id")
	if !p.owner() || p.ID == uid {
		return nil, denied
	}
	var b struct {
		Active bool
		Code   string
	}
	if e := decode(r, &b); e != nil {
		return nil, e
	}
	if e := a.reauth(r.Context(), p, b.Code); e != nil {
		return nil, e
	}
	e := a.approved(r.Context(), p, "toggle", object{"id": uid, "active": b.Active}, func(t *sql.Tx) error {
		var name string
		if err := t.QueryRow("UPDATE users SET active=? WHERE id=? AND role!='owner' RETURNING name", b.Active, uid).Scan(&name); err != nil {
			return notFound
		}
		if _, err := t.Exec("DELETE FROM sessions WHERE user_id=?", uid); err != nil {
			return err
		}
		s, err := securityConfig(t)
		if err != nil {
			return err
		}
		if s.Members || s.Restore {
			var count int
			if err = t.QueryRow("SELECT count(*) FROM users WHERE active=1 AND role='backup' AND instr(','||grants||',',',approve,')>0").Scan(&count); err != nil {
				return err
			}
			if count == 0 {
				return invalid("请保留至少一位独立审批人")
			}
		}
		return a.audit(t, p.Name, "", "account.status", object{"name": name, "active": b.Active})
	})
	return object{"success": true}, e
}
func (a *App) revokeInvite(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
	if !p.owner() {
		return nil, denied
	}
	id := r.PathValue("id")
	if !generationRE.MatchString(id) {
		return nil, notFound
	}
	err := a.db.tx(r.Context(), func(t *sql.Tx) error {
		var name string
		if e := t.QueryRow("DELETE FROM invites WHERE id=? AND role!='owner' RETURNING name", id).Scan(&name); e != nil {
			return notFound
		}
		return a.audit(t, p.Name, "", "account.cancel", name)
	})
	return object{"success": true}, err
}
