package platform

import (
	"database/sql"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
)

// Bind ciphertext to its field and account. A version prefix selects the
// read key, while every write uses the newest active field key.
func (a *App) encryptField(t *sql.Tx, label string, plain []byte) (string, error) {
	v, e := nextKey(t, "field")
	if e != nil {
		return "", e
	}
	box, e := seal(a.purposeKey("field", v), plain, []byte(label))
	if e != nil {
		return "", e
	}
	return "pg1." + strconv.Itoa(v) + "." + encode(box), nil
}
func (a *App) decryptField(label, value string) ([]byte, error) {
	parts := strings.Split(value, ".")
	if len(parts) != 3 || parts[0] != "pg1" {
		return nil, errors.New("invalid encrypted field")
	}
	v, e := strconv.Atoi(parts[1])
	if e != nil || v < 1 {
		return nil, errors.New("invalid field version")
	}
	box, e := base64.RawURLEncoding.DecodeString(parts[2])
	if e != nil {
		return nil, e
	}
	return unseal(a.purposeKey("field", v), box, []byte(label))
}
func (a *App) deviceIndex(uid, ip, device string) string {
	return encode(keyed(a.key("device-index"), asJSON([]string{uid, ip, device})))
}
func (a *App) protectDevice(t *sql.Tx, uid, ip, device string) (string, error) {
	return a.encryptField(t, "login/"+uid, []byte(asJSON([2]string{ip, device})))
}
func (a *App) revealDevice(uid, box string) ([2]string, error) {
	raw, e := a.decryptField("login/"+uid, box)
	if e != nil {
		return [2]string{}, e
	}
	return jsonValue[[2]string](string(raw))
}

func (a *App) migrateFields(t *sql.Tx) error {
	v, e := currentKey(t, "field")
	if e != nil {
		return e
	}
	var old int
	if e = t.QueryRow("SELECT coalesce((SELECT value FROM meta WHERE name='field-version'),0)").Scan(&old); e != nil {
		return e
	}
	if old == v {
		return nil
	}
	// Bound memory while rewriting historical records in rowid order.
	for _, table := range []string{"users", "user_profiles", "login_log", "session_info"} {
		var cursor int64
		for {
			cols := "user_id AS uid,ip,device"
			if table == "users" {
				cols = "id AS uid,otp"
			}
			if table == "user_profiles" {
				cols = "user_id AS uid,data"
			}
			if table == "session_info" {
				cols = "(SELECT user_id FROM sessions WHERE digest=session_info.digest) AS uid,ip,device"
			}
			rows, err := t.Query("SELECT rowid AS rid,"+cols+" FROM "+table+" WHERE rowid>? ORDER BY rowid LIMIT 200", cursor)
			if err != nil {
				return err
			}
			items, err := rowJSON(rows)
			if err != nil {
				return err
			}
			if len(items) == 0 {
				break
			}
			for _, item := range items {
				cursor = item["rid"].(int64)
				uid, ok := item["uid"].(string)
				if !ok {
					return errors.New("invalid user reference")
				}
				if table == "user_profiles" {
					box, _ := item["data"].(string)
					plain, err := a.decryptField("profile/"+uid, box)
					if err != nil {
						return err
					}
					if err = a.storeProfile(t, uid, plain); err != nil {
						return err
					}
					continue
				}
				if table == "users" {
					box, ok := item["otp"].([]byte)
					if !ok {
						return errors.New("invalid OTP data")
					}
					var plain []byte
					if old == 0 {
						plain, err = unseal(a.key("otp"), box, []byte(uid))
					} else {
						plain, err = a.decryptField("otp/"+uid, string(box))
					}
					if err != nil {
						return err
					}
					encrypted, err := a.encryptField(t, "otp/"+uid, plain)
					if err != nil {
						return err
					}
					if _, err = t.Exec("UPDATE users SET otp=? WHERE id=?", []byte(encrypted), uid); err != nil {
						return err
					}
					continue
				}
				ip, ok := item["ip"].(string)
				if !ok {
					return errors.New("invalid IP record")
				}
				device, ok := item["device"].(string)
				if !ok {
					return errors.New("invalid device record")
				}
				if old != 0 {
					pair, err := a.revealDevice(uid, device)
					if err != nil {
						return err
					}
					ip, device = pair[0], pair[1]
				}
				box, err := a.protectDevice(t, uid, ip, device)
				if err != nil {
					return err
				}
				if _, err = t.Exec("UPDATE "+table+" SET ip=?,device=? WHERE rowid=?", a.deviceIndex(uid, ip, device), box, cursor); err != nil {
					return err
				}
			}
		}
	}
	_, e = t.Exec("INSERT OR REPLACE INTO meta VALUES('field-version',?)", v)
	return e
}
