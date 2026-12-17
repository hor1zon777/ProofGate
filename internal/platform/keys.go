package platform

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

const protectionSchema = `
CREATE TABLE IF NOT EXISTS key_versions(
 site TEXT NOT NULL, purpose TEXT NOT NULL, version INTEGER NOT NULL, permissions TEXT NOT NULL,
 starts INTEGER NOT NULL, expires INTEGER NOT NULL DEFAULT 0, revoked INTEGER NOT NULL DEFAULT 0,
 uses INTEGER NOT NULL DEFAULT 0, last_used INTEGER NOT NULL DEFAULT 0, fingerprint TEXT NOT NULL DEFAULT '',
 PRIMARY KEY(site,purpose,version));
CREATE INDEX IF NOT EXISTS credentials_by_digest ON key_versions(site,fingerprint);
CREATE TABLE IF NOT EXISTS audit_tags(id INTEGER PRIMARY KEY, version INTEGER, tag TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS audit_files(first INTEGER PRIMARY KEY,last INTEGER,created INTEGER,hash TEXT,signature TEXT);
INSERT OR IGNORE INTO meta VALUES('retention','{"online":90,"copies":365,"months":0}');
`

var keyRoles = map[string]string{
	"challenge": "签发与校验挑战", "verify": "签发与核销票据", "archive": "封装备份密钥", "audit": "签署审计记录", "field": "加密敏感字段",
}

const allSitePermissions = "challenges,siteverify,feedback"
const validKey = "revoked=0 AND starts<=unixepoch() AND (expires=0 OR expires>unixepoch())"

func (a *App) purposeKey(purpose string, v int) []byte {
	return a.key("versioned/" + purpose + "/" + strconv.Itoa(v))
}

func currentKey(q queryer, purpose string) (int, error) {
	var version int
	e := q.QueryRow("SELECT version FROM key_versions WHERE site='' AND purpose=? AND "+validKey+" ORDER BY version DESC LIMIT 1", purpose).Scan(&version)
	return version, e
}

func useKey(t *sql.Tx, purpose string, v int) error {
	res, e := t.Exec("UPDATE key_versions SET uses=uses+1,last_used=unixepoch() WHERE site='' AND purpose=? AND version=? AND "+validKey, purpose, v)
	if e != nil {
		return e
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return denied
	}
	return nil
}

func nextKey(t *sql.Tx, purpose string) (int, error) {
	v, e := currentKey(t, purpose)
	if e != nil {
		return 0, e
	}
	return v, useKey(t, purpose, v)
}

func (a *App) initProtection() error {
	return a.db.timedTx(context.Background(), 30*time.Minute, func(t *sql.Tx) error {
		var initialized bool
		if e := t.QueryRow("SELECT EXISTS(SELECT 1 FROM meta WHERE name='protection')").Scan(&initialized); e != nil {
			return e
		}
		if initialized {
			return nil
		}
		for purpose, role := range keyRoles {
			if _, e := t.Exec("INSERT INTO key_versions(site,purpose,version,permissions,starts) VALUES('',?,1,?,?)", purpose, role, stamp()); e != nil {
				return e
			}
		}
		if _, e := t.Exec(`INSERT INTO key_versions(site,purpose,version,permissions,starts,fingerprint)
   SELECT id,'service',key_rev,?,created,secret_hash FROM sites WHERE secret_hash!=''`, allSitePermissions); e != nil {
			return e
		}
		if e := a.migrateFields(t); e != nil {
			return e
		}
		if e := a.seedAudit(t); e != nil {
			return e
		}
		_, e := t.Exec("INSERT INTO meta VALUES('protection','1')")
		return e
	})
}

func (a *App) keys(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
	id := r.URL.Query().Get("site")
	if !p.keys(id) || id == demoID {
		return nil, denied
	}
	rows, e := a.db.read.QueryContext(r.Context(), `SELECT site,purpose,version,permissions,starts,expires,revoked,uses,last_used,
 CASE WHEN revoked!=0 THEN 'revoked' WHEN expires!=0 AND expires<=unixepoch() THEN 'expired'
 WHEN starts>unixepoch() THEN 'scheduled' ELSE 'active' END AS status
 FROM key_versions WHERE site=? ORDER BY purpose,version DESC`, id)
	if e != nil {
		return nil, e
	}
	records, e := rowJSON(rows)
	if e != nil || id != "" {
		return records, e
	}
	archives, err := a.entries()
	if err != nil {
		return nil, err
	}
	retained := map[int64]int{}
	for _, entry := range archives {
		if !entry.Broken {
			retained[int64(entry.KeyVersion)]++
		}
	}
	for _, row := range records {
		if row["purpose"] == "archive" {
			row["backups"] = retained[row["version"].(int64)]
		}
	}
	return records, nil
}

type rotation struct {
	Code, Purpose         string
	Starts, Overlap, Days int64
	Revoke                bool
	Permissions           []string
}

func (b *rotation) validate(id string) error {
	now := stamp()
	if b.Starts == 0 {
		b.Starts = now
	}
	if b.Starts < now-60 || b.Starts > now+365*86400 || b.Overlap < 0 || b.Overlap > 86400 || b.Days < 0 || b.Days > 3650 {
		return invalid("请检查生效时间、重叠期和有效天数")
	}
	b.Starts = max(now, b.Starts)
	if id == "" {
		if _, ok := keyRoles[b.Purpose]; !ok || b.Days != 0 || len(b.Permissions) > 0 {
			return invalid("内部用途密钥配置无效")
		}
		if b.Purpose != "verify" && b.Purpose != "challenge" && b.Overlap != 0 {
			return invalid("此用途只保留历史读取能力，无需重叠")
		}
	} else {
		b.Purpose = "service"
		if b.Permissions != nil && len(b.Permissions) == 0 {
			return invalid("请选择至少一项接口权限")
		}
		if len(b.Permissions) == 0 {
			b.Permissions = strings.Split(allSitePermissions, ",")
		}
		for _, v := range b.Permissions {
			if !grant(allSitePermissions, v) {
				return invalid("未知接口权限")
			}
		}
		slices.Sort(b.Permissions)
		b.Permissions = slices.Compact(b.Permissions)
	}
	if b.Revoke && (b.Starts != now || b.Overlap != 0) {
		return invalid("紧急撤销必须立即生效")
	}
	return nil
}

func (a *App) rotateInternal(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
	if !p.owner() {
		return nil, denied
	}
	return a.rotateKey(r, p, "")
}
func (a *App) rotateKey(r *http.Request, p principal, id string) (any, error) {
	var b rotation
	if e := decode(r, &b); e != nil {
		return nil, e
	}
	if e := b.validate(id); e != nil {
		return nil, e
	}
	if e := a.reauth(r.Context(), p, b.Code); e != nil {
		return nil, e
	}
	var secret string
	out := object{"success": true}
	budget := 5 * time.Second
	if b.Purpose == "field" {
		budget = 5 * time.Minute
	}
	e := a.db.timedTx(r.Context(), budget, func(t *sql.Tx) error {
		now := stamp()
		var ver, pending int
		if err := t.QueryRow("SELECT coalesce(max(version),0)+1,count(*) FILTER(WHERE starts>? AND revoked=0) FROM key_versions WHERE site=? AND purpose=?", now, id, b.Purpose).Scan(&ver, &pending); err != nil {
			return err
		}
		if pending > 0 && !b.Revoke {
			return invalid("已有待生效版本，请等待生效或紧急撤销")
		}
		var e error
		if b.Revoke {
			_, e = t.Exec("UPDATE key_versions SET revoked=?,fingerprint='' WHERE site=? AND purpose=? AND revoked=0", now, id, b.Purpose)
		} else {
			end := b.Starts + b.Overlap
			_, e = t.Exec("UPDATE key_versions SET expires=? WHERE site=? AND purpose=? AND revoked=0 AND (expires=0 OR expires>?)", end, id, b.Purpose, end)
		}
		if e != nil {
			return e
		}
		permissions := keyRoles[b.Purpose]
		fingerprint := ""
		expires := int64(0)
		if id != "" {
			if !b.Revoke {
				secret = "sk_" + random(32)
				fingerprint = digest(secret)
				permissions = strings.Join(b.Permissions, ",")
				if b.Days > 0 {
					expires = b.Starts + 86400*b.Days
				}
			}
			// The challenge epoch changes only on an abrupt cutover. During a
			// handoff, either authorized credential can finish in-flight work.
			var outRev int
			if err := t.QueryRow(`UPDATE sites SET secret_hash=?,active=CASE WHEN ? THEN 0 ELSE active END,
    key_rev=key_rev+?,updated=? WHERE id=? RETURNING key_rev`, fingerprint, b.Revoke, b.Revoke || b.Starts <= now && b.Overlap == 0, now, id).Scan(&outRev); err != nil {
				return notFound
			}
			out["keyRev"] = outRev
		}
		if id == "" || !b.Revoke {
			if _, e = t.Exec("INSERT INTO key_versions(site,purpose,version,permissions,starts,expires,fingerprint) VALUES(?,?,?,?,?,?,?)", id, b.Purpose, ver, permissions, b.Starts, expires, fingerprint); e != nil {
				return e
			}
			out["version"] = ver
		}
		if b.Purpose == "field" && b.Starts <= now {
			if e = a.migrateFields(t); e != nil {
				return e
			}
		}
		action := "key.rotated"
		if b.Revoke {
			action = "key.revoked"
		}
		return a.audit(t, p.Name, id, action, object{"purpose": b.Purpose, "starts": b.Starts, "overlap": b.Overlap, "expires": expires, "version": out["version"], "permissions": permissions})
	})
	out["secret"] = secret
	return out, e
}

func (a *App) keyConditions(active map[string]alarm) error {
	var soon, expired int
	e := a.db.read.QueryRow(`SELECT count(*) FILTER(WHERE expires>unixepoch()),count(*) FILTER(WHERE expires<=unixepoch())
 FROM key_versions k WHERE revoked=0 AND expires>0 AND expires<=unixepoch()+604800 AND site!=''
 AND NOT EXISTS(SELECT 1 FROM key_versions n WHERE n.site=k.site AND n.revoked=0 AND n.version>k.version AND n.starts<=max(k.expires,unixepoch()))`).Scan(&soon, &expired)
	if e != nil {
		return e
	}
	if soon > 0 {
		active["key_expiring"] = alarm{"warn", strconv.Itoa(soon) + " 个站点凭据将在 7 天内到期，请安排轮换"}
	}
	if expired > 0 {
		active["key_expired"] = alarm{"critical", strconv.Itoa(expired) + " 个站点凭据已到期且未衔接新版本"}
	}
	return nil
}

func (a *App) ticketDigest(v int, token string) string {
	return strconv.Itoa(v) + "." + encode(keyed(a.purposeKey("verify/"+a.epoch, v), token))
}
func (a *App) checkTicket(t *sql.Tx, b verifyBody) (string, error) {
	var saved string
	e := t.QueryRow("SELECT coalesce(ticket,'') FROM flows WHERE site=? AND operation=?", b.Site, b.Operation).Scan(&saved)
	if e == sql.ErrNoRows || e == nil && saved == "" {
		return "", nil
	}
	if e != nil {
		return "", e
	}
	prefix, _, ok := strings.Cut(saved, ".")
	v, want := 1, digest(b.Token)
	if ok {
		if v, e = strconv.Atoi(prefix); e != nil || v < 1 {
			return "", nil
		}
		want = a.ticketDigest(v, b.Token)
	}
	if !hmac.Equal([]byte(want), []byte(saved)) {
		return "", nil
	}
	if e = useKey(t, "verify", v); e == denied {
		return "", nil
	}
	return want, e
}
