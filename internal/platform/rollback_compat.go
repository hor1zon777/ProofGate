package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Use the schema actually created by the target image. Several releases share
// the same user_version but have different tables, triggers and constraints.
func rollbackSchema(db *sql.DB) (string, error) {
	if e := checkSchema(db); e != nil {
		return "", e
	}
	rows, e := db.Query("SELECT type,name,sql FROM sqlite_schema WHERE name NOT GLOB 'sqlite_*' ORDER BY type,name")
	if e != nil {
		return "", e
	}
	defer rows.Close()
	var schema strings.Builder
	fmt.Fprintf(&schema, "%d/%d\n", appID, schemaVersion)
	for rows.Next() {
		var kind, name, ddl string
		if e = rows.Scan(&kind, &name, &ddl); e != nil {
			return "", e
		}
		schema.WriteString(asJSON([]string{kind, name, strings.ReplaceAll(ddl, "\r\n", "\n")}))
		schema.WriteByte('\n')
	}
	if e = rows.Err(); e != nil {
		return "", e
	}
	return digest(schema.String()), nil
}

func RollbackSchema() (string, error) {
	dir, e := os.MkdirTemp("", "proofgate-schema-")
	if e != nil {
		return "", e
	}
	defer os.RemoveAll(dir)
	db, e := openDB(filepath.Join(dir, "reference.sqlite"), true)
	if e != nil {
		return "", e
	}
	defer db.close()
	return rollbackSchema(db.read)
}

// CheckRollbackData exercises a disposable copy of the current data. The live
// volume is never passed to this command. Verify before opening for writes.
func CheckRollbackData(data, job string, assets fs.FS) error {
	if !updateID.MatchString(job) {
		return errors.New("invalid rollback job")
	}
	gen, e := os.ReadFile(filepath.Join(data, "ACTIVE"))
	if e != nil || !generationRE.Match(gen) {
		return badArchive
	}
	path := filepath.Join(data, "db", string(gen), "platform.sqlite")
	expected, e := RollbackSchema()
	if e != nil {
		return e
	}
	db, e := sql.Open("sqlite", dbURL(path, true))
	if e != nil {
		return e
	}
	actual, e := rollbackSchema(db)
	_ = db.Close()
	if e != nil || actual != expected {
		return errors.New("数据库结构与目标版本不兼容")
	}
	a, e := Open(Config{Data: data, Origin: "http://127.0.0.1:8787", Web: assets})
	if e != nil {
		return e
	}
	defer a.Close()
	p, e := a.updatePlan()
	if e != nil || p.Job != job || p.Kind != "rollback" || p.Mode != "program" || !p.Verified || p.Result != "running" || p.RollbackTo != a.runningVersion() {
		return errors.New("回滚任务或目标版本不匹配")
	}
	if e = verifyCandidate(a.db, a); e != nil {
		return e
	}
	if e = a.verifyAudit(context.Background()); e != nil {
		return e
	}
	if _, e = securityConfig(a.db.read); e != nil {
		return e
	}
	if _, setup, err := a.Configure(Deployment{Demo: "off", Fallback: a.Origin}); err != nil || setup {
		return errors.New("目标版本无法读取当前部署配置")
	}
	// A policy introduced by a newer release must not silently lose fields.
	rows, e := a.db.read.Query("SELECT policy FROM sites")
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if e = rows.Scan(&raw); e != nil {
			return e
		}
		dec := json.NewDecoder(strings.NewReader(raw))
		dec.DisallowUnknownFields()
		var config policy
		if e = dec.Decode(&config); e != nil {
			return errors.New("目标版本不支持当前站点策略")
		}
	}
	if e = rows.Err(); e != nil {
		return e
	}
	if e = probeUpdates(a.db); e != nil {
		return e
	}
	actual, e = rollbackSchema(a.db.read)
	if e != nil || actual != expected {
		return errors.New("试运行后数据库结构发生变化")
	}
	return nil
}
