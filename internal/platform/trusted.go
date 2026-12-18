package platform

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
)

const trustLifetime = 30 * 24 * 3600

// The device cookie is independent of the short-lived admin session. Its
// verifier is scoped to this deployment and never leaves the server.
func (a *App) deviceHash(token string) string {
	return encode(keyed(a.key("trusted-device/"+a.epoch), a.AdminOrigin+"\n"+token))
}

func (a *App) deviceCookieHash(r *http.Request) string {
	c, err := r.Cookie(a.cookieName() + "-device")
	if err != nil || len(c.Value) != 43 || !validOrigin(a.AdminOrigin) {
		return ""
	}
	return a.deviceHash(c.Value)
}

func (a *App) setDeviceCookie(w http.ResponseWriter, token string, age int) {
	http.SetCookie(w, &http.Cookie{Name: a.cookieName() + "-device", Value: token, Path: "/",
		Secure: strings.HasPrefix(a.AdminOrigin, "https:"), HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: age})
}

func (a *App) trustedName(r *http.Request) (string, error) {
	hash := a.deviceCookieHash(r)
	if hash == "" {
		return "", nil
	}
	var name string
	err := a.db.read.QueryRowContext(r.Context(), `SELECT u.name FROM trusted_devices d
 JOIN users u ON u.id=d.user_id WHERE d.hash=? AND d.expires>unixepoch() AND u.active=1`, hash).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return name, err
}

// Called in the login transaction after password verification. A remembered
// login rotates the bearer token without extending the original deadline.
func (a *App) rememberDevice(t *sql.Tx, uid, name, session, previous string, reuse bool) (string, int, error) {
	token := random(32)
	hash := a.deviceHash(token)
	if reuse {
		var age int
		err := t.QueryRow(`UPDATE trusted_devices SET hash=?,session_digest=?
 WHERE user_id=? AND hash=? AND expires>unixepoch() RETURNING expires-unixepoch()`,
			hash, digest(session), uid, previous).Scan(&age)
		if errors.Is(err, sql.ErrNoRows) {
			return "", 0, badLogin
		}
		return token, age, err
	}
	// Only a fresh second factor may enroll a new browser. Keep at most five
	// per account and reuse the encrypted login record for the device label.
	if _, err := t.Exec("DELETE FROM trusted_devices WHERE hash=? OR user_id=? AND expires<=unixepoch()", previous, uid); err != nil {
		return "", 0, err
	}
	id := random(16)
	if _, err := t.Exec(`INSERT INTO trusted_devices(id,user_id,hash,session_digest,login_id,expires)
 VALUES(?,?,?,?,(SELECT max(id) FROM login_log WHERE user_id=?),unixepoch()+?)`,
		id, uid, hash, digest(session), uid, trustLifetime); err != nil {
		return "", 0, err
	}
	if _, err := t.Exec(`DELETE FROM trusted_devices WHERE user_id=? AND id NOT IN
 (SELECT id FROM trusted_devices WHERE user_id=? ORDER BY rowid DESC LIMIT 5)`, uid, uid); err != nil {
		return "", 0, err
	}
	return token, trustLifetime, a.audit(t, name, "", "device.trust", object{"id": id})
}
