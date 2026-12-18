package platform

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	altcha "github.com/altcha-org/altcha-lib-go/v2"
)

func TestScheduledCredentials(t *testing.T) {
	a := testApp(t)
	admin, otp := ownerFixture(t, a)
	codes := freshCodes(t, a, admin, otp)
	created := parse[struct {
		Site   site
		Secret string
	}](t, request(a, "POST", "/api/sites", object{"name": "rotation", "origins": []string{localOrigin}, "actions": []string{"demo"}}, "", admin))
	id := created.Site.ID
	path := "/api/sites/" + id + "/key"
	issue := func(secret string, status int) altcha.Challenge {
		b := demoInput()
		b.Site = id
		w := request(a, "POST", "/v1/challenges", b, secret, nil)
		if w.Code != status {
			t.Fatalf("challenge got %d want %d", w.Code, status)
		}
		if status == 200 {
			return parse[altcha.Challenge](t, w)
		}
		return altcha.Challenge{}
	}
	old := created.Secret
	ch := issue(old, 200)
	data := parse[object](t, request(a, "POST", path, object{"starts": stamp() + 600, "overlap": 300, "days": 4, "code": codes[0], "permissions": []string{"challenges", "siteverify"}}, "", admin))
	key := data["secret"].(string)
	issue(key, 403)
	issue(old, 200)
	_, e := a.db.write.Exec("UPDATE key_versions SET starts=starts-601,expires=expires-601 WHERE site=?", id)
	must(t, e)
	issue(key, 200)
	issue(old, 200)
	token := parse[object](t, request(a, "POST", "/v1/solutions", solveTest(t, ch), "", nil))
	v := verifyBody{binding{id, localOrigin, "demo", dataString(ch.Parameters.Data, "operation")}, token["token"].(string)}
	parse[object](t, request(a, "POST", "/v1/siteverify", v, key, nil))
	if request(a, "POST", "/v1/feedback", object{"site": id, "operation": v.Operation, "event": random(18), "kind": "completed"}, key, nil).Code != 403 {
		t.Fatal("credential exceeded its scopes")
	}
	active := map[string]alarm{}
	must(t, a.keyConditions(active))
	if _, ok := active["key_expiring"]; !ok {
		t.Fatal("no expiry warning")
	}
	_, e = a.db.write.Exec("UPDATE key_versions SET expires=unixepoch() WHERE site=? AND version=1", id)
	must(t, e)
	issue(old, 403)
	issue(key, 200)
	rows := parse[[]object](t, request(a, "GET", "/api/keys?site="+id, nil, "", admin))
	if len(rows) != 2 || rows[0]["uses"] != 3.0 || rows[1]["status"] != "expired" || strings.Contains(asJSON(rows), key) {
		t.Fatal("invalid metadata", rows)
	}
	backup, e := a.createBackup("manual", "overlap")
	must(t, e)
	parse[object](t, request(a, "POST", path, object{"code": codes[1], "revoke": true}, "", admin))
	issue(key, 403)
	must(t, a.restore(backup.ID))
	issue(key, 403)
	issue(old, 403)
	must(t, a.verifyAudit(t.Context()))
}

func TestPurposeIsolationAndArchiveVersions(t *testing.T) {
	a := testApp(t)
	admin, otp := ownerFixture(t, a)
	codes := freshCodes(t, a, admin, otp)
	rotate := func(purpose string, overlap int) {
		code := codes[0]
		codes = codes[1:]
		parse[object](t, request(a, "POST", "/api/keys", object{"code": code, "purpose": purpose, "overlap": overlap}, "", admin))
	}
	legacy, e := a.createBackup("manual", "original")
	must(t, e)
	profile := userProfile{DisplayName: "林悦", Email: "lin@example.com"}
	parse[userProfile](t, request(a, "POST", "/api/profile", profile, "", admin))
	s, v, _ := makeTicket(t, a)
	raw, e := a.issue(t.Context(), s, demoInput())
	must(t, e)
	proof := solveTest(t, raw.(altcha.Challenge))
	rotate("challenge", 0)
	if _, e = a.solve(t.Context(), proof); e != wrongProof {
		t.Fatal("revoked challenge accepted", e)
	}
	_, e = a.verify(t.Context(), s, v, false)
	must(t, e)
	s, v, _ = makeTicket(t, a)
	rotate("verify", 0)
	if _, e = a.verify(t.Context(), s, v, false); e != invalidTicket {
		t.Fatal("old ticket accepted", e)
	}
	s, v, _ = makeTicket(t, a)
	rotate("verify", 600)
	_, e = a.verify(t.Context(), s, v, false)
	must(t, e)
	rotate("archive", 0)
	newer, e := a.createBackup("manual", "new version")
	must(t, e)
	if legacy.KeyVersion != 1 || newer.KeyVersion != 2 {
		t.Fatal("incorrect archive version")
	}
	rotate("archive", 0)
	rotate("audit", 0)
	rotate("field", 0)
	var box []byte
	var ip, device, uid string
	must(t, a.db.read.QueryRow("SELECT id,otp FROM users").Scan(&uid, &box))
	must(t, a.db.read.QueryRow("SELECT ip,device FROM login_log LIMIT 1").Scan(&ip, &device))
	if !bytes.HasPrefix(box, []byte("pg1.2.")) || bytes.Contains(box, []byte(otp)) || ip == "192.0.2.1" || !strings.HasPrefix(device, "pg1.2.") {
		t.Fatal("fields not migrated")
	}
	decoded, e := a.decryptField("otp/"+uid, string(box))
	must(t, e)
	if string(decoded) != otp {
		t.Fatal("OTP changed")
	}
	parse[object](t, request(a, "GET", "/api/security", nil, "", admin))
	must(t, a.verifyAudit(t.Context()))
	for _, archive := range []archiveInfo{legacy, newer} {
		_, e = a.preview(archive.ID)
		must(t, e)
		must(t, a.restore(archive.ID))
		got, err := a.loadProfile(t.Context(), uid)
		must(t, err)
		if got != profile {
			t.Fatal("current profile was lost after field rotation or restore")
		}
		must(t, a.verifyAudit(t.Context()))
		if version, err := currentKey(a.db.read, "archive"); err != nil || version != 3 {
			t.Fatal("archive rotation rolled back")
		}
	}
	dir := filepath.Join(t.TempDir(), "offline")
	must(t, OfflineRestore(dir, a.backupPath(newer.ID), a.path("master.key")))
	offline, e := Open(Config{Data: dir, Origin: localOrigin})
	must(t, e)
	defer offline.Close()
	must(t, offline.verifyAudit(t.Context()))
	if v, err := currentKey(offline.db.read, "archive"); err != nil || v <= 3 {
		t.Fatal("offline restore reused snapshot version", v, err)
	}
}

func TestAuditTamperingAndRetention(t *testing.T) {
	for _, stmt := range []string{"UPDATE audit SET detail='changed' WHERE id=1", "DELETE FROM audit WHERE id=1", "DELETE FROM audit WHERE id=(SELECT max(id) FROM audit)", "DELETE FROM audit_tags WHERE id=1"} {
		a := testApp(t)
		cookie := owner(t, a)
		must(t, a.verifyAudit(t.Context()))
		_, e := a.db.write.Exec(stmt)
		must(t, e)
		if e = a.verifyAudit(t.Context()); e == nil {
			t.Fatalf("not detected %s", stmt)
		}
		r := parse[struct{ Check checkResult }](t, request(a, "POST", "/api/protection/check", object{}, "", cookie))
		if r.Check.Audit || !strings.Contains(r.Check.Detail, "#") {
			t.Fatal(r.Check)
		}
	}
	a := testApp(t)
	owner(t, a)
	ctx := t.Context()
	must(t, a.archiveAudit(ctx))
	files, e := filepath.Glob(a.path("audit", "*.jsonl"))
	must(t, e)
	if len(files) != 1 {
		t.Fatal(files)
	}
	original, e := os.ReadFile(files[0])
	must(t, e)
	must(t, os.WriteFile(files[0], []byte("truncated"), 0600))
	if a.verifyAudit(ctx) == nil {
		t.Fatal("missing file verification")
	}
	cfg := retention{7, 30, 2}
	_, e = a.db.write.Exec("UPDATE meta SET value=? WHERE name='retention'", asJSON(cfg))
	must(t, e)
	now := time.Now().UTC()
	if a.pruneProtection(ctx, cfg, now.AddDate(0, 0, 8)) == nil {
		t.Fatal("pruned without durable copy")
	}
	must(t, os.WriteFile(files[0], original, 0600))
	must(t, os.MkdirAll(a.path("logs"), 0700))
	must(t, os.WriteFile(a.path("logs", "2000-01.sqlite"), nil, 0600))
	must(t, os.WriteFile(a.path("logs", "keep.sqlite"), nil, 0600))
	must(t, a.pruneProtection(ctx, cfg, now.AddDate(0, 0, 8)))
	if _, e = os.Stat(a.path("logs", "2000-01.sqlite")); !os.IsNotExist(e) {
		t.Fatal("old log retained")
	}
	_, e = os.Stat(a.path("logs", "keep.sqlite"))
	must(t, e)
	must(t, a.verifyAudit(ctx))
	must(t, a.db.tx(ctx, func(tx *sql.Tx) error { return a.audit(tx, "tester", "", "after.prune", nil) }))
	must(t, a.verifyAudit(ctx))
	must(t, a.pruneProtection(ctx, cfg, now.AddDate(0, 0, 31)))
	if _, e = os.Stat(files[0]); !os.IsNotExist(e) {
		t.Fatal("old audit retained")
	}
	must(t, a.verifyAudit(ctx))
}

func TestRedactedExport(t *testing.T) {
	a := testApp(t)
	cookie, secret := ownerFixture(t, a)
	codes := freshCodes(t, a, cookie, secret)
	sensitive := []string{"sk_" + random(32), "-" + random(32)[1:], cookie.Value}
	must(t, a.db.tx(t.Context(), func(tx *sql.Tx) error { return a.audit(tx, "test", "", "test.redaction", sensitive) }))
	must(t, a.archiveAudit(t.Context()))
	files, e := filepath.Glob(a.path("audit", "*.jsonl"))
	must(t, e)
	copy, e := os.ReadFile(files[0])
	must(t, e)
	path := "/api/protection/export"
	if request(a, "POST", path, object{"kind": "audit"}, "", cookie).Code != 400 {
		t.Fatal("missing export MFA")
	}
	for i, kind := range []string{"audit", "events"} {
		w := request(a, "POST", path, object{"kind": kind, "code": codes[i]}, "", cookie)
		parse[[]object](t, w)
		for _, v := range sensitive {
			if strings.Contains(w.Body.String(), v) || bytes.Contains(copy, []byte(v)) {
				t.Fatal("sensitive value exposed")
			}
		}
	}
	_, e = a.db.write.Exec("UPDATE users SET role='reader',site=?", demoID)
	must(t, e)
	for _, url := range []string{path, "/api/keys", "/api/protection/retention"} {
		if request(a, "POST", url, object{}, "", cookie).Code != 403 {
			t.Fatal("reader access", url)
		}
	}
	if request(a, "GET", "/api/keys?site="+demoID, nil, "", cookie).Code != 403 {
		t.Fatal("reader key metadata")
	}
}
