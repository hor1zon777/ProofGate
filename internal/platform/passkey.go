package platform

import (
	"database/sql"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	wa "github.com/go-webauthn/webauthn/webauthn"
)

type keyUser struct {
	principal
	keys wa.Credentials
}

func (u keyUser) WebAuthnID() []byte                   { return []byte(u.ID) }
func (u keyUser) WebAuthnName() string                 { return u.Name }
func (u keyUser) WebAuthnDisplayName() string          { return u.Name }
func (u keyUser) WebAuthnCredentials() []wa.Credential { return u.keys }

func (a *App) webAuthn() (*wa.WebAuthn, error) {
	origin, _ := url.Parse(a.AdminOrigin)
	return wa.New(&wa.Config{RPID: origin.Hostname(), RPDisplayName: "ProofGate", RPOrigins: []string{a.AdminOrigin},
		AuthenticatorSelection: protocol.AuthenticatorSelection{UserVerification: protocol.VerificationRequired}})
}
func (a *App) saveCeremony(purpose, binding string, options any, session *wa.SessionData) (any, error) {
	id := random(24)
	_, e := a.db.write.Exec("INSERT INTO ceremonies VALUES(?,?,?,?,?)", digest(id), purpose, binding, asJSON(session), stamp()+120)
	return object{"id": id, "options": options}, e
}
func (a *App) takeCeremony(r *http.Request, purpose, binding string) (wa.SessionData, error) {
	var raw string
	if e := a.db.write.QueryRow("DELETE FROM ceremonies WHERE id=? AND purpose=? AND binding=? AND expires>? RETURNING data", digest(r.PathValue("id")), purpose, binding, stamp()).Scan(&raw); e != nil {
		return wa.SessionData{}, badLogin
	}
	return jsonValue[wa.SessionData](raw)
}
func (a *App) keyStart(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
	var b struct{ Code string }
	if e := decode(r, &b); e != nil {
		return nil, e
	}
	auth, e := a.webAuthn()
	if e != nil {
		return nil, e
	}
	if e = a.reauth(r.Context(), p, b.Code); e != nil {
		return nil, e
	}
	u := keyUser{principal: p}
	rows, e := a.db.read.Query("SELECT data FROM passkeys WHERE user_id=?", p.ID)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	for rows.Next() {
		var data string
		if e = rows.Scan(&data); e != nil {
			return nil, e
		}
		key, err := jsonValue[wa.Credential](data)
		if err != nil {
			return nil, err
		}
		u.keys = append(u.keys, key)
	}
	if e = rows.Err(); e != nil {
		return nil, e
	}
	options, session, e := auth.BeginRegistration(u, wa.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired), wa.WithExclusions(u.keys.CredentialDescriptors()))
	if e != nil {
		return nil, e
	}
	c, _ := r.Cookie(a.cookieName())
	return a.saveCeremony("create", digest(c.Value), options, session)
}
func (a *App) keyFinish(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
	auth, e := a.webAuthn()
	if e != nil {
		return nil, e
	}
	label := strings.TrimSpace(r.URL.Query().Get("label"))
	if label == "" || len(label) > 120 {
		return nil, invalid("请输入通行密钥名称")
	}
	c, _ := r.Cookie(a.cookieName())
	session, e := a.takeCeremony(r, "create", digest(c.Value))
	if e != nil {
		return nil, e
	}
	key, e := auth.FinishRegistration(keyUser{principal: p}, session, r)
	if e != nil {
		return nil, invalid("通行密钥绑定失败，请重新验证")
	}
	id := digest(string(key.ID))
	e = a.db.tx(r.Context(), func(t *sql.Tx) error {
		res, err := t.Exec(`INSERT OR IGNORE INTO passkeys SELECT ?,?,?,?,? WHERE (SELECT count(*) FROM passkeys WHERE user_id=?)<12 AND EXISTS(SELECT 1 FROM sessions WHERE digest=? AND user_id=?)`, id, p.ID, label, asJSON(key), stamp(), p.ID, digest(c.Value), p.ID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return invalid("验证器已存在、会话失效或已达到 12 个上限")
		}
		return a.audit(t, p.Name, "", "passkey.add", id)
	})
	return object{"success": true}, e
}
func (a *App) passkeyStart(w http.ResponseWriter, r *http.Request) (any, error) {
	if !a.limiter.allow("passkey:"+clientIP(r), 12, 5*time.Minute) {
		return nil, limited
	}
	auth, e := a.webAuthn()
	if e != nil {
		return nil, e
	}
	options, session, e := auth.BeginDiscoverableLogin()
	if e != nil {
		return nil, e
	}
	binding := random(32)
	http.SetCookie(w, &http.Cookie{Name: a.cookieName() + "-challenge", Value: binding, Path: "/", HttpOnly: true, Secure: strings.HasPrefix(a.AdminOrigin, "https:"), SameSite: http.SameSiteStrictMode, MaxAge: 120})
	return a.saveCeremony("get", digest(binding), options, session)
}
func (a *App) passkeyFinish(w http.ResponseWriter, r *http.Request) (any, error) {
	c, e := r.Cookie(a.cookieName() + "-challenge")
	if e != nil {
		return nil, badLogin
	}
	session, e := a.takeCeremony(r, "get", digest(c.Value))
	if e != nil {
		return nil, e
	}
	auth, e := a.webAuthn()
	if e != nil {
		return nil, e
	}
	var u keyUser
	var raw, id string
	lookup := func(rawID, handle []byte) (wa.User, error) {
		id = digest(string(rawID))
		if err := a.db.read.QueryRow("SELECT u.id,u.name,k.data FROM users u JOIN passkeys k ON k.user_id=u.id WHERE u.id=? AND k.id=? AND u.active=1", string(handle), id).Scan(&u.ID, &u.Name, &raw); err != nil {
			return nil, badLogin
		}
		key, err := jsonValue[wa.Credential](raw)
		if err != nil {
			return nil, err
		}
		u.keys = wa.Credentials{key}
		return u, nil
	}
	key, e := auth.FinishDiscoverableLogin(lookup, session, r)
	if e != nil || key.Authenticator.CloneWarning {
		if u.ID != "" {
			report(a.db.tx(r.Context(), func(t *sql.Tx) error { return a.recordLogin(t, r, u.ID, "failed") }))
		}
		return nil, badLogin
	}
	var token string
	e = a.db.tx(r.Context(), func(t *sql.Tx) error {
		res, err := t.Exec("UPDATE passkeys SET data=? WHERE id=? AND data=? AND user_id=? AND EXISTS(SELECT 1 FROM users WHERE id=? AND active=1)", asJSON(key), id, raw, u.ID, u.ID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return badLogin
		}
		if _, err = t.Exec("UPDATE users SET last_login=? WHERE id=?", stamp(), u.ID); err != nil {
			return err
		}
		if token, err = a.createSession(t, u.ID, r, "passkey"); err != nil {
			return err
		}
		if hash := a.deviceCookieHash(r); hash != "" {
			if _, err = t.Exec("UPDATE trusted_devices SET session_digest=? WHERE hash=? AND user_id=? AND expires>unixepoch()", digest(token), hash, u.ID); err != nil {
				return err
			}
		}
		return a.audit(t, u.Name, "", "login.passkey", id)
	})
	if e != nil {
		return nil, e
	}
	a.sessionCookie(w, token)
	return object{"success": true}, nil
}
