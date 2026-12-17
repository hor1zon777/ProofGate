package platform

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"
)

type retention struct {
	Online int `json:"online"`
	Copies int `json:"copies"`
	Months int `json:"months"`
}

func (r retention) valid() bool {
	return r.Online >= 7 && r.Online <= 3650 && r.Copies >= r.Online && r.Copies <= 3650 && r.Months >= 0 && r.Months <= 120
}

type checkResult struct {
	At       int64  `json:"at"`
	Database bool   `json:"database"`
	Audit    bool   `json:"audit"`
	Detail   string `json:"detail"`
}

func (a *App) lastCheck() checkResult {
	s, e := a.db.meta("integrity")
	if e != nil {
		return checkResult{}
	}
	result, _ := jsonValue[checkResult](s)
	return result
}
func (a *App) runCheck(ctx context.Context) (checkResult, error) {
	result := checkResult{At: stamp(), Database: checkIntegrity(a.db.read) == nil}
	e := a.verifyAudit(ctx)
	result.Audit = e == nil
	if e != nil {
		result.Detail = "审计校验失败"
		if strings.HasPrefix(e.Error(), "审计") {
			result.Detail = e.Error()
		}
	}
	if !result.Database {
		result.Detail = "SQLite 完整性或外键检查失败。" + result.Detail
	}
	_, e = a.db.write.ExecContext(ctx, "INSERT OR REPLACE INTO meta VALUES('integrity',?)", asJSON(result))
	return result, e
}
func (a *App) privateData() bool {
	paths := []string{a.Data, a.path("db"), a.path("backups"), a.db.file}
	if a.MasterKey == "" {
		paths = append(paths, a.path("master.key"))
	} else {
		paths = append(paths, a.MasterKey)
	}
	for _, path := range paths {
		st, e := os.Lstat(path)
		if e != nil || st.Mode()&os.ModeSymlink != 0 || !restricted(path) {
			return false
		}
	}
	return true
}
func (a *App) protectionConditions(active map[string]alarm) {
	if !a.privateData() {
		active["permissions"] = alarm{"warn", "数据目录、数据库或主密钥权限过宽或无法检查，请核对访问权限"}
	}
	result := a.lastCheck()
	if result.At != 0 && (!result.Database || !result.Audit) {
		active["integrity"] = alarm{"critical", result.Detail}
	}
	if a.protectionFailed.Load() {
		active["protection"] = alarm{"critical", "数据保护维护未完成，请检查审计副本及文件权限"}
	}
}
func (a *App) protection(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
	if !p.owner() {
		return nil, denied
	}
	raw, e := a.db.meta("retention")
	if e != nil {
		return nil, e
	}
	cfg, e := jsonValue[retention](raw)
	if e != nil {
		return nil, e
	}
	var files, online int
	if e = a.db.read.QueryRow("SELECT (SELECT count(*) FROM audit_files),(SELECT count(*) FROM audit)").Scan(&files, &online); e != nil {
		return nil, e
	}
	return object{"retention": cfg, "check": a.lastCheck(), "private": a.privateData(), "files": files, "online": online}, nil
}
func (a *App) protectionAction(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
	if !p.owner() {
		return nil, denied
	}
	var b struct {
		Code, Kind, Confirm string
		Retention           retention
	}
	if e := decode(r, &b); e != nil {
		return nil, e
	}
	action := r.PathValue("action")
	if action == "retention" && (!b.Retention.valid() || b.Confirm != "retention") {
		return nil, invalid("请确认在线审计 7–3650 天、副本期限不短于在线期限、月度日志 0–120 个月")
	}
	if action == "export" && b.Kind != "audit" && b.Kind != "events" {
		return nil, invalid("导出范围无效")
	}
	if action != "check" {
		if e := a.reauth(r.Context(), p, b.Code); e != nil {
			return nil, e
		}
	}
	ctx := r.Context()
	switch action {
	case "check":
		if !a.protectionMu.TryLock() {
			return nil, problem(409, "busy", "数据检查正在进行")
		}
		defer a.protectionMu.Unlock()
		if _, e := a.runCheck(ctx); e != nil {
			return nil, e
		}
		return a.protection(w, r, p)
	case "retention":
		a.protectionMu.Lock()
		defer a.protectionMu.Unlock()
		e := a.db.tx(ctx, func(t *sql.Tx) error {
			if _, err := t.Exec("UPDATE meta SET value=? WHERE name='retention'", asJSON(b.Retention)); err != nil {
				return err
			}
			return a.audit(t, p.Name, "", "protection.retention", b.Retention)
		})
		return object{"success": true}, e
	case "export":
		// Export only bounded, structured fields. Free text and correlation
		// identifiers never enter the download.
		stmt := "SELECT id,at,actor,site,action FROM audit ORDER BY id DESC LIMIT 10000"
		if b.Kind == "events" {
			stmt = "SELECT id,at,site,action,stage,version,risk,ms FROM events ORDER BY id DESC LIMIT 10000"
		}
		rows, e := a.db.read.QueryContext(ctx, stmt)
		if e != nil {
			return nil, e
		}
		items, e := rowJSON(rows)
		if e != nil {
			return nil, e
		}
		for _, item := range items {
			if actor, ok := item["actor"].(string); ok {
				item["actor"] = encode(keyed(a.key("export-actor"), actor)[:12])
			}
			for k, v := range item {
				if s, ok := v.(string); ok {
					item[k] = redact(s)
				}
			}
		}
		if e = a.db.tx(ctx, func(t *sql.Tx) error {
			return a.audit(t, p.Name, "", "protection.export", object{"kind": b.Kind, "rows": len(items)})
		}); e != nil {
			return nil, e
		}
		w.Header().Set("Content-Disposition", "attachment; filename=proofgate-"+b.Kind+".json")
		return items, nil
	}
	return nil, notFound
}

func (a *App) maintainProtection(ctx context.Context) error {
	if !a.protectionMu.TryLock() {
		return nil
	}
	defer a.protectionMu.Unlock()
	if e := a.db.timedTx(ctx, 5*time.Minute, a.migrateFields); e != nil {
		return e
	}
	result := a.lastCheck()
	if stamp()-result.At >= 86400 || result.At > stamp() {
		var e error
		if result, e = a.runCheck(ctx); e != nil {
			return e
		}
	}
	if !result.Database || !result.Audit {
		return errors.New("integrity check failed, cleanup suspended")
	}
	if e := a.archiveAudit(ctx); e != nil {
		return e
	}
	raw, e := a.db.meta("retention")
	if e != nil {
		return e
	}
	cfg, e := jsonValue[retention](raw)
	if e != nil || !cfg.valid() {
		return errors.New("invalid retention")
	}
	return a.pruneProtection(ctx, cfg, time.Now().UTC())
}

var monthlyFile = regexp.MustCompile(`^[0-9]{4}-(0[1-9]|1[0-2])\.sqlite$`)

func (a *App) pruneProtection(ctx context.Context, cfg retention, now time.Time) error {
	if !cfg.valid() {
		return errors.New("invalid retention")
	}
	if st, e := os.Lstat(a.path("audit")); e == nil && !st.IsDir() {
		return errors.New("invalid audit directory")
	}
	if cfg.Months > 0 {
		cutoff := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, 1-cfg.Months, 0).Format("2006-01")
		dir := a.path("logs")
		if st, e := os.Lstat(dir); e == nil && !st.IsDir() {
			return errors.New("invalid logs directory")
		}
		files, e := os.ReadDir(dir)
		if e != nil && !os.IsNotExist(e) {
			return e
		}
		for _, file := range files {
			name := file.Name()
			if file.Type().IsRegular() && monthlyFile.MatchString(name) && name[:7] < cutoff {
				if e = os.Remove(a.path("logs", name)); e != nil {
					return e
				}
			}
		}
	}
	// Trim only a complete archived prefix. Never advance the authenticated
	// boundary if the corresponding copy is missing or differs from its hash.
	if err := a.finishPrune(ctx); err != nil {
		return err
	}
	err := a.db.tx(ctx, func(t *sql.Tx) error {
		var raw string
		if e := t.QueryRow("SELECT value FROM meta WHERE name='retention'").Scan(&raw); e != nil {
			return e
		}
		live, e := jsonValue[retention](raw)
		if e != nil || live != cfg {
			return errors.New("retention changed")
		}
		s, e := a.auditState(t)
		if e != nil {
			return e
		}
		var first, last, created int64
		var hash, sig string
		e = t.QueryRow("SELECT first,last,created,hash,signature FROM audit_files WHERE last>? ORDER BY first LIMIT 1", s.Floor).Scan(&first, &last, &created, &hash, &sig)
		if e != nil && e != sql.ErrNoRows {
			return e
		}
		if e == nil && created < now.Unix()-int64(cfg.Online)*86400 {
			if first != s.Floor+1 || sig != a.fileTag(first, last, created, hash) || !a.validCopy(first, last, hash) {
				return errors.New("audit copy invalid")
			}
			rows, err := t.Query(auditSelect+"WHERE a.id BETWEEN ? AND ? ORDER BY a.id", first, last)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				row, err := readAudit(rows)
				if err != nil {
					return err
				}
				if row.ID != s.Floor+1 || a.auditMAC(row, s.Base) != row.Tag {
					return errors.New("audit prefix invalid")
				}
				s.Base, s.Floor = row.Tag, row.ID
			}
			if rows.Err() != nil || s.Floor != last {
				return errors.New("audit prefix missing")
			}
			if _, err = t.Exec("DELETE FROM audit WHERE id<=?", last); err != nil {
				return err
			}
			if _, err = t.Exec("DELETE FROM audit_tags WHERE id<=?", last); err != nil {
				return err
			}
			if err = a.saveState(t, s); err != nil {
				return err
			}
		}
		e = t.QueryRow("SELECT first,last,created,hash,signature FROM audit_files WHERE last<=? AND created<? ORDER BY first LIMIT 1", s.Floor, now.Unix()-int64(cfg.Copies)*86400).Scan(&first, &last, &created, &hash, &sig)
		if e == sql.ErrNoRows {
			return nil
		}
		if e != nil {
			return e
		}
		if first != s.Pruned+1 || sig != a.fileTag(first, last, created, hash) || !a.validCopy(first, last, hash) {
			return errors.New("invalid audit manifest or copy")
		}
		s.Pruned = last
		if e = a.saveState(t, s); e != nil {
			return e
		}
		if _, e = t.Exec("DELETE FROM audit_files WHERE first=?", first); e != nil {
			return e
		}
		_, e = t.Exec("INSERT INTO meta VALUES('audit-prune',?)", asJSON([2]int64{first, last}))
		return e
	})
	if err != nil {
		return err
	}
	return a.finishPrune(ctx)
}

// An interrupted deletion is retried only after the authenticated boundary
// has committed. A failed transaction leaves its required copy untouched.
func (a *App) finishPrune(ctx context.Context) error {
	raw, e := a.db.meta("audit-prune")
	if e == sql.ErrNoRows {
		return nil
	}
	if e != nil {
		return e
	}
	ids, e := jsonValue[[2]int64](raw)
	if e != nil {
		return e
	}
	return a.db.tx(ctx, func(t *sql.Tx) error {
		s, err := a.auditState(t)
		if err != nil {
			return err
		}
		if ids[0] < 1 || ids[0] > ids[1] || ids[1] != s.Pruned {
			return errors.New("invalid audit cleanup boundary")
		}
		if err = os.Remove(a.auditPath(ids[0], ids[1])); err != nil && !os.IsNotExist(err) {
			return err
		}
		_, err = t.Exec("DELETE FROM meta WHERE name='audit-prune'")
		return err
	})
}
