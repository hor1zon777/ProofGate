package platform

import (
	"bytes"
	"context"
	"crypto/hmac"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"time"
)

var secretPattern = regexp.MustCompile(`(?i)(?:sk_[a-z0-9_-]{16,}|bearer\s+[^\s"]+|[a-z0-9_-]{43,})|(?:session|token|password|secret|cookie)[=: ]+[^\s",;]+`)

func redact(value string) string { return secretPattern.ReplaceAllString(value, "[redacted]") }

// Keep the log cursor authenticated separately from the rows. This detects
// deletion of the last record as well as holes in the middle of the chain.
type auditState struct {
	Floor, Last, Copied, Pruned int64
	Base, Head, MAC             string
}
type auditRow struct {
	ID, At                      int64
	Actor, Site, Action, Detail string
	Version                     int
	Tag                         string
}

func (a *App) anchor(s auditState) string {
	s.MAC = ""
	return encode(keyed(a.key("audit-anchor/"+a.instance), asJSON(s)))
}
func (a *App) auditState(t *sql.Tx) (auditState, error) {
	var raw string
	if e := t.QueryRow("SELECT value FROM meta WHERE name='audit-state'").Scan(&raw); e != nil {
		return auditState{}, e
	}
	s, e := jsonValue[auditState](raw)
	if e != nil || !hmac.Equal([]byte(s.MAC), []byte(a.anchor(s))) {
		return s, errors.New("审计校验点无效")
	}
	return s, nil
}
func (a *App) saveState(t *sql.Tx, s auditState) error {
	s.MAC = a.anchor(s)
	_, e := t.Exec("INSERT OR REPLACE INTO meta VALUES('audit-state',?)", asJSON(s))
	return e
}
func (a *App) auditMAC(row auditRow, previous string) string {
	row.Tag = ""
	return encode(keyed(a.purposeKey("audit/"+a.instance, row.Version), previous+"."+asJSON(row)))
}
func (a *App) signRow(t *sql.Tx, s *auditState, row auditRow) error {
	if row.ID != s.Last+1 {
		return fmt.Errorf("审计记录缺失 #%d", s.Last+1)
	}
	v, e := nextKey(t, "audit")
	if e != nil {
		return e
	}
	row.Version = v
	s.Last, s.Head = row.ID, a.auditMAC(row, s.Head)
	_, e = t.Exec("INSERT INTO audit_tags VALUES(?,?,?)", row.ID, v, s.Head)
	return e
}
func (a *App) seedAudit(t *sql.Tx) error {
	s := auditState{}
	for {
		rows, e := t.Query("SELECT id,at,actor,site,action,detail FROM audit WHERE id>? ORDER BY id LIMIT 128", s.Last)
		if e != nil {
			return e
		}
		batch := []auditRow{}
		for rows.Next() {
			var row auditRow
			if e = rows.Scan(&row.ID, &row.At, &row.Actor, &row.Site, &row.Action, &row.Detail); e != nil {
				rows.Close()
				return e
			}
			batch = append(batch, row)
		}
		rows.Close()
		if e = rows.Err(); e != nil {
			return e
		}
		if len(batch) == 0 {
			break
		}
		for _, row := range batch {
			if clean := redact(row.Detail); clean != row.Detail {
				row.Detail = clean
				if !json.Valid([]byte(clean)) {
					row.Detail = asJSON("[redacted]")
				}
				if _, e = t.Exec("UPDATE audit SET detail=? WHERE id=?", row.Detail, row.ID); e != nil {
					return e
				}
			}
			if e = a.signRow(t, &s, row); e != nil {
				return e
			}
		}
	}
	return a.saveState(t, s)
}
func (a *App) audit(t *sql.Tx, actor, site, action string, details any) error {
	s, e := a.auditState(t)
	if e != nil {
		return e
	}
	row := auditRow{ID: s.Last + 1, At: stamp(), Actor: redact(actor), Site: site, Action: action, Detail: redact(asJSON(details))}
	if !json.Valid([]byte(row.Detail)) {
		row.Detail = asJSON("[redacted]")
	}
	if _, e = t.Exec("INSERT INTO audit VALUES(?,?,?,?,?,?)", row.ID, row.At, row.Actor, row.Site, row.Action, row.Detail); e != nil {
		return e
	}
	if e = a.signRow(t, &s, row); e != nil {
		return e
	}
	return a.saveState(t, s)
}

const auditSelect = `SELECT a.id,a.at,a.actor,a.site,a.action,a.detail,coalesce(m.version,0),coalesce(m.tag,'')
 FROM audit a LEFT JOIN audit_tags m ON m.id=a.id `

func readAudit(rows *sql.Rows) (auditRow, error) {
	var row auditRow
	err := rows.Scan(&row.ID, &row.At, &row.Actor, &row.Site, &row.Action, &row.Detail, &row.Version, &row.Tag)
	return row, err
}

func (a *App) verifyAudit(ctx context.Context) error {
	t, e := a.db.read.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return e
	}
	defer t.Rollback()
	s, e := a.auditState(t)
	if e != nil {
		return e
	}
	rows, e := t.QueryContext(ctx, auditSelect+"ORDER BY a.id")
	if e != nil {
		return e
	}
	defer rows.Close()
	prev, last := s.Base, s.Floor
	for rows.Next() {
		row, err := readAudit(rows)
		if err != nil {
			return err
		}
		if row.ID != last+1 || row.Version == 0 {
			return fmt.Errorf("审计记录或签名缺失 #%d", last+1)
		}
		if !hmac.Equal([]byte(row.Tag), []byte(a.auditMAC(row, prev))) {
			return fmt.Errorf("审计记录已变更 #%d", row.ID)
		}
		prev, last = row.Tag, row.ID
	}
	if e = rows.Err(); e != nil {
		return e
	}
	if last != s.Last || prev != s.Head {
		return fmt.Errorf("审计末尾缺失或变更 #%d", last+1)
	}
	files, e := t.QueryContext(ctx, "SELECT first,last,created,hash,signature FROM audit_files ORDER BY first")
	if e != nil {
		return e
	}
	defer files.Close()
	end := s.Pruned
	for files.Next() {
		var first, last, created int64
		var hash, sig string
		if e = files.Scan(&first, &last, &created, &hash, &sig); e != nil {
			return e
		}
		if first != end+1 || sig != a.fileTag(first, last, created, hash) {
			return fmt.Errorf("审计副本清单异常 #%d", first)
		}
		if !a.validCopy(first, last, hash) {
			return fmt.Errorf("审计副本缺失或变更 #%d–%d", first, last)
		}
		end = last
	}
	if e = files.Err(); e != nil {
		return e
	}
	if end != s.Copied {
		return errors.New("审计副本清单缺失")
	}
	return nil
}
func (a *App) validCopy(first, last int64, hash string) bool {
	path := a.auditPath(first, last)
	st, e := os.Lstat(path)
	if e != nil || !st.Mode().IsRegular() || st.Size() > 8<<20 {
		return false
	}
	raw, e := os.ReadFile(path)
	return e == nil && digest(string(raw)) == hash
}
func (a *App) auditPath(first, last int64) string {
	return a.path("audit", fmt.Sprintf("%020d-%020d.jsonl", first, last))
}
func (a *App) fileTag(first, last, created int64, hash string) string {
	return encode(keyed(a.key("audit-file/"+a.instance), asJSON([]any{first, last, created, hash})))
}

// Write and verify the independent copy before recording its range.
// A crash before commit only leaves a file that can be regenerated.
func (a *App) archiveAudit(ctx context.Context) error {
	if st, e := os.Lstat(a.path("audit")); e == nil && !st.IsDir() {
		return errors.New("invalid audit directory")
	}
	if e := os.MkdirAll(a.path("audit"), 0700); e != nil {
		return e
	}
	return a.db.timedTx(ctx, 30*time.Second, func(t *sql.Tx) error {
		s, e := a.auditState(t)
		if e != nil {
			return e
		}
		if s.Copied == s.Last {
			return nil
		}
		prev := s.Base
		if s.Copied > s.Floor {
			if e = t.QueryRow("SELECT tag FROM audit_tags WHERE id=?", s.Copied).Scan(&prev); e != nil {
				return e
			}
		}
		first := s.Copied + 1
		rows, e := t.Query(auditSelect+"WHERE a.id>? ORDER BY a.id LIMIT 256", s.Copied)
		if e != nil {
			return e
		}
		defer rows.Close()
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		for rows.Next() {
			row, err := readAudit(rows)
			if err != nil {
				return err
			}
			if row.ID != s.Copied+1 || row.Tag != a.auditMAC(row, prev) {
				return fmt.Errorf("审计记录缺失或变更 #%d", s.Copied+1)
			}
			if e = enc.Encode(row); e != nil {
				return e
			}
			s.Copied, prev = row.ID, row.Tag
			if buf.Len() > 4<<20 {
				break
			}
		}
		rows.Close()
		if e = rows.Err(); e != nil {
			return e
		}
		if s.Copied < first {
			return errors.New("审计尾部缺失")
		}
		path := a.auditPath(first, s.Copied)
		if e = atomicFile(path, buf.Bytes()); e != nil {
			return e
		}
		raw, e := os.ReadFile(path)
		if e != nil || !bytes.Equal(raw, buf.Bytes()) {
			return errors.New("审计副本复检失败")
		}
		hash, now := digest(string(raw)), stamp()
		if _, e = t.Exec("INSERT INTO audit_files VALUES(?,?,?,?,?)", first, s.Copied, now, hash, a.fileTag(first, s.Copied, now, hash)); e != nil {
			return e
		}
		return a.saveState(t, s)
	})
}
