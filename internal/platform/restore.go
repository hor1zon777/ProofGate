package platform

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func (a *App) preview(id string) (object, error) {
	dir, e := os.MkdirTemp(a.Data, ".preview-")
	if e != nil {
		return nil, e
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "trial.sqlite")
	info, e := unpack(a.backupPath(id), path, a.archiveKey)
	if e != nil {
		return nil, e
	}
	if info.Instance != a.instance || info.ID != id {
		return nil, badArchive
	}
	db, e := openDB(path, false)
	if e != nil {
		return nil, badArchive
	}
	defer db.close()
	if e = verifyCandidate(db, a); e != nil {
		return nil, badArchive
	}
	list := func(db *database) (map[string]site, error) {
		out := map[string]site{}
		rows, e := db.read.Query("SELECT " + siteColumns + " FROM sites")
		if e != nil {
			return nil, e
		}
		defer rows.Close()
		for rows.Next() {
			s, e := scanSite(rows)
			if e != nil {
				return nil, e
			}
			out[s.ID] = s
		}
		return out, rows.Err()
	}
	old, e := list(a.db)
	if e != nil {
		return nil, e
	}
	restored, e := list(db)
	if e != nil {
		return nil, badArchive
	}
	changes := []object{}
	for key, s := range restored {
		prev, ok := old[key]
		kind := "unchanged"
		if !ok {
			kind = "return_disabled"
		} else if prev.Name != s.Name || prev.Active != s.Active || asJSON(prev.Policy) != asJSON(s.Policy) || asJSON(prev.Origins) != asJSON(s.Origins) || asJSON(prev.Actions) != asJSON(s.Actions) {
			kind = "changed"
		}
		changes = append(changes, object{"id": key, "name": s.Name, "state": kind, "before": prev.Version, "after": s.Version, "review": !ok || !prev.Active || !s.Active || asJSON(prev.Policy) != asJSON(s.Policy) || asJSON(prev.Origins) != asJSON(s.Origins) || asJSON(prev.Actions) != asJSON(s.Actions)})
		delete(old, key)
	}
	for key, s := range old {
		changes = append(changes, object{"id": key, "name": s.Name, "state": "removed", "before": s.Version, "after": 0})
	}
	return object{"info": info, "changes": changes, "now": stamp(), "instance": a.instance}, nil
}

func verifyCandidate(db *database, a *App) error {
	key, e := db.meta("key_check")
	if e != nil || key != encode(a.key("database")) {
		return badArchive
	}
	if e = checkIntegrity(db.read); e != nil {
		return e
	}
	rows, e := db.read.Query("SELECT " + siteColumns + " FROM sites")
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		s, e := scanSite(rows)
		if e != nil || s.validate() != nil {
			return badArchive
		}
	}
	return rows.Err()
}

// A restored snapshot must not roll back the administrator, revoke list,
// quotas, MFA counters or service credentials. Keep current security state
// when available. Offline recovery starts with all credentials disabled.
func prepareCandidate(db *database, current string) error {
	ctx := context.Background()
	if current != "" {
		uri, _, _ := strings.Cut(dbURL(current, true), "?")
		if _, e := db.write.Exec("ATTACH DATABASE ? AS live", uri+"?mode=ro"); e != nil {
			return e
		}
		defer db.write.Exec("DETACH DATABASE live")
	}
	return db.timedTx(ctx, 2*time.Hour, func(t *sql.Tx) error {
		if _, e := t.Exec(`DELETE FROM sessions; DELETE FROM trusted_devices; DELETE FROM invites; UPDATE launches SET guarded=0; DELETE FROM ceremonies; DELETE FROM approvals; DELETE FROM passkeys; DELETE FROM recovery_codes; DELETE FROM login_log;
    UPDATE flows SET ticket=NULL, deadline=0, expires=0 WHERE verified IS NULL;`); e != nil {
			return e
		}
		if _, e := t.Exec("UPDATE meta SET value=? WHERE name='epoch'", random(24)); e != nil {
			return e
		}
		if current == "" {
			_, e := t.Exec(`UPDATE users SET active=0;
    UPDATE key_versions SET fingerprint='',revoked=unixepoch() WHERE site!='';
    DELETE FROM audit_files; DELETE FROM meta WHERE name IN ('audit-prune','integrity','docker-updates');
    UPDATE sites SET active=0,secret_hash='',key_rev=key_rev+1;`)
			return e
		}
		_, e := t.Exec(`DELETE FROM main.incidents;
    INSERT INTO main.incidents SELECT * FROM live.incidents;
    DELETE FROM main.meta WHERE name IN ('alert-policy','deployment','security','protection','audit-state','retention','integrity','field-version','audit-prune','docker-updates');
    INSERT INTO main.meta SELECT * FROM live.meta WHERE name IN ('alert-policy','deployment','security','protection','audit-state','retention','integrity','field-version','audit-prune','docker-updates');
    DELETE FROM main.users;
    INSERT INTO main.users SELECT * FROM live.users;
    INSERT INTO main.user_profiles SELECT * FROM live.user_profiles;
    INSERT INTO main.passkeys SELECT * FROM live.passkeys;
    INSERT INTO main.recovery_codes SELECT * FROM live.recovery_codes;
    INSERT INTO main.login_log SELECT * FROM live.login_log;
    INSERT INTO main.approvals SELECT * FROM live.approvals WHERE state IN ('used','rejected');
    DELETE FROM main.buckets;
    INSERT INTO main.buckets SELECT * FROM live.buckets;
    DELETE FROM main.bans;
    INSERT INTO main.bans SELECT * FROM live.bans WHERE site IN (SELECT id FROM main.sites);
    DELETE FROM main.audit;
    INSERT INTO main.audit SELECT * FROM live.audit;
    DELETE FROM main.audit_tags;
    INSERT INTO main.audit_tags SELECT * FROM live.audit_tags;
    DELETE FROM main.audit_files;
    INSERT INTO main.audit_files SELECT * FROM live.audit_files;
    DELETE FROM main.key_versions;
    INSERT INTO main.key_versions SELECT * FROM live.key_versions WHERE site='' OR site IN (SELECT id FROM main.sites);
    UPDATE main.meta SET value=(SELECT value FROM live.meta WHERE name='schedule') WHERE name='schedule';
    UPDATE main.sites AS s SET
      active=CASE WHEN s.active AND EXISTS (SELECT 1 FROM live.sites l WHERE l.id=s.id AND l.active=1 AND l.origins=s.origins AND l.actions=s.actions AND l.policy=s.policy) THEN 1 ELSE 0 END,
      secret_hash=coalesce((SELECT l.secret_hash FROM live.sites l WHERE l.id=s.id),''),
      key_rev=coalesce((SELECT l.key_rev FROM live.sites l WHERE l.id=s.id),s.key_rev)+1;
    `)
		if e != nil {
			return e
		}
		// Keep only the deduplication keys for work performed after the
		// snapshot. Copying complete live flows would corrupt restored analytics.
		_, e = t.Exec(`INSERT OR IGNORE INTO main.spent_operations
    SELECT site,operation,expires FROM live.spent_operations WHERE expires>unixepoch();
    INSERT OR IGNORE INTO main.spent_operations
    SELECT l.site,l.operation,l.created+2592000 FROM live.flows l
    WHERE l.created+2592000>unixepoch()
     AND (l.verified IS NOT NULL OR EXISTS (
       SELECT 1 FROM live.business_results b WHERE b.flow=l.id AND b.result='completed'))
     AND l.site IN (SELECT id FROM main.sites)
     AND NOT EXISTS (SELECT 1 FROM main.flows f WHERE f.site=l.site AND f.operation=l.operation);`)
		return e
	})
}

func (a *App) restore(id string) error {
	a.maintaining.Store(true)
	a.mu.Lock()
	defer a.mu.Unlock()
	reopen := true
	defer func() { a.maintaining.Store(!reopen) }()
	gen := random(16)
	dir := a.path("db", gen)
	if e := os.Mkdir(dir, 0700); e != nil {
		return e
	}
	keep := false
	defer func() {
		if !keep {
			_ = os.RemoveAll(dir)
		}
	}()
	dest := a.dbPath(gen)
	a.progress("重新校验目标快照")
	info, e := unpack(a.backupPath(id), dest, a.archiveKey)
	if e != nil {
		return e
	}
	if info.ID != id || info.Instance != a.instance {
		return badArchive
	}
	if _, e = a.createBackup("safety", "恢复前自动保护"); e != nil {
		return problem(503, "safety_copy_failed", "恢复前备份失败，已取消切换")
	}
	a.progress("同步当前权限与配额")
	candidate, e := openDB(dest, false)
	if e != nil {
		return e
	}
	e = prepareCandidate(candidate, a.db.file)
	if e == nil {
		e = verifyCandidate(candidate, a)
	}
	if closeErr := candidate.close(); e == nil {
		e = closeErr
	}
	if e != nil {
		return e
	}
	prev := a.generation()
	a.progress("切换并检查数据库")
	if e = atomicFile(a.path("SWITCH"), []byte(prev)); e != nil {
		return e
	}
	keep = true
	if e = a.db.close(); e == nil {
		e = a.switchTo(gen, true)
	}
	if e != nil {
		if back := a.switchTo(prev, false); back != nil {
			reopen = false
			return fmt.Errorf("restore failed: %v; rollback failed: %w", e, back)
		}
		keep = false
		return fmt.Errorf("restore rolled back: %w", e)
	}
	// An encrypted, pinned safety copy is already durable at this point.
	if generationRE.MatchString(prev) && prev != gen {
		report(os.RemoveAll(a.path("db", prev)))
	}
	return nil
}

func (a *App) switchTo(gen string, restoring bool) error {
	if !generationRE.MatchString(gen) {
		return errors.New("invalid database generation")
	}
	if e := atomicFile(a.path("ACTIVE"), []byte(gen)); e != nil {
		return e
	}
	db, e := openDB(a.dbPath(gen), false)
	if e != nil {
		return e
	}
	a.db = db
	if e = a.loadState(); e == nil && a.Demo {
		e = a.ensureDemo()
	}
	if e == nil {
		e = verifyCandidate(db, a)
	}
	if e == nil && restoring {
		var count int
		e = db.read.QueryRow("SELECT (SELECT count(*) FROM sessions)+(SELECT count(*) FROM flows WHERE ticket IS NOT NULL)").Scan(&count)
		if e == nil && count != 0 {
			e = errors.New("stale state found in candidate")
		}
	}
	if e == nil {
		e = probeUpdates(db)
	}
	if e == nil {
		e = os.Remove(a.path("SWITCH"))
	}
	if e != nil {
		_ = db.close()
		return e
	}
	syncDir(a.Data)
	return nil
}

// Smoke-test the SQLite one-time transition without leaving test rows.
func probeUpdates(db *database) error {
	t, e := db.write.Begin()
	if e != nil {
		return e
	}
	defer t.Rollback()
	if _, e = t.Exec("INSERT INTO meta VALUES('probe', 'new')"); e != nil {
		return e
	}
	for _, n := range []int64{1, 0} {
		res, e := t.Exec("UPDATE meta SET value='spent' WHERE name='probe' AND value='new'")
		if e != nil {
			return e
		}
		if changed, _ := res.RowsAffected(); changed != n {
			return errors.New("database write check failed")
		}
	}
	return nil
}
func (a *App) recoverInterrupted() error {
	raw, e := os.ReadFile(a.path("SWITCH"))
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	if e != nil {
		return e
	}
	gen := string(raw)
	if !generationRE.MatchString(gen) {
		return errors.New("invalid recovery journal")
	}
	if _, e = inspect(a.dbPath(gen)); e != nil {
		return e
	}
	if e = atomicFile(a.path("ACTIVE"), raw); e != nil {
		return e
	}
	if e = a.journal(job{ID: random(12), Actor: "system", Action: "rollback", Target: gen, Status: "success", Started: stamp(), Finished: stamp()}); e != nil {
		return e
	}
	return os.Remove(a.path("SWITCH"))
}

func OfflineRestore(dir, archive, keyPath string) error {
	if keyPath == "" {
		return errors.New("supply -master-key with the original key file")
	}
	target, e := filepath.Abs(dir)
	if e != nil {
		return e
	}
	if _, e = os.Lstat(target); !errors.Is(e, os.ErrNotExist) {
		return errors.New("offline recovery requires a new, nonexistent data directory")
	}
	key, e := os.ReadFile(keyPath)
	if e != nil || len(key) != 32 {
		return errors.New("invalid master key file")
	}
	stage, e := os.MkdirTemp(filepath.Dir(target), ".offline-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(stage)
	if e = privateDirectory(stage); e != nil {
		return e
	}
	a := &App{Config: Config{Data: stage}, master: key}
	gen := random(16)
	if e = os.MkdirAll(filepath.Dir(a.dbPath(gen)), 0700); e != nil {
		return e
	}
	if _, e = unpack(archive, a.dbPath(gen), a.archiveKey); e != nil {
		return e
	}
	candidate, e := openDB(a.dbPath(gen), false)
	if e != nil {
		return e
	}
	if e = prepareCandidate(candidate, ""); e == nil {
		e = verifyCandidate(candidate, a)
	}
	if e == nil {
		a.db = candidate
		e = a.loadState()
	}
	if e == nil {
		e = candidate.timedTx(context.Background(), 30*time.Minute, func(t *sql.Tx) error {
			// An offline snapshot has no live revocation state or external audit
			// files. Rebuild copies from the surviving signed prefix and start a
			// fresh generation for all writes, including previously scheduled keys.
			s, err := a.auditState(t)
			if err != nil {
				return err
			}
			s.Copied, s.Pruned = s.Floor, s.Floor
			if err = a.saveState(t, s); err != nil {
				return err
			}
			now := stamp()
			if _, err = t.Exec("UPDATE key_versions SET revoked=? WHERE site='' AND revoked=0", now); err != nil {
				return err
			}
			if _, err = t.Exec(`INSERT INTO key_versions(site,purpose,version,permissions,starts)
     SELECT '',purpose,max(?,max(version)+1),max(permissions),? FROM key_versions WHERE site='' GROUP BY purpose`, now, now); err != nil {
				return err
			}
			if err = a.migrateFields(t); err != nil {
				return err
			}
			return a.audit(t, "system", "", "recovery.offline", nil)
		})
		if e == nil {
			e = a.verifyAudit(context.Background())
		}
	}
	if err := candidate.close(); e == nil {
		e = err
	}
	if e != nil {
		return e
	}
	if e = atomicFile(a.path("master.key"), key); e != nil {
		return e
	}
	if e = atomicFile(a.path("ACTIVE"), []byte(gen)); e != nil {
		return e
	}
	if e = os.Rename(stage, target); e != nil {
		return e
	}
	fmt.Println("已恢复到新目录。旧管理员和站点均已停用。启动服务时用 -recover-owner 初始化新管理员，复核配置并轮换密钥后再启用站点。")
	return nil
}
