package platform

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/mail"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Profile values are for display only, never login or account recovery.
type userProfile struct {
	DisplayName string `json:"displayName"`
	Email       string `json:"email"`
}

func (a *App) loadProfile(ctx context.Context, uid string) (userProfile, error) {
	var box string
	err := a.db.read.QueryRowContext(ctx, "SELECT data FROM user_profiles WHERE user_id=?", uid).Scan(&box)
	if errors.Is(err, sql.ErrNoRows) {
		return userProfile{}, nil
	}
	if err != nil {
		return userProfile{}, err
	}
	plain, err := a.decryptField("profile/"+uid, box)
	if err != nil {
		return userProfile{}, err
	}
	return jsonValue[userProfile](string(plain))
}

func (a *App) storeProfile(t *sql.Tx, uid string, plain []byte) error {
	box, err := a.encryptField(t, "profile/"+uid, plain)
	if err != nil {
		return err
	}
	_, err = t.Exec("INSERT INTO user_profiles(user_id,data) VALUES(?,?) ON CONFLICT(user_id) DO UPDATE SET data=excluded.data", uid, box)
	return err
}

func (a *App) updateProfile(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
	var profile userProfile
	if err := decode(r, &profile); err != nil {
		return nil, err
	}
	profile.DisplayName = strings.TrimSpace(profile.DisplayName)
	profile.Email = strings.TrimSpace(profile.Email)
	if utf8.RuneCountInString(profile.DisplayName) > 64 || strings.IndexFunc(profile.DisplayName, unicode.IsControl) >= 0 {
		return nil, invalid("姓名最多 64 个字符，不能包含控制字符")
	}
	if profile.Email != "" {
		addr, err := mail.ParseAddress(profile.Email)
		if len(profile.Email) > 254 || err != nil || addr.Address != profile.Email {
			return nil, invalid("请输入有效的电子邮件地址")
		}
	}
	err := a.db.tx(r.Context(), func(t *sql.Tx) error {
		if err := a.storeProfile(t, p.ID, []byte(asJSON(profile))); err != nil {
			return err
		}
		return a.audit(t, p.Name, "", "account.profile", nil)
	})
	return profile, err
}
