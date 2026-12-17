package platform

import (
	"context"
	"database/sql"
	"strings"
)

// Only closed UTC hours are materialized. A late change invalidates the
// affected hour in the same transaction, so readers always see either the
// complete summary or current detail, never both.
const experimentSchema = `
CREATE TABLE IF NOT EXISTS report_hours(hour INTEGER PRIMARY KEY,revision INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS report_groups(hour INTEGER,site TEXT,action TEXT,version INTEGER,arm TEXT,first INTEGER,last INTEGER,
 sample INTEGER,issued INTEGER,verified INTEGER,completed INTEGER,timeouts INTEGER,hard INTEGER,alternative INTEGER,failed INTEGER,abandoned INTEGER,pending INTEGER,reviewed INTEGER,normal INTEGER,normalIssued INTEGER,normalCompleted INTEGER,normalTimeout INTEGER,falseReject INTEGER,normalStepUp INTEGER,abuse INTEGER,intercepted INTEGER,costSamples INTEGER,computeMicros INTEGER,smsMicros INTEGER,otherMicros INTEGER,
 PRIMARY KEY(hour,site,action,version,arm)) WITHOUT ROWID;
`

func initReports(db *database) error {
	return db.tx(context.Background(), func(t *sql.Tx) error {
		if _, e := t.Exec(experimentSchema); e != nil {
			return e
		}
		var ready bool
		if e := t.QueryRow("SELECT EXISTS(SELECT 1 FROM meta WHERE name='report-hours')").Scan(&ready); e != nil {
			return e
		}
		if !ready {
			if _, e := t.Exec(`INSERT OR IGNORE INTO report_hours SELECT DISTINCT at/3600*3600,1 FROM decisions;
   INSERT INTO meta VALUES('report-hours',1)`); e != nil {
				return e
			}
		}
		for table, column := range map[string]string{"decisions": "id", "flows": "id", "outcomes": "flow", "business_costs": "flow", "business_results": "flow"} {
			for _, op := range []string{"INSERT", "UPDATE", "DELETE"} {
				ref := "new."
				if op == "DELETE" {
					ref = "old."
				}
				change := "UPDATE report_hours SET revision=revision+1 WHERE hour=(SELECT at/3600*3600 FROM decisions WHERE id=" + ref + column + ");"
				if table == "decisions" {
					change = "INSERT INTO report_hours VALUES(" + ref + "at/3600*3600,1) ON CONFLICT(hour) DO UPDATE SET revision=revision+1;"
					if op == "UPDATE" {
						change += "UPDATE report_hours SET revision=revision+1 WHERE hour=old.at/3600*3600 AND old.at!=new.at;"
					}
				}
				triggerOp := op
				if table == "flows" && op == "UPDATE" {
					triggerOp = "UPDATE OF verified,completed,verdict"
				}
				if _, e := t.Exec("CREATE TRIGGER IF NOT EXISTS dirty_" + table + "_" + op + " AFTER " + triggerOp + " ON " + table + " BEGIN " + change + " END"); e != nil {
					return e
				}
			}
		}
		return nil
	})
}

const rollupCols = "site,action,version,arm,first,last,sample,issued,verified,completed,timeouts,hard,alternative,failed,abandoned,pending,reviewed,normal,normalIssued,normalCompleted,normalTimeout,falseReject,normalStepUp,abuse,intercepted,costSamples,computeMicros,smsMicros,otherMicros"

func groupDecisions(source string) string {
	return `WITH samples AS (
 SELECT d.site,d.action,d.version,d.effect,d.at,
 CASE
      WHEN json_extract(d.features,'$.rollout') BETWEEN 1 AND 99 AND json_extract(d.features,'$.group') IS NOT NULL THEN
       CASE WHEN json_extract(d.features,'$.group')<json_extract(d.features,'$.rollout') THEN 'treatment' ELSE 'control' END
      ELSE 'unassigned' END arm,
 coalesce(nullif(d.review,''),f.verdict,'') label, f.id flow,coalesce(f.completed,case when b.result='completed' then b.at end) completed,f.verified,o.outcome,b.result,

 c.compute,c.sms,c.other
 FROM (` + source + `) d
 LEFT JOIN flows f ON f.id=d.id LEFT JOIN outcomes o ON o.flow=d.id LEFT JOIN business_costs c ON c.flow=d.id LEFT JOIN business_results b ON b.flow=d.id
 )
 SELECT site,action,version,arm,min(at) AS first,max(at) AS last,count(*) sample,count(flow) issued,count(verified) verified,count(completed) completed,
 count(*) FILTER(WHERE outcome='timeout') timeouts,
 count(*) FILTER(WHERE effect='hard') hard,
 count(*) FILTER(WHERE result='completed') alternative,
 count(*) FILTER(WHERE result='failed' AND completed IS NULL) failed,
 count(*) FILTER(WHERE result='abandoned' AND completed IS NULL) abandoned,
 count(flow) FILTER(WHERE completed IS NULL AND coalesce(result,'unknown')='unknown') pending,
 count(*) FILTER(WHERE label IN ('legitimate','abuse')) reviewed,
 count(*) FILTER(WHERE label='legitimate') normal,
 count(flow) FILTER(WHERE label='legitimate') normalIssued,
 count(completed) FILTER(WHERE label='legitimate') normalCompleted,
 count(*) FILTER(WHERE label='legitimate' AND outcome='timeout') normalTimeout,
 count(*) FILTER(WHERE label='legitimate' AND effect IN ('hard','deny')) falseReject,
 count(*) FILTER(WHERE label='legitimate' AND effect='step_up') normalStepUp,
 count(*) FILTER(WHERE label='abuse') abuse,
 count(*) FILTER(WHERE label='abuse' AND effect IN ('hard','deny','step_up')) intercepted,
 count(compute) costSamples,sum(compute) computeMicros,sum(sms) smsMicros,sum(other) otherMicros
 FROM samples GROUP BY site,action,version,arm`
}

func (db *database) refreshReports(ctx context.Context, batch int) error {
	cutoff := stamp() / 3600 * 3600
	rows, e := db.read.QueryContext(ctx, "SELECT hour,revision FROM report_hours WHERE revision>0 AND hour<? ORDER BY hour DESC LIMIT ?", cutoff, batch)
	if e != nil {
		return e
	}
	pending, e := rowJSON(rows)
	if e != nil {
		return e
	}
	for _, item := range pending {
		hour := item["hour"].(int64)
		// Do the expensive joins on a reader, then publish only if no writes
		// arrived while it was reading.
		rows, e = db.read.QueryContext(ctx, groupDecisions("SELECT * FROM decisions INDEXED BY decisions_ttl WHERE at>=? AND at<?"), hour, hour+3600)
		if e != nil {
			return e
		}
		groups, err := rowJSON(rows)
		if err != nil {
			return err
		}
		if e = db.tx(ctx, func(t *sql.Tx) error {
			res, err := t.Exec("UPDATE report_hours SET revision=0 WHERE hour=? AND revision=?", hour, item["revision"])
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return nil
			}
			if _, err = t.Exec("DELETE FROM report_groups WHERE hour=?", hour); err != nil {
				return err
			}
			if len(groups) == 0 {
				_, err = t.Exec("DELETE FROM report_hours WHERE hour=?", hour)
				return err
			}
			cols := strings.Split(rollupCols, ",")
			stmt, err := t.Prepare("INSERT INTO report_groups VALUES(?" + strings.Repeat(",?", len(cols)) + ")")
			if err != nil {
				return err
			}
			defer stmt.Close()
			for _, g := range groups {
				args := []any{hour}
				for _, col := range cols {
					args = append(args, g[col])
				}
				if _, err = stmt.Exec(args...); err != nil {
					return err
				}
			}
			return nil
		}); e != nil {
			return e
		}
	}
	return nil
}
func reportQuery(f filter, split string) (string, []any) {
	raw := "SELECT d.* FROM report_hours h CROSS JOIN decisions d INDEXED BY decisions_ttl WHERE h.hour>=? AND h.revision>0 AND d.at>=h.hour AND d.at<h.hour+3600 AND " + f.where
	cached := "SELECT " + rollupCols + " FROM report_groups g WHERE EXISTS(SELECT 1 FROM report_hours h WHERE h.hour=g.hour AND h.revision=0) AND " + strings.Replace(f.where, "at>=?", "hour>=?", 1)
	arm := "'all'"
	if split == "rollout" {
		arm = "arm"
	}
	stmt := `WITH live AS (` + groupDecisions(raw) + `), combined AS (SELECT * FROM live UNION ALL ` + cached + `)
 SELECT site,action,version,` + arm + ` AS arm,min(first) first,max(last) last,
 sum(sample) sample,
 sum(issued) issued,
 sum(verified) verified,
 sum(completed) completed,
 sum(timeouts) timeouts,
 sum(hard) hard,
 sum(alternative) alternative,
 sum(failed) failed,
 sum(abandoned) abandoned,
 sum(pending) pending,
 sum(reviewed) reviewed,
 sum(normal) normal,
 sum(normalIssued) normalIssued,
 sum(normalCompleted) normalCompleted,
 sum(normalTimeout) normalTimeout,
 sum(falseReject) falseReject,
 sum(normalStepUp) normalStepUp,
 sum(abuse) abuse,
 sum(intercepted) intercepted,
 sum(costSamples) costSamples,
 sum(computeMicros) computeMicros,
 sum(smsMicros) smsMicros,
 sum(otherMicros) otherMicros
 FROM combined GROUP BY 1,2,3,4 ORDER BY site,action,version DESC,arm LIMIT 501`
	args := append([]any{f.since}, f.args...)
	return stmt, append(args, f.args...)
}
