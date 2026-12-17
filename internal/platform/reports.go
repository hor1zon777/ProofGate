package platform

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

type filter struct {
	where      string
	args       []any
	since, now int64
	hours      int
}

func makeFilter(r *http.Request, p principal, timeColumn string) (filter, error) {
	q := r.URL.Query()
	hours, _ := strconv.Atoi(q.Get("hours"))
	if hours == 0 {
		hours = 24
	}
	if hours != 24 && hours != 168 && hours != 720 {
		return filter{}, invalid("时间范围无效")
	}
	now := stamp()
	since := now/3600*3600 + 3600 - int64(hours)*3600
	f := filter{timeColumn + ">=?", []any{since}, since, now, hours}
	siteID := q.Get("site")
	if !p.owner() {
		if p.Site == "" || siteID != "" && !p.can(siteID) {
			return f, denied
		}
		siteID = p.Site
	}
	if siteID != "" {
		f.add("site=?", siteID)
	}
	if v := q.Get("action"); v != "" {
		f.add("action=?", v)
	}
	if v := q.Get("version"); v != "" {
		n, e := strconv.Atoi(v)
		if e != nil || n < 1 {
			return f, invalid("策略版本无效")
		}
		f.add("version=?", n)
	}
	return f, nil
}
func (f *filter) add(clause string, v any) { f.where += " AND " + clause; f.args = append(f.args, v) }

type bucketPoint struct {
	At       int64 `json:"at"`
	Issued   int   `json:"issued"`
	Solved   int   `json:"solved"`
	Verified int   `json:"verified"`
	Denied   int   `json:"denied"`
}

func percentile(vals []int) any {
	if len(vals) == 0 {
		return nil
	}
	sort.Ints(vals)
	return object{"n": len(vals), "p50": vals[(len(vals)-1)/2], "p95": vals[(len(vals)*95-1)/100]}
}
func (a *App) dashboard(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
	f, e := makeFilter(r, p, "hour")
	if e != nil {
		return nil, e
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	span := int64(3600)
	if f.hours == 168 {
		span *= 6
	} else if f.hours == 720 {
		span *= 24
	}
	points := make([]bucketPoint, int64(f.hours)*3600/span)
	for i := range points {
		points[i].At = f.since + int64(i)*span
	}
	rules := map[string]int{}
	denials := map[string]int{}
	rows, e := a.db.read.QueryContext(ctx, `SELECT hour,stage,reason,sum(total) FROM (
 SELECT hour,stage,reason,total FROM metrics WHERE `+f.where+`
 UNION ALL SELECT at/3600*3600,stage,reason,1 FROM events
 WHERE id>CAST((SELECT value FROM meta WHERE name='rollup') AS INTEGER) AND `+strings.Replace(f.where, "hour", "at", 1)+`
 ) GROUP BY hour,stage,reason`, append(append([]any{}, f.args...), f.args...)...)
	if e != nil {
		return nil, e
	}
	var deniedTotal int
	for rows.Next() {
		var hour int64
		var stage, rule string
		var n int
		if e = rows.Scan(&hour, &stage, &rule, &n); e != nil {
			rows.Close()
			return nil, e
		}
		idx := (hour - f.since) / span
		if idx < 0 || idx >= int64(len(points)) {
			continue
		}
		point := &points[idx]
		switch stage {
		case "issued":
			point.Issued += n
			rules[rule] += n
		case "solved":
			point.Solved += n
		case "verified":
			point.Verified += n
		case "denied":
			point.Denied += n
			deniedTotal += n
			denials[rule] += n
		}
	}
	rows.Close()
	if e = rows.Err(); e != nil {
		return nil, e
	}

	// Conversion is a cohort of challenges issued within this window, even
	// when solution and verification occur on opposite sides of an hour.
	f.where = strings.Replace(f.where, "hour", "created", 1)
	var issued, solved, verified, completed, alternative, abandoned, reviewed, abuse, elevated int
	e = a.db.read.QueryRowContext(ctx, `SELECT count(*),count(solved),count(verified),count(coalesce(f.completed,case when b.result='completed' then b.at end)),count(*) FILTER(WHERE b.result='completed'),
 count(CASE WHEN expires<=? AND solved IS NULL THEN 1 END),count(CASE WHEN verified IS NOT NULL THEN coalesce(nullif(d.review,''),nullif(f.verdict,'')) END),
 count(CASE WHEN verified IS NOT NULL AND coalesce(nullif(d.review,''),f.verdict)='abuse' THEN 1 END),count(CASE WHEN risk='elevated' THEN 1 END)
 FROM (SELECT * FROM flows WHERE `+f.where+`) f LEFT JOIN decisions d ON d.id=f.id LEFT JOIN business_results b ON b.flow=f.id`, append([]any{stamp()}, f.args...)...).Scan(&issued, &solved, &verified, &completed, &alternative, &abandoned, &reviewed, &abuse, &elevated)
	if e != nil {
		return nil, e
	}
	counts := object{"issued": issued, "solved": solved, "verified": verified, "completed": completed, "alternative": alternative, "abandoned": abandoned, "reviewed": reviewed, "abuse": abuse, "elevated": elevated, "denied": deniedTotal}
	rows, e = a.db.read.QueryContext(ctx, "SELECT device,solve_ms,coalesce(verify_ms,-1) FROM flows WHERE "+f.where+" AND solved IS NOT NULL ORDER BY created DESC LIMIT 5000", f.args...)
	if e != nil {
		return nil, e
	}
	times := map[string][]int{"all": {}, "desktop": {}, "mobile": {}, "server": {}}
	for rows.Next() {
		var device string
		var solve, verify int
		if e = rows.Scan(&device, &solve, &verify); e != nil {
			rows.Close()
			return nil, e
		}
		times["all"] = append(times["all"], solve)
		times[device] = append(times[device], solve)
		if verify >= 0 {
			times["server"] = append(times["server"], verify)
		}
	}
	rows.Close()
	if e = rows.Err(); e != nil {
		return nil, e
	}
	perf := object{}
	for k, v := range times {
		perf[k] = percentile(v)
	}
	out := object{"counts": counts, "points": points, "rules": rules, "denials": denials, "timings": perf, "from": f.since, "to": f.now}
	if p.owner() {
		out["health"] = a.serviceHealth()
	}
	return out, nil
}
func (a *App) events(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
	f, e := makeFilter(r, p, "at")
	if e != nil {
		return nil, e
	}
	q := r.URL.Query()
	if v := q.Get("stage"); v != "" {
		f.add("stage=?", v)
	}
	if v := q.Get("before"); v != "" {
		id, e := strconv.ParseInt(v, 10, 64)
		if e != nil {
			return nil, invalid("分页参数无效")
		}
		f.add("id<?", id)
	}
	limit := 50
	if q.Get("recent") == "1" {
		limit = 6
	}
	rows, e := a.db.read.QueryContext(r.Context(), fmt.Sprintf("SELECT id,at,site,action,version,flow,stage,reason,risk,ms,device FROM events WHERE %s ORDER BY id DESC LIMIT %d", f.where, limit), f.args...)
	if e != nil {
		return nil, e
	}
	return rowJSON(rows)
}
func (a *App) audits(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
	if !p.owner() {
		return nil, denied
	}
	query := "SELECT id,at,actor,site,action,detail FROM audit WHERE 1=1"
	var args []any
	if id := r.URL.Query().Get("before"); id != "" {
		query += " AND id<?"
		args = append(args, id)
	}
	if name := r.URL.Query().Get("site"); name != "" {
		query += " AND site=?"
		args = append(args, name)
	}
	rows, e := a.db.read.QueryContext(r.Context(), query+" ORDER BY id DESC LIMIT 50", args...)
	if e != nil {
		return nil, e
	}
	return rowJSON(rows)
}
