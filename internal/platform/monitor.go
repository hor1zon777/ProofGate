package platform

import (
	"context"
	"net/http"
	"runtime"
	"sync"
	"time"
)

type requestSecond struct {
	at                                  int64
	hits, success, errors, denied, busy int
}
type requestTotals struct {
	Hits     int `json:"hits"`
	Success  int `json:"success"`
	Denied   int `json:"denied"`
	Failures int `json:"failures"`
	Busy     int `json:"busy"`
	Peak     int `json:"peak"`
}

func (h *healthWindow) minute(now int64) requestTotals {
	h.mu.Lock()
	defer h.mu.Unlock()
	v := requestTotals{}
	for _, s := range h.seconds {
		if s.at <= now-60 || s.at > now {
			continue
		}
		v.Hits += s.hits
		v.Success += s.success
		v.Denied += s.denied
		v.Failures += s.errors
		v.Busy += s.busy
		v.Peak = max(v.Peak, s.hits)
	}
	return v
}

type sample struct {
	At       int64          `json:"at"`
	CPU      *float64       `json:"cpu"`
	Heap     uint64         `json:"heap"`
	Routines int            `json:"routines"`
	Free     uint64         `json:"free"`
	DB       int64          `json:"db"`
	WAL      int64          `json:"wal"`
	Requests requestTotals  `json:"requests"`
	P95      map[string]any `json:"p95"`
	Waits    int64          `json:"waits"`
}
type monitorState struct {
	mu        sync.Mutex
	lastWall  time.Time
	lastCPU   time.Duration
	samples   []sample
	lastError string
}

func (a *App) takeSample(ctx context.Context) (sample, error) {
	m := &a.healthState
	now := time.Now()
	usage, e := processCPU()
	var cpu *float64
	if e == nil {
		if !m.lastWall.IsZero() && now.After(m.lastWall) {
			val := 100 * float64(usage-m.lastCPU) / float64(now.Sub(m.lastWall)) / float64(runtime.NumCPU())
			val = min(100, max(0, val))
			cpu = &val
		}
		m.lastWall = now
		m.lastCPU = usage
	}
	health := a.serviceHealth()
	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)
	s := sample{At: now.Unix(), CPU: cpu, Heap: stats.HeapAlloc, Routines: runtime.NumGoroutine(), WAL: health["wal"].(int64), P95: health["p95"].(object), Requests: a.health.minute(now.Unix()), Waits: a.db.write.Stats().WaitCount}
	if s.Free, e = diskFree(a.Data); e != nil {
		return s, e
	}
	e = a.db.read.QueryRowContext(ctx, "SELECT page_count*page_size FROM pragma_page_count(),pragma_page_size()").Scan(&s.DB)
	return s, e
}

func (a *App) monitor(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
	id := r.URL.Query().Get("site")
	if !p.owner() {
		if p.Site == "" || id != "" && !p.can(id) {
			return nil, denied
		}
		id = p.Site
	}
	now := stamp()
	series := make([]bucketPoint, 60)
	for i := range series {
		series[i].At = now - 59 + int64(i)
	}
	where := "at>? AND at<=?"
	args := []any{now - 60, now}
	if id != "" {
		where += " AND site=?"
		args = append(args, id)
	}
	rows, e := a.db.read.QueryContext(r.Context(), "SELECT at,stage,count(*) FROM events WHERE "+where+" AND stage IN ('issued','solved','verified','denied') GROUP BY at,stage", args...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	for rows.Next() {
		var at int64
		var stage string
		var count int
		if e = rows.Scan(&at, &stage, &count); e != nil {
			return nil, e
		}
		point := &series[at-now+59]
		switch stage {
		case "issued":
			point.Issued = count
		case "solved":
			point.Solved = count
		case "verified":
			point.Verified = count
		case "denied":
			point.Denied = count
		}
	}
	if e = rows.Err(); e != nil {
		return nil, e
	}
	out := object{"at": now, "points": series}
	if p.owner() {
		m := &a.healthState
		m.mu.Lock()
		out["samples"] = append([]sample{}, m.samples...)
		out["monitorError"] = m.lastError
		m.mu.Unlock()
		out["requests"] = a.health.minute(now)
		out["latency"] = a.serviceHealth()["p95"]
	}
	return out, nil
}
