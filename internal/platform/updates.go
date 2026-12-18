package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

type updatePlan struct {
	GitHubProxy  *githubProxy `json:"githubProxy,omitempty"`
	Before       string       `json:"before,omitempty"`
	Source       string       `json:"source,omitempty"`
	RollbackTo   string       `json:"rollbackTo,omitempty"`
	Mode         string       `json:"mode,omitempty"`
	Enabled      bool         `json:"enabled"`
	Time         string       `json:"time"`
	Next         int64        `json:"next"`
	Last         int64        `json:"last"`
	Result       string       `json:"result"`
	Kind         string       `json:"kind,omitempty"`
	Job          string       `json:"job,omitempty"`
	Latest       string       `json:"latest,omitempty"`
	Revision     string       `json:"revision,omitempty"`
	Notes        string       `json:"notes,omitempty"`
	Availability string       `json:"availability,omitempty"`
	Verified     bool         `json:"verified,omitempty"`
}

var releaseTag = regexp.MustCompile(`^v[0-9]{1,9}\.[0-9]{1,9}(\.[0-9]{1,9})?$`)
var releaseCommit = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

func (p *updatePlan) start(kind string, now time.Time) {
	p.Source, p.RollbackTo, p.Mode = "", "", ""
	p.Availability = ""
	p.Last, p.Job, p.Kind, p.Result, p.Verified = now.Unix(), random(12), kind, "running", false
}

func (p *updatePlan) schedule(now time.Time) error {
	clock, err := time.Parse("15:04", p.Time)
	if err != nil || clock.Format("15:04") != p.Time {
		return invalid("检查时间应为 00:00 至 23:59")
	}
	p.Next = 0
	if p.Enabled {
		zone := time.FixedZone("UTC+8", 8*3600)
		today := now.In(zone)
		next := time.Date(today.Year(), today.Month(), today.Day(), clock.Hour(), clock.Minute(), 0, 0, zone)
		if !next.After(now) {
			next = next.AddDate(0, 0, 1)
		}
		p.Next = next.Unix()
	}
	return nil
}

func (a *App) updatePlan() (updatePlan, error) {
	var plan updatePlan
	raw, e := a.db.meta("docker-updates")
	if errors.Is(e, sql.ErrNoRows) {
		return updatePlan{Time: "04:15"}, nil
	}
	if e == nil {
		e = json.Unmarshal([]byte(raw), &plan)
	}
	return plan, e
}

func (a *App) saveUpdate(ctx context.Context, plan updatePlan, actor, action string) error {
	if action == "update.result" {
		if e := a.archiveUpdate(plan); e != nil {
			return e
		}
	}
	return a.db.tx(ctx, func(tx *sql.Tx) error {
		return a.persistUpdate(tx, plan, actor, action)
	})
}
func (a *App) persistUpdate(tx *sql.Tx, plan updatePlan, actor, action string) error {
	if _, e := tx.Exec("INSERT OR REPLACE INTO meta(name,value) VALUES('docker-updates',?)", asJSON(plan)); e != nil {
		return e
	}
	plan.Notes = "" // Keep remote release notes out of the audit chain.
	return a.audit(tx, actor, "", action, plan)
}

func (a *App) updateStatus(plan updatePlan, online bool) object {
	return object{"plan": plan, "online": online, "current": a.runningVersion(), "previous": a.previousUpdate(), "events": updateEvents(plan.Job)}
}

func (a *App) updates(_ http.ResponseWriter, r *http.Request, p principal) (any, error) {
	if !p.owner() {
		return nil, denied
	}
	var b struct {
		Enabled    *bool
		Time, Code string
	}
	if r.Method == http.MethodPost {
		if e := decode(r, &b); e != nil {
			return nil, e
		}
		if b.Enabled == nil {
			return nil, invalid("请选择是否开启自动更新")
		}
	}
	a.updateMu.Lock()
	defer a.updateMu.Unlock()
	plan, e := a.updatePlan()
	if e != nil {
		return nil, e
	}
	online := time.Since(a.updateSeen) < time.Minute
	if a.updateHold.Load() {
		// Don't present an unaccepted candidate as the active version.
		state := a.updateStatus(plan, online)
		state["current"] = ""
		return state, nil
	}
	if r.Method == http.MethodPost {
		if plan.Kind == "rollback" && (plan.Result == "running" || plan.Result == "queued") {
			return nil, problem(409, "task_running", "回滚期间不能修改更新计划")
		}
		if *b.Enabled && !online {
			return nil, invalid("更新服务未连接，请先启动 Docker 更新服务")
		}
		if *b.Enabled && plan.Result == "blocked" {
			return nil, invalid("上次升级未完成，请先按恢复手册处理")
		}
		plan.Enabled, plan.Time = *b.Enabled, b.Time
		if e = plan.schedule(time.Now()); e != nil {
			return nil, e
		}
		if e = a.reauth(r.Context(), p, b.Code); e != nil {
			return nil, e
		}
		if e = a.saveUpdate(r.Context(), plan, p.Name, "update.schedule"); e != nil {
			return nil, e
		}
	}
	return a.updateStatus(plan, online), nil
}

func (a *App) manualUpdate(_ http.ResponseWriter, r *http.Request, p principal) (any, error) {
	if !p.owner() {
		return nil, denied
	}
	var b struct{ Code, Tag, Revision, Source, Mode string }
	if e := decode(r, &b); e != nil {
		return nil, e
	}
	a.updateMu.Lock()
	defer a.updateMu.Unlock()
	plan, e := a.updatePlan()
	if e != nil {
		return nil, e
	}
	if time.Since(a.updateSeen) >= time.Minute {
		return nil, invalid("更新服务未连接")
	}
	if plan.Result == "queued" || plan.Result == "running" {
		return nil, problem(409, "task_running", "已有更新任务正在执行")
	}
	if plan.Result == "blocked" {
		return nil, invalid("请先处理上次未完成的升级")
	}
	kind := r.PathValue("action")
	switch kind {
	case "rollback":
		return a.queueRollback(r, p, plan, b.Source, b.Mode, b.Code)
	case "check":
		if !a.limiter.allow("updates:"+p.ID, 4, time.Minute) {
			return nil, limited
		}
	case "upgrade":
		if plan.Result != "available" || plan.Latest != b.Tag || plan.Revision != b.Revision || !releaseCommit.MatchString(b.Revision) {
			return nil, invalid("版本信息已变化，请重新检查更新")
		}
		if e = a.reauth(r.Context(), p, b.Code); e != nil {
			return nil, e
		}
	default:
		return nil, denied
	}
	plan.start(kind, time.Now())
	plan.Before = a.runningVersion()
	plan.Result = "queued"
	if e = a.saveUpdate(r.Context(), plan, p.Name, "update."+kind); e != nil {
		return nil, e
	}
	return a.updateStatus(plan, true), nil
}

// Only the private Unix socket serves these routes. Poll returns an opaque job
// ID and fixed action. Fetch jobs may request their validated proxy separately.
func (a *App) updateWorker() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /github-proxy/{id}", a.workerGitHubProxy)
	mux.HandleFunc("GET /probe/{id}", func(w http.ResponseWriter, r *http.Request) {
		plan, err := a.updatePlan()
		if err != nil || !a.updateHold.Load() || plan.Job != r.PathValue("id") || !plan.Verified || plan.Result != "running" || plan.Availability != "available" || a.db.read.PingContext(r.Context()) != nil {
			fail(w, busy)
			return
		}
		jsonResponse(w, 200, object{"ok": true})
	})
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if a.updateHold.Load() || a.db.read.PingContext(r.Context()) != nil {
			fail(w, busy)
			return
		}
		jsonResponse(w, 200, object{"ok": true})
	})
	mux.HandleFunc("GET /ready/{id}", func(w http.ResponseWriter, r *http.Request) {
		plan, e := a.updatePlan()
		a.jobs.mu.Lock()
		running := a.jobs.current.Status == "running"
		a.jobs.mu.Unlock()
		query := r.URL.Query()
		authorized := plan.Kind == "upgrade" || (plan.Kind == "auto" && plan.Enabled)
		if plan.Kind == "rollback" && plan.Source == query.Get("source") && updateID.MatchString(plan.Source) {
			authorized = (plan.Mode == "program" && query.Get("mode") == "program") ||
				((plan.Mode == "" || plan.Mode == "snapshot") && query.Get("mode") == "")
		}
		if e != nil || running || !authorized || !plan.Verified || plan.Availability != "available" || plan.Result != "running" || r.PathValue("id") != plan.Job {
			fail(w, busy)
			return
		}
		if plan.Kind == "rollback" && plan.Mode == "program" {
			hash, err := rollbackSchema(a.db.read)
			if err != nil || hash != query.Get("schema") {
				fail(w, invalid("目标程序和当前数据库结构不匹配"))
				return
			}
		}
		jsonResponse(w, 200, object{"ok": true})
	})
	mux.HandleFunc("POST /poll", func(w http.ResponseWriter, r *http.Request) {
		now := time.Now()
		a.updateSeen = now
		plan, e := a.updatePlan()
		if e != nil {
			fail(w, e)
			return
		}
		// The sole worker polls synchronously. After a crash or a lost result
		// it can reconcile the persisted job without retrying a cutover.
		if r.URL.Query().Has("pending") {
			if plan.Result != "blocked" || plan.Enabled {
				plan.Enabled, plan.Next, plan.Result = false, 0, "blocked"
				if e = a.saveUpdate(r.Context(), plan, "system", "update.result"); e != nil {
					fail(w, e)
					return
				}
			}
			w.WriteHeader(204)
			return
		}
		if plan.Result == "blocked" || (plan.Result == "running" && r.URL.Query().Has("resume")) {
			plan.Result = "failed"
			events := updateEvents(plan.Job)
			if len(events) > 0 {
				switch events[len(events)-1].Code {
				case "rolledback", "reverted":
					plan.Enabled, plan.Next, plan.Result = false, 0, "rolledback"
				case "complete":
					plan.Result = "updated"
				}
			}
			if e = a.saveUpdate(r.Context(), plan, "system", "update.result"); e != nil {
				fail(w, e)
				return
			}
		}
		if plan.Result == "queued" {
			// Never deploy a manual request hours later after an outage.
			plan.Result = "running"
			if now.Unix()-plan.Last >= 90 {
				plan.Result = "failed"
			}
			action := "update.start"
			if plan.Result == "failed" {
				action = "update.result"
			}
			if e = a.saveUpdate(r.Context(), plan, "system", action); e != nil {
				fail(w, e)
				return
			}
			if plan.Result == "running" {
				if plan.Kind == "rollback" && plan.Mode == "program" {
					fmt.Fprintf(w, "%s program %s", plan.Job, plan.Source)
				} else if plan.Kind == "rollback" {
					fmt.Fprintf(w, "%s rollback %s", plan.Job, plan.Source)
				} else {
					fmt.Fprintf(w, "%s %s", plan.Job, plan.Kind)
				}
			}
			return
		}
		if plan.Result == "running" || !plan.Enabled || plan.Next == 0 || now.Unix() < plan.Next {
			w.WriteHeader(204)
			return
		}
		// Persist before granting the job so a container restart can't repeat it.
		// Don't start a missed upgrade outside the requested maintenance window.
		due := plan.Next
		late := now.Unix()-due >= 60
		if e = plan.schedule(now); e != nil {
			fail(w, e)
			return
		}
		plan.start("auto", now)
		plan.Before = a.runningVersion()
		if late {
			plan.Last, plan.Result = due, "missed"
		}
		if e = a.saveUpdate(r.Context(), plan, "system", "update.check"); e != nil {
			fail(w, e)
			return
		}
		if !late {
			fmt.Fprint(w, plan.Job)
		}
	})
	mux.HandleFunc("POST /release/{id}/{tag}/{revision}/{state}", func(w http.ResponseWriter, r *http.Request) {
		plan, e := a.updatePlan()
		if e != nil {
			fail(w, e)
			return
		}
		tag, rev, state := r.PathValue("tag"), r.PathValue("revision"), r.PathValue("state")
		if plan.Job != r.PathValue("id") || plan.Result != "running" || plan.Verified || !releaseTag.MatchString(tag) || !releaseCommit.MatchString(rev) ||
			(state != "available" && state != "current" && state != "manual") {
			fail(w, denied)
			return
		}
		if plan.Kind == "upgrade" && (plan.Latest != tag || plan.Revision != rev || state != "available") {
			plan.Availability = "changed"
			if e = a.saveUpdate(r.Context(), plan, "system", "update.release"); e != nil {
				fail(w, e)
				return
			}
			fail(w, problem(409, "release_changed", "版本信息已变化，请重新检查更新"))
			return
		}
		raw, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 32<<10))
		if e != nil || !utf8.Valid(raw) {
			fail(w, invalid("更新日志无效"))
			return
		}
		plan.Latest, plan.Revision, plan.Notes = tag, rev, strings.TrimSpace(string(raw))
		plan.Verified, plan.Availability = true, state
		if e = a.saveUpdate(r.Context(), plan, "system", "update.release"); e != nil {
			fail(w, e)
			return
		}
		w.WriteHeader(204)
	})
	mux.HandleFunc("POST /result/{id}/{status}", func(w http.ResponseWriter, r *http.Request) {
		plan, e := a.updatePlan()
		if e != nil {
			fail(w, e)
			return
		}
		if plan.Result != "running" || r.PathValue("id") != plan.Job {
			fail(w, denied)
			return
		}
		switch status := r.PathValue("status"); status {
		case "rolledback":
			if plan.Kind == "check" || !plan.Verified || plan.Availability != "available" {
				fail(w, denied)
				return
			}
			plan.Enabled, plan.Next, plan.Result = false, 0, status
		case "blocked":
			plan.Enabled, plan.Next, plan.Result = false, 0, status
		case "checked":
			if plan.Kind != "check" || !plan.Verified {
				fail(w, denied)
				return
			}
			plan.Result = plan.Availability
		case "current", "updated":
			if plan.Kind == "check" || !plan.Verified || (status == "updated" && plan.Availability != "available") || (status == "current" && plan.Availability != "current") {
				fail(w, denied)
				return
			}
			plan.Result = status
		case "failed":
			plan.Result = status
			if plan.Availability == "changed" {
				plan.Result = "changed"
			}
		default:
			fail(w, denied)
			return
		}
		if e = a.saveUpdate(r.Context(), plan, "system", "update.result"); e != nil {
			fail(w, e)
			return
		}
		a.updateSeen = time.Now()
		w.WriteHeader(204)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.mu.RLock()
		defer a.mu.RUnlock()
		if a.maintaining.Load() {
			fail(w, busy)
			return
		}
		a.updateMu.Lock()
		defer a.updateMu.Unlock()
		mux.ServeHTTP(w, r)
	})
}

func (a *App) startUpdateSocket(ctx context.Context, path string) error {
	a.updateDir = filepath.Join(filepath.Dir(path), "history", digest(a.instance))
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	// The dedicated volume is shared only with the updater, which runs as
	// the checkout owner and may have a different UID from the app.
	if err = os.Chmod(path, 0666); err != nil {
		ln.Close()
		return err
	}
	srv := http.Server{Handler: a.updateWorker(), ReadTimeout: 8 * time.Second, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 5 * time.Second}
	a.workers.Go(func() {
		<-ctx.Done()
		_ = srv.Shutdown(context.Background())
	})
	a.workers.Go(func() {
		if e := srv.Serve(ln); !errors.Is(e, http.ErrServerClosed) {
			report(e)
		}
	})
	return nil
}
