package platform

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Events are the durable queue. The aggregate and its cursor advance together.
// Readers include the unprocessed tail, including immediately after a restart.
func (db *database) aggregate(ctx context.Context) error {
	var pending bool
	if e := db.read.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM events WHERE id>CAST((SELECT value FROM meta WHERE name='rollup') AS INTEGER))`).Scan(&pending); e != nil || !pending {
		return e
	}
	return db.tx(ctx, func(t *sql.Tx) error {
		var cursor, end int64
		if err := t.QueryRow("SELECT value FROM meta WHERE name='rollup'").Scan(&cursor); err != nil {
			return err
		}
		if err := t.QueryRow("SELECT coalesce(max(id),?) FROM (SELECT id FROM events WHERE id>? ORDER BY id LIMIT 4096)", cursor, cursor).Scan(&end); err != nil {
			return err
		}
		if end <= cursor {
			return nil
		}
		_, e := t.Exec(`INSERT INTO metrics(hour,site,action,version,stage,reason,total)
  SELECT at/3600*3600 AS h,site,action,version,stage,reason,count(*) FROM events
  WHERE id>? AND id<=? GROUP BY h,site,action,version,stage,reason
  ON CONFLICT(hour,site,action,version,stage,reason) DO UPDATE SET total=metrics.total+excluded.total`, cursor, end)
		if e != nil {
			return e
		}
		_, e = t.Exec("UPDATE meta SET value=? WHERE name='rollup'", end)
		return e
	})
}

type maintenanceStatus struct {
	mu          sync.Mutex
	lastArchive int64
	failed      bool
}

func (a *App) capacity(size int64, free uint64) object {
	m := &a.maintenanceInfo
	m.mu.Lock()
	defer m.mu.Unlock()
	required := size*3 + (32 << 20)
	walSize := int64(0)
	if stat, err := os.Stat(a.db.file + "-wal"); err == nil {
		walSize = stat.Size()
	}
	return object{"limit": maxPlain, "reserve": required, "wal": walSize, "lowSpace": free < uint64(required), "nearLimit": size >= maxPlain*8/10, "archiveError": m.failed, "archivedAt": m.lastArchive}
}

// Hot verification records and quotas remain in one atomic database.
// Optional cold events are copied into monthly SQLite files first. A crash
// between the two commits can only repeat a content-keyed insert.
func (a *App) maintainHistory(ctx context.Context, now int64) (err error) {
	m := &a.maintenanceInfo
	archived := false
	defer func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.failed = err != nil
		if archived {
			m.lastArchive = now
		}
	}()
	cfg, err := a.plan()
	if err != nil {
		return err
	}
	if cfg.EventDays < 7 || cfg.EventDays > 30 {
		return errors.New("invalid retention period")
	}
	if err = a.db.aggregate(ctx); err != nil {
		return err
	}
	cutoff := now - int64(cfg.EventDays)*86400
	for round := 0; round < 12; round++ {
		rows, e := a.db.read.QueryContext(ctx, `SELECT id,at,site,action,version,flow,stage,reason,risk,ms,device FROM events
    WHERE at<? AND id<=CAST((SELECT value FROM meta WHERE name='rollup') AS INTEGER)
    ORDER BY at,id LIMIT 1000`, cutoff)
		if e != nil {
			return e
		}
		records, e := rowJSON(rows)
		if e != nil {
			return e
		}
		if len(records) == 0 {
			return nil
		}
		if cfg.ArchiveLogs {
			months := make(map[string][]object)
			for _, row := range records {
				month := time.Unix(row["at"].(int64), 0).UTC().Format("2006-01")
				months[month] = append(months[month], row)
			}
			for month, batch := range months {
				if e = a.archiveEvents(ctx, month, batch); e != nil {
					return e
				}
			}
			archived = true
		}
		ids := make([]int64, 0, len(records))
		for _, row := range records {
			ids = append(ids, row["id"].(int64))
		}
		if err = a.db.tx(ctx, func(t *sql.Tx) error {
			var latest string
			if e := t.QueryRow("SELECT value FROM meta WHERE name='schedule'").Scan(&latest); e != nil {
				return e
			}
			live, e := jsonValue[plan](latest)
			if e != nil {
				return e
			}
			if live.EventDays == 0 {
				live.EventDays = 30
			}
			if live != cfg {
				return errors.New("retention plan changed during cleanup")
			}
			_, e = t.Exec("DELETE FROM events WHERE id IN (SELECT value FROM json_each(?)) AND at<?", asJSON(ids), cutoff)
			return e
		}); err != nil {
			return err
		}
		if len(records) < 1000 {
			return nil
		}
	}
	return nil
}

func (a *App) archiveEvents(ctx context.Context, month string, rows []object) error {
	dir := a.path("logs")
	if e := os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	db, e := sql.Open("sqlite", dbURL(filepath.Join(dir, month+".sqlite"), false))
	if e != nil {
		return e
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	_, e = tx.Exec(`CREATE TABLE IF NOT EXISTS events (
 hash TEXT PRIMARY KEY,id INTEGER,at INTEGER,site TEXT,action TEXT,version INTEGER,flow TEXT,stage TEXT,reason TEXT,risk TEXT,ms INTEGER,device TEXT
 );CREATE INDEX IF NOT EXISTS site_events ON events(site,at)`)
	if e != nil {
		return e
	}
	stmt, e := tx.Prepare("INSERT INTO events VALUES(?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(hash) DO NOTHING")
	if e != nil {
		return e
	}
	defer stmt.Close()
	for _, v := range rows {
		if _, e = stmt.Exec(digest(asJSON(v)), v["id"], v["at"], v["site"], v["action"], v["version"], v["flow"], v["stage"], v["reason"], v["risk"], v["ms"], v["device"]); e != nil {
			return e
		}
	}
	return tx.Commit()
}
