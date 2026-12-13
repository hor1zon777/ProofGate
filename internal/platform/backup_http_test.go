package platform

import (
	"bytes"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pquerna/otp/totp"
)

func TestSetupFileAndExportImport(t *testing.T) {
	a := testApp(t)
	setup, e := a.Bootstrap(false)
	must(t, e)
	filename, e := a.SaveSetup(setup)
	must(t, e)
	_, token, _ := strings.Cut(setup, "#invite=")
	otp := func(offset int) string {
		v, e := totp.GenerateCode(a.inviteOTP(token), time.Now().Add(time.Duration(offset)*30*time.Second))
		must(t, e)
		return v
	}
	response := request(a, "POST", "/api/register", object{"token": token, "password": random(20), "code": otp(-1)}, "", nil)
	parse[object](t, response)
	if _, e = os.Stat(filename); !os.IsNotExist(e) {
		t.Fatal("setup file should be retired after enrollment")
	}
	cookie := response.Result().Cookies()[0]
	backup, e := a.createBackup("manual", "export/import")
	must(t, e)
	_, e = a.createBackup("manual", "retained")
	must(t, e)
	path := "/api/backups/" + backup.ID + "/"
	exported := request(a, "POST", path+"export", object{"code": otp(0)}, "", cookie)
	expected, e := os.ReadFile(a.backupPath(backup.ID))
	must(t, e)
	if exported.Code != 200 || !bytes.Equal(expected, exported.Body.Bytes()) {
		t.Fatal("download mismatch", exported.Code)
	}
	parse[object](t, request(a, "POST", path+"delete", object{"code": otp(1)}, "", cookie))
	if _, e = os.Stat(a.backupPath(backup.ID)); !os.IsNotExist(e) {
		t.Fatal("archive not removed")
	}
	r := httptest.NewRequest("POST", localOrigin+"/api/backups/import", bytes.NewReader(expected))
	r.Header.Set("Content-Type", "application/octet-stream")
	r.Header.Set("Origin", localOrigin)
	r.Header.Set("X-Pow-Request", "1")
	r.AddCookie(cookie)
	recorder := httptest.NewRecorder()
	a.Handler().ServeHTTP(recorder, r)
	imported := parse[archiveInfo](t, recorder)
	if imported != backup || !a.flags(backup.ID).Pinned || !a.flags(backup.ID).Imported {
		t.Fatal("import must preserve and pin backup")
	}
	parse[object](t, request(a, "POST", path+"check", object{}, "", cookie))
	if request(a, "POST", path+"restore", object{"confirm": backup.ID}, "", cookie).Code != 400 {
		t.Fatal("restore must require preview")
	}
}
func TestSeparateMasterKey(t *testing.T) {
	dir := t.TempDir()
	key := filepath.Join(dir, "external.key")
	cfg := Config{Origin: localOrigin, Data: filepath.Join(dir, "private"), MasterKey: key}
	if db, e := Open(cfg); e == nil {
		db.Close()
		t.Fatal("missing external key")
	}
	must(t, os.WriteFile(key, bytesN(32), 0600))
	a, e := Open(cfg)
	must(t, e)
	if _, e = os.Stat(a.path("master.key")); !os.IsNotExist(e) {
		t.Error("external key must stay outside data directory")
	}
	a.Close()
	must(t, os.WriteFile(key, bytesN(32), 0600))
	if b, e := Open(cfg); e == nil {
		b.Close()
		t.Fatal("wrong key must block startup")
	}
}

func TestSiteKeyLifecycle(t *testing.T) {
	a := testApp(t)
	link, e := a.Bootstrap(false)
	must(t, e)
	_, token, _ := strings.Cut(link, "#invite=")
	otp := func(offset int) string {
		v, e := totp.GenerateCode(a.inviteOTP(token), time.Now().Add(time.Duration(offset)*30*time.Second))
		must(t, e)
		return v
	}
	response := request(a, "POST", "/api/register", object{"token": token, "password": random(20), "code": otp(-1)}, "", nil)
	parse[object](t, response)
	cookie := response.Result().Cookies()[0]
	s := parse[struct {
		Site   site
		Secret string
	}](t, request(a, "POST", "/api/sites", object{"name": "key-test", "origins": []string{localOrigin}, "actions": []string{"demo"}}, "", cookie))
	b := demoInput()
	b.Site = s.Site.ID
	parse[object](t, request(a, "POST", "/v1/challenges", b, s.Secret, nil))
	copy, e := a.createBackup("manual", "pre-rotation")
	must(t, e)
	endpoint := "/api/sites/" + b.Site + "/key"
	rotated := parse[object](t, request(a, "POST", endpoint, object{"code": otp(0)}, "", cookie))
	b.Operation = random(16)
	if request(a, "POST", "/v1/challenges", b, s.Secret, nil).Code != 403 {
		t.Fatal("old credential usable")
	}
	parse[object](t, request(a, "POST", "/v1/challenges", b, rotated["secret"].(string), nil))
	parse[object](t, request(a, "POST", endpoint, object{"code": otp(1), "revoke": true}, "", cookie))
	must(t, a.restore(copy.ID))
	current, e := loadSite(a.db.read, b.Site)
	must(t, e)
	if current.Active || current.Secret != "" {
		t.Fatal("restore should preserve revocation")
	}
}
