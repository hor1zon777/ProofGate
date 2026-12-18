package platform

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/netip"
	"strings"
)

const securitySchema = `
CREATE TABLE IF NOT EXISTS user_profiles(user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE, data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS session_info(
 digest TEXT PRIMARY KEY REFERENCES sessions(digest) ON DELETE CASCADE,
 id TEXT UNIQUE, started INTEGER, device TEXT, ip TEXT);
INSERT OR IGNORE INTO session_info SELECT digest,lower(hex(randomblob(16))),seen,'旧版会话','' FROM sessions;
CREATE TABLE IF NOT EXISTS recovery_codes(user_id TEXT REFERENCES users(id) ON DELETE CASCADE, hash TEXT PRIMARY KEY);
CREATE TABLE IF NOT EXISTS passkeys(id TEXT PRIMARY KEY, user_id TEXT REFERENCES users(id) ON DELETE CASCADE, label TEXT, data TEXT, created INTEGER);
CREATE TABLE IF NOT EXISTS ceremonies(id TEXT PRIMARY KEY, purpose TEXT, binding TEXT, data TEXT, expires INTEGER);
CREATE TABLE IF NOT EXISTS login_log(id INTEGER PRIMARY KEY, user_id TEXT, at INTEGER, ip TEXT, device TEXT, method TEXT, alert TEXT, handler TEXT DEFAULT '', result TEXT DEFAULT '');
CREATE INDEX IF NOT EXISTS login_history ON login_log(user_id,at);
CREATE TABLE IF NOT EXISTS trusted_devices(
 id TEXT PRIMARY KEY, user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 hash TEXT NOT NULL UNIQUE, session_digest TEXT NOT NULL,
 login_id INTEGER NOT NULL REFERENCES login_log(id) ON DELETE CASCADE, expires INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS trusted_user ON trusted_devices(user_id);
CREATE INDEX IF NOT EXISTS trusted_login ON trusted_devices(login_id);
CREATE TRIGGER IF NOT EXISTS revoke_device_access AFTER UPDATE OF active,password ON users
 WHEN new.active=0 OR new.password!=old.password
 BEGIN DELETE FROM trusted_devices WHERE user_id=new.id; END;
CREATE TABLE IF NOT EXISTS approvals(id TEXT PRIMARY KEY, applicant TEXT, action TEXT, target TEXT, expires INTEGER, reviewer TEXT DEFAULT '', state TEXT DEFAULT 'pending');
INSERT OR IGNORE INTO meta VALUES('security','{"idle":30,"hours":8,"networks":""}');
`

type securityPolicy struct {
	Idle     int64  `json:"idle"`
	Hours    int64  `json:"hours"`
	Networks string `json:"networks"`
	Restore  bool   `json:"restore"`
	Members  bool   `json:"members"`
}

func securityConfig(q queryer) (securityPolicy, error) {
	var raw string
	if e := q.QueryRow("SELECT value FROM meta WHERE name='security'").Scan(&raw); e != nil {
		return securityPolicy{}, e
	}
	return jsonValue[securityPolicy](raw)
}
func (s securityPolicy) allows(ip string) bool {
	list := strings.Fields(s.Networks)
	addr, _ := netip.ParseAddr(ip)
	allowed := len(list) == 0
	for _, item := range list {
		prefix, e := netip.ParsePrefix(item)
		if e != nil {
			return false
		}
		allowed = allowed || prefix.Contains(addr.Unmap())
	}
	return allowed
}

func (a *App) recordLogin(t *sql.Tx, r *http.Request, uid, method string) error {
	ua := []rune(r.UserAgent())
	device := string(ua[:min(180, len(ua))])
	ip := clientIP(r)
	index := a.deviceIndex(uid, ip, device)
	box, e := a.protectDevice(t, uid, ip, device)
	if e != nil {
		return e
	}
	alert := ""
	switch method {
	case "failed":
		alert = "登录失败"
	case "recovery":
		alert = "使用恢复码登录"
	default:
		var known, prior bool
		if e := t.QueryRow(`SELECT EXISTS(SELECT 1 FROM login_log WHERE user_id=? AND method!='failed' AND ip=?),
 EXISTS(SELECT 1 FROM login_log WHERE user_id=? AND method!='failed')`, uid, index, uid).Scan(&known, &prior); e != nil {
			return e
		}
		if prior && !known {
			alert = "新的登录设备或地址"
		}
	}
	_, e = t.Exec("INSERT INTO login_log(user_id,at,ip,device,method,alert) VALUES(?,?,?,?,?,?)", uid, stamp(), index, box, method, alert)
	return e
}

func (a *App) security(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
	s, e := securityConfig(a.db.read)
	if e != nil {
		return nil, e
	}
	c, _ := r.Cookie(a.cookieName())
	var remaining int
	if e = a.db.read.QueryRow("SELECT count(*) FROM recovery_codes WHERE user_id=?", p.ID).Scan(&remaining); e != nil {
		return nil, e
	}
	out := object{"remaining": remaining}
	if p.owner() {
		out["settings"] = s
		out["cdn"] = a.cdnStatus(r, s)
	}
	query := func(key, stmt string, args ...any) {
		if e != nil {
			return
		}
		var rows *sql.Rows
		rows, e = a.db.read.QueryContext(r.Context(), stmt, args...)
		if e == nil {
			out[key], e = rowJSON(rows)
		}
	}
	query("sessions", `SELECT i.id,started,seen,ip,device,s.digest=? AS current FROM sessions s JOIN session_info i USING(digest)
 WHERE user_id=? AND seen>? AND expires>? AND started>? ORDER BY seen DESC`, digest(c.Value), p.ID, stamp()-60*s.Idle, stamp(), stamp()-3600*s.Hours)
	query("keys", "SELECT id,label,created FROM passkeys WHERE user_id=? ORDER BY created DESC", p.ID)
	query("devices", `SELECT d.id,l.at AS created,d.expires,l.ip,l.device,d.hash=? AS current
 FROM trusted_devices d JOIN login_log l ON l.id=d.login_id AND l.user_id=d.user_id
 WHERE d.user_id=? AND d.expires>unixepoch() ORDER BY d.rowid DESC`, a.deviceCookieHash(r), p.ID)
	query("history", `SELECT l.id,user_id,at,name,ip,device,method,alert,handler,result FROM login_log l JOIN users u ON u.id=l.user_id WHERE user_id=? ORDER BY l.id DESC LIMIT 50`, p.ID)
	query("alerts", `SELECT l.id,user_id,at,name,ip,device,method,alert,handler,result FROM login_log l JOIN users u ON u.id=l.user_id WHERE (user_id=? OR ?) AND alert!='' ORDER BY (handler='') DESC,l.id DESC LIMIT 100`, p.ID, p.owner())
	query("requests", `SELECT a.id,u.name,action,target,expires,reviewer,state,applicant!=? AND ? AS eligible FROM approvals a JOIN users u ON u.id=a.applicant WHERE (applicant=? OR ?) AND expires>? ORDER BY a.rowid DESC LIMIT 100`, p.ID, p.backup("approve"), p.ID, p.backup("approve"), stamp())
	if e != nil {
		return nil, e
	}
	for _, section := range []string{"sessions", "devices", "history", "alerts"} {
		for _, entry := range out[section].([]object) {
			uid, ok := entry["user_id"].(string)
			if !ok {
				uid = p.ID
			}
			delete(entry, "user_id")
			pair, err := a.revealDevice(uid, entry["device"].(string))
			if err != nil {
				return nil, err
			}
			entry["ip"], entry["device"] = pair[0], pair[1]
		}
	}
	return out, e
}
func (a *App) securityAction(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
	var b struct {
		ID, Code, Confirm, Result string
		Settings                  securityPolicy
	}
	if e := decode(r, &b); e != nil {
		return nil, e
	}
	action := r.PathValue("action")
	out := object{"success": true}
	if action == "settings" && !p.owner() || action == "approve" && !p.backup("approve") {
		return nil, denied
	}
	if action == "remove" && (b.Confirm != b.ID || b.ID == "") {
		return nil, invalid("请确认要移除的通行密钥编号")
	}
	if action != "revoke" && action != "forget" && action != "resolve" {
		if e := a.reauth(r.Context(), p, b.Code); e != nil {
			return nil, e
		}
	}
	clearDevice := false
	run := func(t *sql.Tx) error {
		var res sql.Result
		var e error
		switch action {
		case "settings":
			s := b.Settings
			check := a.previewIP(r, a.proxy.Load(), s)
			if s.Idle < 1 || s.Idle > 1440 || s.Hours < 1 || s.Hours > 168 || len(s.Networks) > 2048 || check.Problem != "" {
				return invalid("检查超时时间和 CIDR 格式，须包含当前地址 " + check.Effective)
			}
			if s.Restore || s.Members {
				var n int
				if e = t.QueryRow("SELECT count(*) FROM users WHERE active=1 AND role='backup' AND instr(','||grants||',',',approve,')>0").Scan(&n); e != nil {
					return e
				}
				if n == 0 {
					return invalid("请先邀请并激活至少一名具有审批权限的备份管理员")
				}
			}
			prior, err := securityConfig(t)
			if err != nil {
				return err
			}
			// Extending a timeout must not bring previously expired sessions back.
			if _, e = t.Exec("DELETE FROM sessions WHERE seen<=? OR digest IN (SELECT digest FROM session_info WHERE started<=?)", stamp()-60*min(s.Idle, prior.Idle), stamp()-3600*min(s.Hours, prior.Hours)); e != nil {
				return e
			}
			if _, e = t.Exec("UPDATE meta SET value=? WHERE name='security'", asJSON(s)); e != nil {
				return e
			}
			return a.audit(t, p.Name, "", "security.settings", s)
		case "codes":
			if _, e = t.Exec("DELETE FROM recovery_codes WHERE user_id=?", p.ID); e != nil {
				return e
			}
			codes := make([]string, 10)
			for i := range codes {
				codes[i] = random(16)
				if _, e = t.Exec("INSERT INTO recovery_codes VALUES(?,?)", p.ID, digest(codes[i])); e != nil {
					return e
				}
			}
			out["codes"] = codes
		case "revoke":
			if _, e = t.Exec(`DELETE FROM trusted_devices WHERE user_id=? AND
 (?='all' OR session_digest IN (SELECT digest FROM session_info WHERE id=?))`, p.ID, b.ID, b.ID); e != nil {
				return e
			}
			clearDevice = b.ID == "all"
			res, e = t.Exec("DELETE FROM sessions WHERE user_id=? AND (?='all' OR digest IN (SELECT digest FROM session_info WHERE id=?))", p.ID, b.ID, b.ID)
		case "forget":
			var hash string
			e = t.QueryRow("DELETE FROM trusted_devices WHERE user_id=? AND id=? RETURNING hash", p.ID, b.ID).Scan(&hash)
			if errors.Is(e, sql.ErrNoRows) {
				return notFound
			}
			clearDevice = hash == a.deviceCookieHash(r)
		case "remove":
			res, e = t.Exec("DELETE FROM passkeys WHERE user_id=? AND id=?", p.ID, b.ID)
		case "resolve":
			if strings.TrimSpace(b.Result) == "" || len(b.Result) > 400 {
				return invalid("请输入简短处理结果")
			}
			res, e = t.Exec("UPDATE login_log SET handler=?,result=? WHERE id=? AND alert!='' AND handler='' AND (user_id=? OR ?)", p.Name, b.Result, b.ID, p.ID, p.owner())
		case "approve":
			if b.Result != "approved" && b.Result != "rejected" {
				return invalid("请选择批准或拒绝")
			}
			res, e = t.Exec("UPDATE approvals SET reviewer=?,state=? WHERE id=? AND applicant!=? AND expires>? AND state='pending'", p.Name, b.Result, b.ID, p.ID, stamp())
		default:
			return notFound
		}
		if e != nil {
			return e
		}
		if res != nil {
			if n, _ := res.RowsAffected(); n == 0 {
				return notFound
			}
		}
		return a.audit(t, p.Name, "", "security."+action, object{"id": b.ID, "result": b.Result})
	}
	var err error
	if action == "settings" {
		a.accessMu.Lock()
		defer a.accessMu.Unlock()
		err = a.approved(r.Context(), p, "settings", b.Settings, run)
	} else {
		err = a.db.tx(r.Context(), run)
	}
	if err == nil && clearDevice {
		a.setDeviceCookie(w, "", -1)
	}
	return out, err
}

// Bind consent to the canonical operation, consume it with the mutation.
// A waiting request commits only the application and its audit event.
func (a *App) approved(ctx context.Context, p principal, action string, target any, run func(*sql.Tx) error) error {
	waiting := false
	e := a.db.tx(ctx, func(t *sql.Tx) error {
		s, e := securityConfig(t)
		if e != nil {
			return e
		}
		required := s.Members
		switch action {
		case "restore", "update.rollback":
			required = s.Restore
		case "settings", "cdn":
			required = s.Members || s.Restore
		}
		if !required {
			return run(t)
		}
		body := asJSON(target)
		var id, state string
		e = t.QueryRow(`SELECT id,state FROM approvals WHERE applicant=? AND action=? AND target=? AND expires>? AND state IN ('pending','approved') ORDER BY rowid DESC LIMIT 1`, p.ID, action, body, stamp()).Scan(&id, &state)
		if errors.Is(e, sql.ErrNoRows) {
			waiting = true
			id = random(16)
			if _, e = t.Exec("INSERT INTO approvals(id,applicant,action,target,expires) VALUES(?,?,?,?,?)", id, p.ID, action, body, stamp()+600); e != nil {
				return e
			}
			return a.audit(t, p.Name, "", "approval.request", object{"id": id, "action": action, "target": target})
		}
		if e != nil {
			return e
		}
		if state == "pending" {
			waiting = true
			return nil
		}
		if _, e = t.Exec("UPDATE approvals SET state='used' WHERE id=?", id); e != nil {
			return e
		}
		if e = a.audit(t, p.Name, "", "approval.used", object{"id": id, "action": action, "target": target}); e != nil {
			return e
		}
		return run(t)
	})
	if e == nil && waiting {
		return problem(409, "approval_required", "已申请双人审批。请另一位审批人在安全中心批准，10 分钟内重新提交相同操作。")
	}
	return e
}
