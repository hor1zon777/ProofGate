package platform

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// One final outcome per challenge. Device fields are coarse observations only.
// Never include them in a trust decision or store the raw User-Agent string.
type stageTimings struct {
	IssueMs  int   `json:"issueMs"`
	WasmMs   int   `json:"wasmMs"`
	PausedMs int   `json:"pausedMs"`
	VerifyMs int   `json:"verifyMs"`
	Cached   *bool `json:"cached,omitempty"`
}

const analyticsSchema = `CREATE TABLE IF NOT EXISTS client_timings(
 flow TEXT PRIMARY KEY REFERENCES flows(id) ON DELETE CASCADE,
 issue_ms INTEGER,wasm_ms INTEGER,paused_ms INTEGER,verify_ms INTEGER,cached INTEGER
);
CREATE TABLE IF NOT EXISTS compute_samples(
 flow TEXT PRIMARY KEY REFERENCES flows(id) ON DELETE CASCADE,
 algorithm TEXT NOT NULL, profile INTEGER NOT NULL, steps INTEGER NOT NULL, low_power INTEGER NOT NULL,
 tier TEXT, wait_ms INTEGER
);
CREATE TABLE IF NOT EXISTS business_costs(
 flow TEXT PRIMARY KEY REFERENCES flows(id) ON DELETE CASCADE,
 compute INTEGER NOT NULL,sms INTEGER NOT NULL,other INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS spent_operations(site TEXT NOT NULL, operation TEXT NOT NULL,expires INTEGER NOT NULL,PRIMARY KEY(site,operation)) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS spent_expiry ON spent_operations(expires);
CREATE TABLE IF NOT EXISTS outcomes(
 flow TEXT PRIMARY KEY REFERENCES flows(id) ON DELETE CASCADE,
 algorithm TEXT NOT NULL, device TEXT NOT NULL, browser TEXT NOT NULL, platform TEXT NOT NULL, outcome TEXT NOT NULL
);`

type agentInfo struct{ browser, os string }

func describeAgent(s string) agentInfo {
	h := strings.ToLower(s)
	has := func(v string) bool { return strings.Contains(h, v) }
	a := agentInfo{"Other", "Other"}
	switch {
	case has("edg/") || has("edga/") || has("edgios/"):
		a.browser = "Edge"
	case has("micromessenger/"):
		a.browser = "WeChat"
	case has("firefox/") || has("fxios/"):
		a.browser = "Firefox"
	case has("opr/"):
		a.browser = "Opera"
	case has("chrome/") || has("crios/"):
		a.browser = "Chrome"
	case has("safari/"):
		a.browser = "Safari"
	}
	switch {
	case has("android"):
		a.os = "Android"
	case has("iphone") || has("ipad") || has("ipod"):
		a.os = "iOS"
	case has("windows"):
		a.os = "Windows"
	case has("cros"):
		a.os = "ChromeOS"
	case has("mac os"):
		a.os = "macOS"
	case has("linux"):
		a.os = "Linux"
	}
	return a
}
func (a *App) measurement(id, method string) string {
	return encode(keyed(a.key("measurement/"+a.epoch), id+"."+method))
}
func (a *App) observeClient(w http.ResponseWriter, r *http.Request) (any, error) {
	if !a.limiter.allow("measurement:"+clientIP(r), 120, time.Minute) {
		return nil, limited
	}
	var b struct {
		ID, Method, Proof, Device, Outcome, Tier string
		WaitMs                                   *int
		Timings                                  *stageTimings
	}
	if e := decode(r, &b); e != nil {
		return nil, e
	}
	if !opRE.MatchString(b.ID) || !slices.Contains([]string{"solved", "resource_error", "resource_timeout", "network_timeout", "unsupported", "timeout", "cancelled", "failed"}, b.Outcome) || !slices.Contains([]string{"desktop", "mobile"}, b.Device) || !hmac.Equal([]byte(a.measurement(b.ID, b.Method)), []byte(b.Proof)) {
		return nil, denied
	}
	if b.Tier == "" {
		b.Tier = b.Device
	}
	if b.Tier != b.Device && !(b.Tier == "limited" && b.Device == "mobile") || b.WaitMs != nil && (*b.WaitMs < 0 || *b.WaitMs > 3600000) {
		return nil, invalid("设备分组或等待时间无效")
	}
	if m := b.Timings; m != nil {
		for _, ms := range []int{m.IssueMs, m.WasmMs, m.PausedMs, m.VerifyMs} {
			if ms < 0 || ms > 3600000 {
				return nil, invalid("阶段耗时无效")
			}
		}
	}
	info := describeAgent(r.UserAgent())
	e := a.db.tx(r.Context(), func(t *sql.Tx) error {
		// Client telemetry can only enrich a server-confirmed success.
		if b.Outcome != "solved" {
			res, err := t.Exec(`INSERT INTO outcomes(flow,algorithm,device,browser,platform,outcome)
 SELECT id,?,?,?,?,? FROM flows WHERE id=? AND solved IS NULL AND expires>? ON CONFLICT(flow) DO NOTHING`,
				b.Method, b.Device, info.browser, info.os, b.Outcome, b.ID, stamp())
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return nil
			}
		}
		res, err := t.Exec(`UPDATE compute_samples SET tier=?,wait_ms=? WHERE flow=? AND algorithm=? AND tier IS NULL
    AND EXISTS(SELECT 1 FROM outcomes WHERE flow=? AND device=? AND outcome=?)`, b.Tier, b.WaitMs, b.ID, b.Method, b.ID, b.Device, b.Outcome)
		if err != nil || b.Timings == nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil
		}
		m := b.Timings
		_, err = t.Exec("INSERT INTO client_timings VALUES(?,?,?,?,?,?)", b.ID, m.IssueMs, m.WasmMs, m.PausedMs, m.VerifyMs, m.Cached)
		return err
	})
	return object{"ok": true}, e
}
func saveSuccess(tx *sql.Tx, id, method, device string, info agentInfo) error {
	if info.browser == "" {
		info = describeAgent("")
	}
	if _, err := tx.Exec("DELETE FROM client_timings WHERE flow=?", id); err != nil {
		return err
	}
	if _, err := tx.Exec("UPDATE compute_samples SET wait_ms=NULL,tier=NULL WHERE flow=?", id); err != nil {
		return err
	}
	_, err := tx.Exec(`INSERT INTO outcomes VALUES(?,?,?,?,?,'solved') ON CONFLICT(flow) DO UPDATE SET
 algorithm=excluded.algorithm,device=excluded.device,browser=excluded.browser,platform=excluded.platform,outcome='solved'`, id, method, device, info.browser, info.os)
	return err
}

type histogram map[int]int

func (h histogram) stats() object {
	n := 0
	values := make([]int, 0, len(h))
	for ms, count := range h {
		n += count
		values = append(values, ms)
	}
	if n == 0 {
		return object{"n": 0, "p50": nil, "p95": nil}
	}
	sort.Ints(values)
	find := func(percentage int) int {
		seen := 0
		for _, ms := range values {
			seen += h[ms]
			if seen*100 >= percentage*n {
				return ms
			}
		}
		return 0
	}
	return object{"n": n, "p50": find(50), "p95": find(95)}
}

type deviceGroup struct {
	Resource    int               `json:"resource"`
	Network     int               `json:"network"`
	Phases      map[string]object `json:"phases"`
	phases      map[string]histogram
	Name        string `json:"name"`
	Total       int    `json:"total"`
	Unreported  int    `json:"unreported"`
	Pending     int    `json:"pending"`
	Solved      int    `json:"solved"`
	Failed      int    `json:"failed"`
	Timeout     int    `json:"timeout"`
	Cancelled   int    `json:"cancelled"`
	Unsupported int    `json:"unsupported"`
	Timing      object `json:"timing"`
	Waiting     object `json:"waiting"`
	h, wait     histogram
}

func (a *App) deviceBreakdown(ctx context.Context, f filter) (any, error) {
	rows, e := a.db.read.QueryContext(ctx, `SELECT coalesce(o.device,f.device,'unknown'),coalesce(o.browser,'Unknown'),coalesce(o.platform,'Unknown'),
 coalesce(m.algorithm,o.algorithm,'Unknown'),coalesce(o.outcome,CASE WHEN f.solved IS NOT NULL THEN 'solved' WHEN f.expires<=unixepoch() THEN 'unknown' ELSE 'pending' END),coalesce(f.solve_ms,0),coalesce(m.wait_ms,-1),coalesce(m.tier,o.device,f.device,'unknown'),coalesce(m.profile,0),coalesce(m.low_power,0),coalesce(t.issue_ms,-1),coalesce(t.wasm_ms,-1),coalesce(t.paused_ms,-1),coalesce(t.verify_ms,-1),count(*)
 FROM (SELECT * FROM flows WHERE `+f.where+`) f LEFT JOIN outcomes o ON o.flow=f.id LEFT JOIN compute_samples m ON m.flow=f.id LEFT JOIN client_timings t ON t.flow=f.id
 GROUP BY 1,2,3,4,5,6,7,8,9,10,11,12,13,14`, f.args...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	sets := map[string]map[string]*deviceGroup{"device": {}, "browser": {}, "platform": {}, "algorithm": {}, "tier": {}, "profile": {}, "power": {}, "total": {}}
	for rows.Next() {
		var device, browser, os, alg, outcome string
		var tier string
		var ms, wait, version, power, n, issue, wasm, pause, check int
		if e = rows.Scan(&device, &browser, &os, &alg, &outcome, &ms, &wait, &tier, &version, &power, &issue, &wasm, &pause, &check, &n); e != nil {
			return nil, e
		}
		label, mode := "Unknown", "Unknown"
		if version > 0 {
			label = alg + " v" + strconv.Itoa(version)
			if device == "desktop" || device == "mobile" {
				mode = "regular"
				if power == 1 && device == "mobile" {
					mode = "lowPower"
				}
			}
		}
		for category, key := range map[string]string{"tier": tier, "profile": label, "power": mode, "device": device, "browser": browser, "platform": os, "algorithm": alg, "total": "all"} {
			group := sets[category][key]
			if group == nil {
				group = &deviceGroup{Name: key, h: histogram{}, wait: histogram{}, phases: map[string]histogram{}, Phases: map[string]object{}}
				sets[category][key] = group
			}
			group.Total += n
			switch outcome {
			case "solved":
				group.Solved += n
				group.h[ms] += n
				if issue >= 0 {
					for k, v := range map[string]int{"issue": issue, "wasm": wasm, "pause": pause, "verify": check} {
						if k == "wasm" && alg == algorithm {
							continue
						}
						if group.phases[k] == nil {
							group.phases[k] = histogram{}
						}
						group.phases[k][v] += n
					}
				}
				if wait >= 0 {
					group.wait[wait] += n
				}
			case "resource_timeout", "resource_error":
				group.Resource += n
			case "network_timeout":
				group.Network += n
			case "cancelled":
				group.Cancelled += n
			case "unsupported":
				group.Unsupported += n
			case "timeout":
				group.Timeout += n
			case "unknown":
				group.Unreported += n
			case "pending":
				group.Pending += n
			default:
				group.Failed += n
			}
		}
	}
	result := map[string][]*deviceGroup{}
	for category, set := range sets {
		list := []*deviceGroup{}
		for _, g := range set {
			g.Timing = g.h.stats()
			g.Waiting = g.wait.stats()
			for k, h := range g.phases {
				g.Phases[k] = h.stats()
			}
			list = append(list, g)
		}
		sort.Slice(list, func(i, j int) bool {
			if list[i].Total == list[j].Total {
				return list[i].Name < list[j].Name
			}
			return list[i].Total > list[j].Total
		})
		result[category] = list
	}
	return result, rows.Err()
}

func (a *App) analysis(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
	section := r.URL.Query().Get("section")
	f, e := makeFilter(r, p, "created")
	if e != nil {
		return nil, e
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	if section == "experiments" && r.URL.Query().Get("window") == "mature" {
		id := r.URL.Query().Get("site")
		if id == "" {
			return nil, invalid("请选择单个站点")
		}
		if !p.can(id) {
			return nil, denied
		}
		return a.matureReport(r.WithContext(ctx), id)
	}
	if section == "experiments" {
		return a.experiments(ctx, r, f)
	}
	if section == "devices" {
		return a.deviceBreakdown(ctx, f)
	}
	var stmt string
	switch section {
	case "business":
		stmt = `SELECT f.site,f.action,count(*) issued,count(solved) solved,count(verified) verified,count(coalesce(f.completed,case when b.result='completed' then b.at end)) completed,
 count(*) FILTER(WHERE b.result='completed') alternative,
 count(*) FILTER(WHERE b.result='failed' AND f.completed IS NULL) failed,
 count(*) FILTER(WHERE b.result='abandoned' AND f.completed IS NULL) explicitAbandon,
 count(*) FILTER(WHERE f.completed IS NULL AND coalesce(b.result,'unknown')='unknown') pending,
  count(CASE WHEN solved IS NULL AND expires<=unixepoch() THEN 1 END) abandoned,
  count(CASE WHEN verified IS NOT NULL AND coalesce(nullif(d.review,''),f.verdict)='legitimate' THEN 1 END) normal,
  count(CASE WHEN verified IS NOT NULL AND coalesce(nullif(d.review,''),f.verdict)='abuse' THEN 1 END) abuse,
  count(CASE WHEN outcome='timeout' THEN 1 END) timeout
  FROM (SELECT * FROM flows WHERE ` + f.where + `) f LEFT JOIN decisions d ON d.id=f.id LEFT JOIN outcomes o ON o.flow=f.id LEFT JOIN business_results b ON b.flow=f.id
  GROUP BY f.site,f.action ORDER BY issued DESC LIMIT 500`
	case "risk", "rules":
		f.where = strings.Replace(f.where, "created", "at", 1)
		key := "d.effect"
		if section == "rules" {
			key = "d.rule"
		}
		stmt = `SELECT ` + key + ` AS name,d.effect,count(*) total,count(f.verified) verified,count(coalesce(f.completed,case when b.result='completed' then b.at end)) completed,
   count(CASE WHEN coalesce(nullif(d.review,''),f.verdict)='legitimate' THEN 1 END) normal,
   count(CASE WHEN coalesce(nullif(d.review,''),f.verdict)='abuse' THEN 1 END) abuse
   FROM (SELECT * FROM decisions WHERE ` + f.where + `) d LEFT JOIN flows f ON f.id=d.id LEFT JOIN business_results b ON b.flow=d.id
   GROUP BY 1,2 ORDER BY total DESC LIMIT 500`
	default:
		return nil, invalid("分析维度无效")
	}
	rows, e := a.db.read.QueryContext(ctx, stmt, f.args...)
	if e != nil {
		return nil, e
	}
	items, e := rowJSON(rows)
	if e != nil {
		return nil, e
	}
	result := object{"items": items}
	if section == "rules" {
		rows, e = a.db.read.QueryContext(ctx, `SELECT j.value AS name,count(*) AS total FROM
   (SELECT observations FROM decisions WHERE `+f.where+` AND observations!='[]') d, json_each(d.observations) j
   GROUP BY j.value ORDER BY total DESC LIMIT 100`, f.args...)
		if e != nil {
			return nil, e
		}
		result["observed"], e = rowJSON(rows)
	}
	return result, e
}
