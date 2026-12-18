package platform

import (
	"database/sql"
	"net/http"
	"time"
)

const ledgerSchema = `
CREATE TABLE IF NOT EXISTS business_results(
 flow TEXT PRIMARY KEY REFERENCES flows(id) ON DELETE CASCADE,
 result TEXT NOT NULL, at INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS cost_revisions(
 flow TEXT REFERENCES flows(id) ON DELETE CASCADE,
 event TEXT NOT NULL, previous TEXT NOT NULL, at INTEGER NOT NULL,
 compute INTEGER NOT NULL,sms INTEGER NOT NULL,other INTEGER NOT NULL,
 PRIMARY KEY(flow,event),UNIQUE(flow,previous));
CREATE INDEX IF NOT EXISTS flow_billing ON flows(site,created,action);
`

var ledgerConflict = problem(409, "duplicate_feedback", "事件已存在、原单不存在或对账版本已更新，请核对后重试")

// Business-only confirmations never update the challenge or ticket.
func (a *App) independentResult(t *sql.Tx, b feedbackBody) error {
	var id, action, risk string
	var s site
	s.ID = b.Site
	if e := t.QueryRow("SELECT id,action,risk,version FROM flows WHERE site=? AND operation=?", b.Site, b.Operation).Scan(&id, &action, &risk, &s.Version); e != nil {
		if e == sql.ErrNoRows {
			return notFound
		}
		return e
	}
	kind := "business:" + b.Result
	res, e := t.Exec("INSERT INTO feedback VALUES(?,?,?,?,?) ON CONFLICT DO NOTHING", b.Site, b.Event, b.Operation, kind, stamp())
	if e != nil {
		return e
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var exact bool
		if e = t.QueryRow("SELECT EXISTS(SELECT 1 FROM feedback WHERE site=? AND event=? AND operation=? AND kind=?)", b.Site, b.Event, b.Operation, kind).Scan(&exact); e != nil {
			return e
		}
		if !exact {
			return ledgerConflict
		}
		return nil
	}
	// Unknown may be superseded by a terminal event, never the reverse.
	res, e = t.Exec(`INSERT INTO business_results VALUES(?,?,?) ON CONFLICT(flow) DO UPDATE SET
 result=excluded.result,at=excluded.at WHERE business_results.result='unknown'`, id, b.Result, stamp())
	if e != nil {
		return e
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if b.Result == "unknown" {
			return nil
		}
		return ledgerConflict
	}
	if b.Result == "completed" {
		// Docker snapshot rollback runs the previous image, which may only
		// recognize verified flows and the existing spent_operations table.
		_, e = t.Exec(`INSERT INTO spent_operations(site,operation,expires)
 SELECT site,operation,created+2592000 FROM flows WHERE id=?
 ON CONFLICT(site,operation) DO UPDATE SET expires=max(expires,excluded.expires)`, id)
		if e != nil {
			return e
		}
	}
	return event(t, s, action, id, "business_"+b.Result, "alternative", risk, 0, "")
}

func (a *App) settle(t *sql.Tx, b feedbackBody, credential int) error {
	var flow string
	if err := t.QueryRow("SELECT id FROM flows WHERE site=? AND operation=?", b.Site, b.Operation).Scan(&flow); err != nil {
		if err == sql.ErrNoRows {
			return notFound
		}
		return err
	}
	// Preserve the initial amount of a pre-upgrade operation before its
	// first correction. The original event is also its initial revision.
	if _, err := t.Exec(`INSERT OR IGNORE INTO cost_revisions
 SELECT c.flow,f.event,'',f.at,c.compute,c.sms,c.other FROM business_costs c JOIN feedback f ON f.site=? AND f.operation=? AND f.kind='cost'
 WHERE c.flow=?`, b.Site, b.Operation, flow); err != nil {
		return err
	}
	amounts := [3]int64{*b.ComputeMicros, *b.SMSMicros, *b.OtherMicros}
	var prev string
	var recorded [3]int64
	err := t.QueryRow("SELECT previous,compute,sms,other FROM cost_revisions WHERE flow=? AND event=?", flow, b.Event).Scan(&prev, &recorded[0], &recorded[1], &recorded[2])
	if err == nil {
		if prev == b.Previous && recorded == amounts {
			return nil
		}
		return ledgerConflict
	}
	if err != sql.ErrNoRows {
		return err
	}
	kind := "cost"
	var before [3]int64
	if b.Kind == "adjust" {
		kind = "adjust:" + b.Previous
		err = t.QueryRow(`SELECT compute,sms,other FROM cost_revisions WHERE flow=? AND event=?
    AND NOT EXISTS(SELECT 1 FROM cost_revisions WHERE flow=? AND previous=?)`, flow, b.Previous, flow, b.Previous).Scan(&before[0], &before[1], &before[2])
		if err == sql.ErrNoRows {
			return ledgerConflict
		}
		if err != nil {
			return err
		}
	}
	res, err := t.Exec("INSERT INTO feedback VALUES(?,?,?,?,?) ON CONFLICT DO NOTHING", b.Site, b.Event, b.Operation, kind, stamp())
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ledgerConflict
	}
	res, err = t.Exec("INSERT INTO cost_revisions VALUES(?,?,?,?,?,?,?) ON CONFLICT DO NOTHING", flow, b.Event, b.Previous, stamp(), amounts[0], amounts[1], amounts[2])
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ledgerConflict
	}
	if _, err = t.Exec("INSERT OR REPLACE INTO business_costs VALUES(?,?,?,?)", flow, amounts[0], amounts[1], amounts[2]); err != nil {
		return err
	}
	if b.Kind == "adjust" {
		return a.audit(t, "business", b.Site, "cost.adjust", object{"credentialVersion": credential, "flow": flow, "previousDigest": digest(b.Previous)[:16], "eventDigest": digest(b.Event)[:16], "before": before, "after": amounts})
	}
	return nil
}

// Use POST for exact lookups to keep operation IDs out of access URLs.
func (a *App) reconcileCosts(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
	var b struct {
		Site, Action, Date, Operation string
		Hours                         int
	}
	if e := decode(r, &b); e != nil {
		return nil, e
	}
	if !p.can(b.Site) || b.Site == "" && !p.owner() {
		return nil, denied
	}
	if b.Operation != "" {
		if b.Site == "" || !opRE.MatchString(b.Operation) {
			return nil, invalid("请指定站点和完整匿名操作编号")
		}
		var flow, action string
		var version int
		var created int64
		e := a.db.read.QueryRowContext(r.Context(), "SELECT id,action,version,created FROM flows WHERE site=? AND operation=?", b.Site, b.Operation).Scan(&flow, &action, &version, &created)
		if e == sql.ErrNoRows {
			return nil, notFound
		}
		if e != nil {
			return nil, e
		}
		rows, err := a.db.read.QueryContext(r.Context(), `SELECT event,previous,at,compute,sms,other FROM cost_revisions WHERE flow=?
   UNION ALL SELECT f.event,'',f.at,c.compute,c.sms,c.other FROM feedback f JOIN business_costs c ON c.flow=?
   WHERE f.site=? AND f.operation=? AND f.kind='cost' AND NOT EXISTS(SELECT 1 FROM cost_revisions WHERE flow=?)`, flow, flow, b.Site, b.Operation, flow)
		if err != nil {
			return nil, err
		}
		list, err := rowJSON(rows)
		if err != nil {
			return nil, err
		}
		// A predecessor chain gives deterministic ordering for same-second events.
		next := map[string]object{}
		for _, row := range list {
			next[row["previous"].(string)] = row
		}
		event := ""
		for i := range list {
			row, ok := next[event]
			if !ok {
				return nil, invalid("对账记录不连续")
			}
			list[i] = row
			event = row["event"].(string)
		}
		return object{"action": action, "version": version, "created": created, "history": list}, nil
	}
	if b.Hours == 0 {
		b.Hours = 720
	}
	if b.Hours != 24 && b.Hours != 168 && b.Hours != 720 {
		return nil, invalid("时间范围无效")
	}
	from := stamp()/3600*3600 + 3600 - int64(b.Hours)*3600
	to := stamp() + 1
	if b.Date != "" {
		date, e := time.Parse("2006-01-02", b.Date)
		if e != nil {
			return nil, invalid("日期无效")
		}
		from = max(from, date.Unix())
		to = min(to, date.Unix()+86400)
	}
	rows, e := a.db.read.QueryContext(r.Context(), `SELECT date(f.created,'unixepoch') day,f.site,f.action,count(*) issued,
 count(c.flow) settled,count(*)-count(c.flow) missing,sum(c.compute) compute,sum(c.sms) sms,sum(c.other) other
 FROM flows f LEFT JOIN business_costs c ON c.flow=f.id
 WHERE f.created>=? AND f.created<? AND (?='' OR f.site=?) AND (?='' OR f.action=?)
 GROUP BY 1,2,3 ORDER BY 1 DESC,2,3 LIMIT 501`, from, to, b.Site, b.Site, b.Action, b.Action)
	if e != nil {
		return nil, e
	}
	items, e := rowJSON(rows)
	return object{"items": items[:min(len(items), 500)], "truncated": len(items) > 500}, e
}
