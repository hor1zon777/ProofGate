package platform

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"time"
)

const alertSchema = `CREATE TABLE IF NOT EXISTS incidents(
 id TEXT PRIMARY KEY,kind TEXT NOT NULL,level TEXT NOT NULL,summary TEXT NOT NULL,
 opened INTEGER NOT NULL,ack INTEGER NOT NULL DEFAULT 0,actor TEXT NOT NULL DEFAULT '',closed INTEGER NOT NULL DEFAULT 0);
 CREATE UNIQUE INDEX IF NOT EXISTS active_kind ON incidents(kind) WHERE closed=0;
 CREATE INDEX IF NOT EXISTS incidents_age ON incidents(closed,opened);`

type alertPolicy struct {
	Peak        int `json:"peak"`
	DenyPercent int `json:"denyPercent"`
	MinSamples  int `json:"minSamples"`
	Failures    int `json:"failures"`
	Latency     int `json:"latency"`
	CPU         int `json:"cpu"`
	Heap        int `json:"heap"`
	Free        int `json:"free"`
	WAL         int `json:"wal"`
}

func defaultAlerts() alertPolicy {
	return alertPolicy{Peak: 200, DenyPercent: 50, MinSamples: 50, Failures: 3, Latency: 500, CPU: 85, Heap: 1024, Free: 1024, WAL: 256}
}
func (v alertPolicy) valid() bool {
	for _, n := range []int{v.Peak, v.DenyPercent, v.MinSamples, v.Failures, v.Latency, v.CPU, v.Heap, v.Free, v.WAL} {
		if n < 1 || n > 10000000 {
			return false
		}
	}
	return v.DenyPercent <= 100 && v.CPU <= 100
}
func (a *App) alertConfig() (alertPolicy, error) {
	v, e := a.db.meta("alert-policy")
	if errors.Is(e, sql.ErrNoRows) {
		return defaultAlerts(), nil
	}
	if e != nil {
		return alertPolicy{}, e
	}
	return jsonValue[alertPolicy](v)
}

type alarm struct{ level, summary string }

func conditions(p alertPolicy, s sample) map[string]alarm {
	active := map[string]alarm{}
	r := s.Requests
	if r.Peak >= p.Peak {
		active["traffic"] = alarm{"warn", fmt.Sprintf("近一分钟峰值 %d 次/秒，阈值 %d 次/秒", r.Peak, p.Peak)}
	}
	if r.Hits >= p.MinSamples && 100*r.Denied >= p.DenyPercent*r.Hits {
		active["denied"] = alarm{"warn", fmt.Sprintf("近一分钟有 %d / %d 次验证接口请求返回 4xx", r.Denied, r.Hits)}
	}
	if r.Failures >= p.Failures {
		active["errors"] = alarm{"critical", fmt.Sprintf("近一分钟有 %d 次验证接口服务错误", r.Failures)}
	}
	if r.Busy > 0 {
		active["busy"] = alarm{"critical", fmt.Sprintf("近一分钟遇到 %d 次数据库忙错误", r.Busy)}
	}
	var slowest float64
	for _, v := range s.P95 {
		ms, _ := v.(float64)
		slowest = max(slowest, ms)
	}
	if slowest >= float64(p.Latency) {
		active["latency"] = alarm{"warn", fmt.Sprintf("验证接口最高 P95 为 %.1f 毫秒，阈值 %d 毫秒", slowest, p.Latency)}
	}
	if s.CPU != nil && *s.CPU >= float64(p.CPU) {
		active["cpu"] = alarm{"warn", fmt.Sprintf("服务进程占用主机 CPU %.1f%%", *s.CPU)}
	}
	if s.Heap >= uint64(p.Heap)<<20 {
		active["heap"] = alarm{"warn", fmt.Sprintf("Go 堆内存为 %d MiB", s.Heap>>20)}
	}
	if s.WAL >= int64(p.WAL)<<20 {
		active["wal"] = alarm{"warn", fmt.Sprintf("WAL 已达 %d MiB", s.WAL>>20)}
	}
	if s.Free <= uint64(p.Free)<<20 || s.Free < uint64(3*s.DB+32<<20) {
		active["disk"] = alarm{"critical", fmt.Sprintf("磁盘余量 %d MiB，请检查备份所需空间", s.Free>>20)}
	}
	if s.DB >= maxPlain*8/10 {
		active["capacity"] = alarm{"critical", "主库已达到备份上限的 80%，请尽快规划归档或迁移"}
	}
	return active
}

func (a *App) backupConditions(active map[string]alarm) error {
	cfg, e := a.plan()
	if e != nil {
		return e
	}
	last, _, e := cfg.window(time.Now())
	if e != nil {
		return e
	}
	if cfg.Enabled && last > cfg.Since && last > a.lastAuto() && stamp() > last+600 {
		active["overdue"] = alarm{"critical", "计划时间已过 10 分钟，仍无新的自动备份"}
	}
	a.maintenanceInfo.mu.Lock()
	failed := a.maintenanceInfo.failed
	a.maintenanceInfo.mu.Unlock()
	if failed {
		active["cleanup"] = alarm{"warn", "日志归档或清理失败，未归档的事件已保留"}
	}
	// A successful unrelated task (e.g. pinning a copy) does not clear a failed backup.
	jobs := a.recentJobs()
	for _, j := range jobs {
		if j.Action == "auto" || j.Action == "manual" || j.Action == "restore" || j.Action == "check" || j.Action == "preview" {
			if j.Status == "failed" {
				active["backup"] = alarm{"critical", "备份、校验或恢复未完成，请检查任务记录"}
			}
			break
		}
	}
	if a.Replica != "" {
		items, e := a.entries()
		if e != nil {
			return e
		}
		if len(items) > 0 && items[0].Replica == "failed" {
			active["replica"] = alarm{"critical", "最近的异机副本复制失败"}
		}
	}
	return nil
}

// Only state transitions are written. Acknowledging an incident never resolves it.
func (a *App) reconcile(ctx context.Context, active map[string]alarm, now int64) error {
	rows, e := a.db.read.QueryContext(ctx, "SELECT kind,id FROM incidents WHERE closed=0")
	if e != nil {
		return e
	}
	opened := map[string]string{}
	for rows.Next() {
		var kind, id string
		if e = rows.Scan(&kind, &id); e != nil {
			rows.Close()
			return e
		}
		opened[kind] = id
	}
	rows.Close()
	if e = rows.Err(); e != nil {
		return e
	}
	for name := range active {
		if _, ok := opened[name]; ok {
			delete(active, name)
			delete(opened, name)
		}
	}
	if len(active) == 0 && len(opened) == 0 {
		return nil
	}
	return a.db.tx(ctx, func(t *sql.Tx) error {
		for _, id := range opened {
			if _, err := t.Exec("UPDATE incidents SET closed=? WHERE id=? AND closed=0", now, id); err != nil {
				return err
			}
		}
		for k, alarm := range active {
			if _, err := t.Exec("INSERT INTO incidents(id,kind,level,summary,opened) VALUES(?,?,?,?,?)", random(16), k, alarm.level, alarm.summary, now); err != nil {
				return err
			}
		}
		return nil
	})
}
func (a *App) evaluate(ctx context.Context) (err error) {
	m := &a.healthState
	m.mu.Lock()
	defer m.mu.Unlock()
	defer func() {
		m.lastError = ""
		if err != nil {
			m.lastError = "最近一次监控采样失败，请检查服务日志"
		}
	}()
	s, e := a.takeSample(ctx)
	if e != nil {
		return e
	}
	m.samples = append(m.samples, s)
	if len(m.samples) > 60 {
		m.samples = m.samples[1:]
	}
	cfg, e := a.alertConfig()
	if e != nil {
		return e
	}
	active := conditions(cfg, s)
	if e = a.keyConditions(active); e != nil {
		return e
	}
	a.protectionConditions(active)
	if e = a.backupConditions(active); e != nil {
		return e
	}
	return a.reconcile(ctx, active, s.At)
}
func (a *App) alerts(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
	if !p.owner() {
		return nil, denied
	}
	var n int
	if e := a.db.read.QueryRow("SELECT count(*) FROM incidents WHERE ack=0 AND closed=0").Scan(&n); e != nil {
		return nil, e
	}
	if r.URL.Query().Get("count") == "1" {
		return object{"count": n}, nil
	}
	cfg, e := a.alertConfig()
	if e != nil {
		return nil, e
	}
	rows, e := a.db.read.QueryContext(r.Context(), `SELECT id,kind,level,summary,opened,ack,actor,closed FROM incidents
 ORDER BY (closed=0) DESC,(closed=0 AND ack=0) DESC,max(opened,closed) DESC LIMIT 200`)
	if e != nil {
		return nil, e
	}
	list, e := rowJSON(rows)
	return object{"items": list, "count": n, "config": cfg, "defaults": defaultAlerts()}, e
}
func (a *App) configureAlerts(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
	if !p.owner() {
		return nil, denied
	}
	var cfg alertPolicy
	if e := decode(r, &cfg); e != nil {
		return nil, e
	}
	if !cfg.valid() {
		return nil, invalid("请填写有效阈值，百分比范围 1 至 100")
	}
	e := a.db.tx(r.Context(), func(t *sql.Tx) error {
		if _, e := t.Exec("INSERT INTO meta VALUES('alert-policy',?) ON CONFLICT(name) DO UPDATE SET value=excluded.value", asJSON(cfg)); e != nil {
			return e
		}
		return a.audit(t, p.Name, "", "alert.policy", cfg)
	})
	if e != nil {
		return nil, e
	}
	if e = a.evaluate(r.Context()); e != nil {
		return nil, e
	}
	return object{"success": true}, nil
}
func (a *App) acknowledge(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
	if !p.owner() {
		return nil, denied
	}
	id := r.PathValue("id")
	e := a.db.tx(r.Context(), func(t *sql.Tx) error {
		res, e := t.Exec("UPDATE incidents SET ack=?,actor=? WHERE id=? AND ack=0 AND closed=0", stamp(), p.Name, id)
		if e != nil {
			return e
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return problem(409, "state_changed", "告警已确认或恢复，请刷新")
		}
		return a.audit(t, p.Name, "", "alert.ack", id)
	})
	return object{"success": true}, e
}
