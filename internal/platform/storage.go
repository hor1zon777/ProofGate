package platform

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

const schemaVersion = 1
const appID = 1347376946

type database struct {
	write, read *sql.DB
	file        string
}

func dbURL(path string, readonly bool) string {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	u := url.URL{Scheme: "file", Path: p}
	args := "_pragma=foreign_keys(1)&_pragma=busy_timeout(2500)&_pragma=trusted_schema(0)"
	if readonly {
		return u.String() + "?mode=ro&_pragma=query_only(1)&" + args
	}
	return u.String() + "?_txlock=immediate&_pragma=synchronous(FULL)&_pragma=secure_delete(ON)&" + args
}
func openDB(path string, init bool) (*database, error) {
	if !init {
		if _, err := os.Stat(path); err != nil {
			return nil, err
		}
	}
	if init {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return nil, err
		}
		if err = f.Close(); err != nil {
			return nil, err
		}
	}
	w, e := sql.Open("sqlite", dbURL(path, false))
	if e != nil {
		return nil, e
	}
	w.SetMaxOpenConns(1)
	db := &database{write: w, file: path}
	ok := false
	defer func() {
		if !ok {
			db.close()
		}
	}()
	var mode string
	if e = w.QueryRow("PRAGMA journal_mode=WAL").Scan(&mode); e != nil || mode != "wal" {
		return nil, fmt.Errorf("failed to enable WAL: %s %v", mode, e)
	}
	if init {
		e = db.tx(context.Background(), func(t *sql.Tx) error {
			if _, e := t.Exec(schema); e != nil {
				return e
			}
			_, e := t.Exec("INSERT INTO meta VALUES('instance',?),('epoch',?),('schedule',?),('born',?)", random(12), random(24), asJSON(defaultPlan()), stamp())
			return e
		})
		if e != nil {
			return nil, e
		}
	}
	if e = checkSchema(w); e != nil {
		return nil, e
	}
	if _, e = w.Exec(decisionSchema + analyticsSchema + ledgerSchema + alertSchema + securitySchema + evaluationSchema + protectionSchema); e != nil {
		return nil, e
	}
	if e = initReports(db); e != nil {
		return nil, e
	}
	// v1.0 wrote every metric inline. Mark those rows as already counted.
	if _, e = w.Exec("INSERT OR IGNORE INTO meta(name,value) SELECT 'rollup',coalesce(max(id),0) FROM events"); e != nil {
		return nil, e
	}
	db.read, e = sql.Open("sqlite", dbURL(path, true))
	if e != nil {
		return nil, e
	}
	db.read.SetMaxOpenConns(6)
	if e = db.read.Ping(); e != nil {
		return nil, e
	}
	ok = true
	return db, nil
}
func (db *database) close() error {
	var e error
	if db.read != nil {
		e = db.read.Close()
	}
	return errors.Join(e, db.write.Close())
}
func checkSchema(db *sql.DB) error {
	var ver, app int
	if err := db.QueryRow("PRAGMA user_version").Scan(&ver); err != nil {
		return err
	}
	if err := db.QueryRow("PRAGMA application_id").Scan(&app); err != nil {
		return err
	}
	if ver != schemaVersion || app != appID {
		return errors.New("incompatible database version")
	}
	for _, table := range strings.Fields("users invites sessions sites policies buckets bans flows events feedback metrics audit meta") {
		var n int
		if err := db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?", table).Scan(&n); err != nil || n != 1 {
			return fmt.Errorf("missing table %q", table)
		}
	}
	return nil
}
func checkIntegrity(db *sql.DB) error {
	if e := checkSchema(db); e != nil {
		return e
	}
	var result string
	if e := db.QueryRow("PRAGMA integrity_check").Scan(&result); e != nil || result != "ok" {
		return errors.New("integrity check failed")
	}
	rows, e := db.Query("PRAGMA foreign_key_check")
	if e != nil {
		return e
	}
	defer rows.Close()
	if rows.Next() {
		return errors.New("foreign key check failed")
	}
	return rows.Err()
}
func (db *database) meta(name string) (string, error) {
	var s string
	e := db.read.QueryRow("SELECT value FROM meta WHERE name=?", name).Scan(&s)
	return s, e
}
func (db *database) tx(ctx context.Context, fn func(*sql.Tx) error) error {
	return db.timedTx(ctx, 5*time.Second, fn)
}

// Optional phase observer for the isolated HTTP capacity harness.
type txTraceKey struct{}
type txTrace struct{ begin, commit, verify time.Duration }

func (db *database) timedTx(ctx context.Context, budget time.Duration, fn func(*sql.Tx) error) error {
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	trace, _ := ctx.Value(txTraceKey{}).(*txTrace)
	var start time.Time
	if trace != nil {
		start = time.Now()
	}
	t, e := db.write.BeginTx(ctx, nil)
	if trace != nil {
		trace.begin = time.Since(start)
	}
	if e != nil {
		return e
	}
	defer t.Rollback()
	if e = fn(t); e != nil {
		return e
	}
	if trace != nil {
		start = time.Now()
	}
	e = t.Commit()
	if trace != nil {
		trace.commit = time.Since(start)
	}
	return e
}
func (a *App) cleanup(ctx context.Context) {
	now := stamp()
	if e := a.maintainHistory(ctx, now); e != nil && ctx.Err() == nil {
		report(e)
	}
	if _, e := a.db.write.ExecContext(ctx, "DELETE FROM spent_operations WHERE (site,operation) IN (SELECT site,operation FROM spent_operations WHERE expires<? LIMIT 2000)", now); e != nil {
		report(e)
	}
	// Bound work per tick. Long-term reports use aggregates, not raw events.
	for table, cutoff := range map[string]string{
		"ceremonies": "expires", "trusted_devices": "expires", "login_log": "at+7776000", "approvals": "expires+7776000",
		"incidents": "nullif(closed,0)+7776000", "sessions": "expires", "invites": "expires", "buckets": "expires", "bans": "until_at",
		"decisions": "at+2592000", "feedback": "at+2592000", "flows": "created+2592000", "metrics": "hour+31536000",
	} {
		filter, offset, _ := strings.Cut(cutoff, "+")
		if offset != "" {
			filter += " < ? - " + offset
		} else {
			filter += " < ?"
		}
		_, e := a.db.write.ExecContext(ctx, "DELETE FROM "+table+" WHERE rowid IN (SELECT rowid FROM "+table+" WHERE "+filter+" LIMIT 2000)", now)
		if e != nil {
			return
		}
	}
}
func rowJSON(rows *sql.Rows) ([]object, error) {
	defer rows.Close()
	cols, e := rows.Columns()
	if e != nil {
		return nil, e
	}
	out := []object{}
	for rows.Next() {
		vals := make([]any, len(cols))
		ptr := make([]any, len(cols))
		for i := range vals {
			ptr[i] = &vals[i]
		}
		if e = rows.Scan(ptr...); e != nil {
			return nil, e
		}
		item := object{}
		for i, k := range cols {
			item[k] = vals[i]
		}
		out = append(out, item)
	}
	return out, rows.Err()
}
func jsonValue[T any](s string) (T, error) {
	var v T
	err := json.Unmarshal([]byte(s), &v)
	return v, err
}
