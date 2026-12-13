package platform

import (
	"errors"
	"os"
	"sort"
	"sync"
	"time"

	"modernc.org/sqlite"
)

// A small bounded health window independent of SQLite. Database failures
// must remain observable even when writing a verification event failed.
type apiSample struct {
	at     int64
	micros int64
	code   int
	dbBusy bool
}
type healthWindow struct {
	mu      sync.Mutex
	series  map[string]*latencySeries
	seconds [60]requestSecond
}
type latencySeries struct {
	next   int
	values [1024]apiSample
}

func (h *healthWindow) track(path string, start time.Time, e error) {
	var group string
	switch path {
	case "/v1/challenges", "/demo/challenge":
		group = "issue"
	case "/v1/solutions":
		group = "solve"
	case "/v1/siteverify", "/demo/submit":
		group = "verify"
	default:
		return
	}
	point := apiSample{at: stamp(), micros: time.Since(start).Microseconds(), code: 200}
	if e != nil {
		var problem *apiError
		var driver *sqlite.Error
		if errors.As(e, &problem) {
			point.code = problem.status
		} else {
			point.code = 503
		}
		point.dbBusy = errors.As(e, &driver) && driver.Code()&255 == 5
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	second := &h.seconds[point.at%60]
	if second.at != point.at {
		*second = requestSecond{at: point.at}
	}
	second.hits++
	if point.code >= 500 {
		second.errors++
	} else if point.code >= 400 {
		second.denied++
	} else {
		second.success++
	}
	if point.dbBusy {
		second.busy++
	}
	if h.series == nil {
		h.series = map[string]*latencySeries{}
	}
	if h.series[group] == nil {
		h.series[group] = new(latencySeries)
	}
	row := h.series[group]
	row.values[row.next] = point
	row.next = (row.next + 1) % len(row.values)
}
func (a *App) serviceHealth() object {
	svc := object{}
	var failures, contended, requests int
	now := stamp()
	a.health.mu.Lock()
	for name, row := range a.health.series {
		samples := make([]int64, 0, len(row.values))
		for _, s := range row.values {
			if s.at < now-600 {
				continue
			}
			requests++
			if s.code >= 500 {
				failures++
			}
			if s.dbBusy {
				contended++
			}
			samples = append(samples, s.micros)
		}
		if n := len(samples); n > 0 {
			sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
			svc[name] = float64(samples[(n*95-1)/100]) / 1000
		}
	}
	a.health.mu.Unlock()
	var wal int64
	if st, e := os.Stat(a.db.file + "-wal"); e == nil {
		wal = st.Size()
	}
	return object{"p95": svc, "failures": failures, "busy": contended, "requests": requests, "wal": wal, "writeWaits": a.db.write.Stats().WaitCount}
}
