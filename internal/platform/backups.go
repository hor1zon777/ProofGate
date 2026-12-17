package platform

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type plan struct {
	Enabled     bool   `json:"enabled"`
	Zone        string `json:"zone"`
	Hour        int    `json:"hour"`
	Every       int    `json:"every"`
	Daily       int    `json:"daily"`
	Weekly      int    `json:"weekly"`
	Since       int64  `json:"since"`
	EventDays   int    `json:"eventDays"`
	ArchiveLogs bool   `json:"archiveLogs"`
}

func defaultPlan() plan { return plan{true, "Asia/Shanghai", 3, 24, 7, 4, stamp(), 30, false} }
func (p plan) window(now time.Time) (last, next int64, err error) {
	if p.Hour < 0 || p.Hour > 23 || p.Every != 24 && p.Every != 12 && p.Every != 6 && p.Every != 1 || p.Daily < 1 || p.Daily > 60 || p.Weekly < 0 || p.Weekly > 52 || len(p.Zone) > 64 || p.Zone == "" {
		return 0, 0, invalid("计划时间或保留数量无效")
	}
	loc, err := time.LoadLocation(p.Zone)
	if err != nil {
		return 0, 0, invalid("时区名称无效")
	}
	z := now.In(loc)
	for d := -2; d <= 2; d++ {
		for hour := p.Hour % p.Every; hour < 24; hour += p.Every {
			at := time.Date(z.Year(), z.Month(), z.Day()+d, hour, 0, 0, 0, loc).Unix()
			if at <= now.Unix() {
				last = max(last, at)
			} else if next == 0 || at < next {
				next = at
			}
		}
	}
	return last, next, nil
}
func (a *App) plan() (plan, error) {
	s, e := a.db.meta("schedule")
	if e != nil {
		return plan{}, e
	}
	p, e := jsonValue[plan](s)
	if p.EventDays == 0 {
		p.EventDays = 30
	}
	return p, e
}

type job struct {
	ID       string `json:"id"`
	Action   string `json:"action"`
	Actor    string `json:"actor"`
	Target   string `json:"target"`
	Started  int64  `json:"started"`
	Finished int64  `json:"finished"`
	Status   string `json:"status"`
	Detail   string `json:"detail"`
	Stage    string `json:"stage,omitempty"`
}
type jobState struct {
	mu      sync.Mutex
	current job
	retry   int64
}

func (a *App) progress(stage string) {
	a.jobs.mu.Lock()
	defer a.jobs.mu.Unlock()
	if a.jobs.current.Status == "running" {
		a.jobs.current.Stage = stage
	}
}

func (a *App) journal(j job) error {
	a.journalMu.Lock()
	defer a.journalMu.Unlock()
	f, e := os.OpenFile(a.path("backup-audit.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	defer f.Close()
	j.Actor = redact(j.Actor)
	j.Detail = redact(j.Detail)
	if e = json.NewEncoder(f).Encode(j); e != nil {
		return e
	}
	return f.Sync()
}
func (a *App) recentJobs() []job {
	a.journalMu.Lock()
	defer a.journalMu.Unlock()
	out := []job{}
	f, e := os.Open(a.path("backup-audit.jsonl"))
	if e != nil {
		return out
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil {
		return out
	}
	_, _ = f.Seek(max(0, st.Size()-65536), io.SeekStart)
	raw, e := io.ReadAll(f)
	if e != nil {
		return out
	}
	lines := strings.Split(string(raw), "\n")
	for i := len(lines) - 1; i >= 0 && len(out) < 30; i-- {
		var j job
		if json.Unmarshal([]byte(lines[i]), &j) == nil && j.Finished != 0 {
			out = append(out, j)
		}
	}
	return out
}
func (a *App) beginJob(actor, action, target string) (job, error) {
	a.jobs.mu.Lock()
	defer a.jobs.mu.Unlock()
	if a.jobs.current.Status == "running" {
		return job{}, problem(409, "task_running", "已有备份或恢复任务正在执行")
	}
	j := job{ID: random(12), Actor: actor, Action: action, Target: target, Started: stamp(), Status: "running"}
	if err := a.journal(j); err != nil {
		return job{}, err
	}
	a.jobs.current = j
	return j, nil
}
func (a *App) endJob(j job, e error) {
	j.Finished = stamp()
	j.Status = "success"
	if e != nil {
		report(e)
		j.Status = "failed"
		j.Detail = "操作失败，请查看服务日志"
		var p *apiError
		if errors.As(e, &p) {
			j.Detail = p.Message
		}
	}
	a.jobs.mu.Lock()
	a.jobs.current = j
	if j.Action == "auto" && e != nil {
		a.jobs.retry = stamp() + 900
	}
	a.jobs.mu.Unlock()
	report(a.journal(j))
	a.mu.RLock()
	defer a.mu.RUnlock()
	if !a.maintaining.Load() {
		report(a.db.tx(context.Background(), func(t *sql.Tx) error {
			return a.audit(t, j.Actor, "", "backup."+j.Action, object{"id": j.Target, "status": j.Status, "job": j.ID})
		}))
	}
}
func (a *App) queueBackup(actor, kind, note string) (job, error) {
	j, e := a.beginJob(actor, kind, "")
	if e != nil {
		return j, e
	}
	a.workers.Go(func() {
		a.mu.RLock()
		info, e := a.createBackup(kind, note)
		result := j
		result.Target = info.ID
		if e == nil && kind == "auto" {
			e = atomicFile(a.path("last-auto"), []byte(strconv.FormatInt(info.Created, 10)))
			if e == nil {
				if p, err := a.plan(); err == nil {
					e = a.prune(p)
				}
			}
		}
		a.mu.RUnlock()
		a.endJob(result, e)
	})
	return j, nil
}
func (a *App) lastAuto() int64 {
	last, _ := os.ReadFile(a.path("last-auto"))
	at, _ := strconv.ParseInt(string(last), 10, 64)
	return at
}
func (a *App) scheduled(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	p, e := a.plan()
	if e != nil || !p.Enabled {
		return
	}
	last, _, e := p.window(time.Now())
	if e != nil || last <= p.Since || last <= a.lastAuto() {
		return
	}
	a.jobs.mu.Lock()
	idle := a.jobs.current.Status != "running" && a.jobs.retry < stamp()
	a.jobs.mu.Unlock()
	if idle {
		_, e = a.queueBackup("system", "auto", "定时备份")
		report(e)
	}
}
func (a *App) entries() ([]backupEntry, error) {
	files, e := os.ReadDir(a.path("backups"))
	if e != nil {
		return nil, e
	}
	items := []backupEntry{}
	for _, f := range files {
		id, ok := strings.CutSuffix(f.Name(), ".pcbk")
		if ok && generationRE.MatchString(id) && f.Type().IsRegular() {
			items = append(items, a.readEntry(id))
		}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].Created > items[j].Created })
	return items, nil
}
func (a *App) removeEntry(id string) error {
	if !generationRE.MatchString(id) {
		return notFound
	}
	if e := os.Remove(a.backupPath(id)); e != nil {
		return e
	}
	e := os.Remove(a.path("backups", id+".json"))
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	return e
}
func (a *App) prune(p plan) error {
	list, e := a.entries()
	if e != nil {
		return e
	}
	loc, e := time.LoadLocation(p.Zone)
	if e != nil {
		return e
	}
	weeks := map[string]bool{}
	kept := 0
	for _, item := range list {
		if item.Broken || item.Verified == 0 || item.Pinned || item.Imported || item.Kind != "auto" {
			continue
		}
		if kept < p.Daily {
			kept++
			continue
		}
		year, w := time.Unix(item.Created, 0).In(loc).ISOWeek()
		key := fmt.Sprintf("%d-%d", year, w)
		if len(weeks) < p.Weekly && !weeks[key] {
			weeks[key] = true
			continue
		}
		if e = a.removeEntry(item.ID); e != nil {
			return e
		}
		report(a.journal(job{ID: random(12), Actor: "system", Action: "prune", Target: item.ID, Started: stamp(), Finished: stamp(), Status: "success"}))
	}
	return nil
}

func (a *App) backups(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
	if !p.backup("list") {
		return nil, denied
	}
	list, e := a.entries()
	if e != nil {
		return nil, e
	}
	cfg, e := a.plan()
	if e != nil {
		return nil, e
	}
	last, next, e := cfg.window(time.Now())
	if e != nil {
		return nil, e
	}
	if !cfg.Enabled {
		next = 0
	}
	a.jobs.mu.Lock()
	curr := a.jobs.current
	a.jobs.mu.Unlock()
	recent := a.recentJobs()
	if curr.ID == "" && len(recent) > 0 {
		curr = recent[0]
	}
	space, _ := diskFree(a.Data)
	var size int64
	if e = a.db.read.QueryRow("SELECT page_count*page_size FROM pragma_page_count(),pragma_page_size()").Scan(&size); e != nil {
		return nil, e
	}
	return object{"capacity": a.capacity(size, space), "instance": a.instance, "plan": cfg, "items": list, "job": curr, "history": recent, "next": next, "last": a.lastAuto(), "overdue": cfg.Enabled && last > cfg.Since && last > a.lastAuto() && stamp() > last+600, "free": space, "size": size, "replica": a.Replica != ""}, nil
}
func (a *App) manualBackup(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
	if !p.backup("create") {
		return nil, denied
	}
	var b struct{ Note string }
	if e := decode(r, &b); e != nil {
		return nil, e
	}
	if len(b.Note) > 320 {
		return nil, invalid("备注太长")
	}
	return a.queueBackup(p.Name, "manual", b.Note)
}
func (a *App) setPlan(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
	if !p.backup("plan") {
		return nil, denied
	}
	var b plan
	if e := decode(r, &b); e != nil {
		return nil, e
	}
	if b.EventDays < 7 || b.EventDays > 30 {
		return nil, invalid("在线事件日志需保留 7 到 30 天")
	}
	if _, _, e := b.window(time.Now()); e != nil {
		return nil, e
	}
	b.Since = stamp()
	e := a.db.tx(r.Context(), func(t *sql.Tx) error {
		if _, err := t.Exec("UPDATE meta SET value=? WHERE name='schedule'", asJSON(b)); err != nil {
			return err
		}
		return a.audit(t, p.Name, "", "backup.schedule", b)
	})
	return b, e
}

func (a *App) importBackup(w http.ResponseWriter, r *http.Request, p principal) (res any, err error) {
	if !p.backup("import") {
		return nil, denied
	}
	if r.ContentLength <= 0 || r.ContentLength > maxArchive {
		return nil, invalid("请上传大小不超过 64 GiB 的加密备份包")
	}
	if err = enough(a.Data, r.ContentLength*2); err != nil {
		return nil, err
	}
	j, err := a.beginJob(p.Name, "import", "")
	if err != nil {
		return nil, err
	}
	defer func() { a.endInline(j, err) }()
	tmp := a.path("backups", "."+j.ID+".part")
	defer os.Remove(tmp)
	if err = streamFile(tmp, func(f *os.File) error { _, e := io.Copy(f, r.Body); return e }); err != nil {
		return nil, err
	}
	info, e := a.probeArchive(tmp)
	if e != nil {
		return nil, e
	}
	j.Target = info.ID
	if _, e = os.Stat(a.backupPath(info.ID)); !errors.Is(e, os.ErrNotExist) {
		return nil, invalid("本机已有此备份")
	}
	if err = os.Rename(tmp, a.backupPath(info.ID)); err != nil {
		return nil, err
	}
	return info, a.saveFlags(info.ID, backupFlags{Verified: stamp(), Pinned: true, Imported: true, Replica: a.replicate(info.ID)})
}

// Inline operations already hold the HTTP generation read lock. Never acquire
// another read lock while a restore may be waiting.
func (a *App) endInline(j job, e error) {
	j.Status = "success"
	j.Finished = stamp()
	if e != nil {
		j.Status = "failed"
		j.Detail = "操作未完成"
		var p *apiError
		if errors.As(e, &p) {
			j.Detail = p.Message
		}
	}
	a.jobs.mu.Lock()
	a.jobs.current = j
	a.jobs.mu.Unlock()
	report(a.journal(j))
	report(a.db.tx(context.Background(), func(t *sql.Tx) error {
		return a.audit(t, j.Actor, "", "backup."+j.Action, object{"id": j.Target, "status": j.Status, "job": j.ID})
	}))
}
func (a *App) previewToken(p principal, id string, expires int64) string {
	return encode(keyed(a.key("trial/"+a.epoch), p.ID+"."+id+"."+strconv.FormatInt(expires, 10)))
}
func (a *App) backupAction(w http.ResponseWriter, r *http.Request, p principal) (res any, err error) {
	action, id := r.PathValue("action"), r.PathValue("id")
	if !generationRE.MatchString(id) {
		return nil, notFound
	}
	perm := action
	switch action {
	case "preview":
		perm = "restore"
	case "pin", "replicate":
		perm = "plan"
	case "check":
		perm = "list"
	case "export", "delete", "restore":
	default:
		return nil, notFound
	}
	if !p.backup(perm) {
		return nil, denied
	}
	var b struct {
		Code, Confirm, Preview string
		Expires                int64
		Pinned                 bool
	}
	if e := decode(r, &b); e != nil {
		return nil, e
	}
	if action == "restore" {
		if b.Confirm != id || b.Expires <= stamp() || !hmac.Equal([]byte(b.Preview), []byte(a.previewToken(p, id, b.Expires))) {
			return nil, invalid("请先试恢复并确认备份编号")
		}
	}
	if action == "delete" && b.Confirm != id {
		return nil, invalid("请输入完整备份编号以确认删除")
	}
	if action == "delete" || action == "export" || action == "restore" {
		if e := a.reauth(r.Context(), p, b.Code); e != nil {
			return nil, e
		}
	}
	if action == "restore" {
		if e := a.approved(r.Context(), p, "restore", id, func(*sql.Tx) error { return nil }); e != nil {
			return nil, e
		}
	}
	j, err := a.beginJob(p.Name, action, id)
	if err != nil {
		return nil, err
	}
	if action == "restore" {
		a.workers.Go(func() { e := a.restore(id); a.endJob(j, e) })
		return j, nil
	}
	defer func() { a.endInline(j, err) }()
	file := a.backupPath(id)
	if _, e := os.Stat(file); e != nil {
		return nil, notFound
	}
	flags := a.flags(id)
	switch action {
	case "pin":
		flags.Pinned = b.Pinned
	case "check", "preview":
		result, e := a.preview(id)
		if e != nil {
			flags.Verified = 0
			report(a.saveFlags(id, flags))
			return nil, e
		}
		flags.Verified = stamp()
		if action == "preview" {
			expires := stamp() + 600
			result["expires"] = expires
			result["preview"] = a.previewToken(p, id, expires)
		}
		return result, a.saveFlags(id, flags)
	case "replicate":
		if a.Replica == "" {
			return nil, invalid("尚未配置异机目录")
		}
		if _, e := a.probeArchive(file); e != nil {
			return nil, e
		}
		flags.Replica = a.replicate(id)
		if flags.Replica == "failed" {
			report(a.saveFlags(id, flags))
			return nil, problem(503, "copy_failed", "异机副本写入失败")
		}
	case "export":
		if _, e := a.probeArchive(file); e != nil {
			return nil, e
		}
		f, e := os.Open(file)
		if e != nil {
			return nil, e
		}
		defer f.Close()
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", `attachment; filename="proofgate-`+id+`.pcbk"`)
		http.ServeContent(w, r, filepath.Base(file), time.Time{}, f)
		return nil, nil
	case "delete":
		if flags.Pinned {
			return nil, invalid("请先取消保留")
		}
		list, e := a.entries()
		if e != nil {
			return nil, e
		}
		safe := false
		for _, v := range list {
			if v.ID != id && !v.Broken && v.Verified > 0 {
				if _, e = a.probeArchive(a.backupPath(v.ID)); e == nil {
					safe = true
					break
				}
			}
		}
		if !safe {
			return nil, invalid("至少保留一份已校验的可用备份")
		}
		return object{"success": true}, a.removeEntry(id)
	}
	return object{"success": true}, a.saveFlags(id, flags)
}
