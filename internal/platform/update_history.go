package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gofrs/flock"
)

var updateID = regexp.MustCompile(`^[a-zA-Z0-9_-]{16}$`)

type updateRecord struct {
	ID       string        `json:"id"`
	Kind     string        `json:"kind"`
	Mode     string        `json:"mode,omitempty"`
	Before   string        `json:"before"`
	Target   string        `json:"target"`
	After    string        `json:"after"`
	Started  int64         `json:"started"`
	Finished int64         `json:"finished"`
	Snapshot int64         `json:"snapshot,omitempty"`
	Result   string        `json:"result"`
	Revision string        `json:"revision,omitempty"`
	Events   []updateEvent `json:"events"`
}

func (a *App) runningVersion() string {
	if a.Web == nil {
		return ""
	}
	raw, _ := fs.ReadFile(a.Web, "version.txt")
	return strings.TrimSpace(string(raw))
}

// One file per operation in the persistent control volume. Database restores,
// container replacement and new version checks cannot erase previous runs.
func (a *App) archiveUpdate(p updatePlan) error {
	if a.updateDir == "" || !updateID.MatchString(p.Job) || (p.Kind != "upgrade" && p.Kind != "rollback" && !(p.Kind == "auto" && p.Availability == "available")) {
		return nil
	}
	r := updateRecord{ID: p.Job, Kind: p.Kind, Before: p.Before, After: a.runningVersion(), Target: p.Latest, Started: p.Last, Finished: stamp(), Result: p.Result, Revision: p.Revision, Events: updateEvents(p.Job)}
	if p.Kind == "rollback" {
		r.Target = p.RollbackTo
		r.Mode = p.Mode
		r.Revision = ""
	}
	if p.Result == "blocked" {
		r.After = ""
	}
	for _, event := range r.Events {
		if event.Code == "backup" {
			r.Snapshot = event.At
		}
	}
	if err := os.MkdirAll(a.updateDir, 0700); err != nil {
		return err
	}
	name := fmt.Sprintf("%012d-%s.json", p.Last, p.Job)
	return atomicFile(filepath.Join(a.updateDir, name), []byte(asJSON(r)))
}

func (a *App) previousUpdate() *updateRecord {
	if a.updateDir == "" || os.Getenv("PROOFGATE_EVENTS") == "" {
		return nil
	}
	b, err := os.ReadFile(filepath.Join(os.Getenv("PROOFGATE_EVENTS"), "previous"))
	if err != nil {
		return nil
	}
	id := strings.TrimSpace(string(b))
	if !updateID.MatchString(id) {
		return nil
	}
	names, _ := filepath.Glob(filepath.Join(a.updateDir, "*-"+id+".json"))
	if len(names) != 1 {
		return nil
	}
	b, err = os.ReadFile(names[0])
	var r updateRecord
	if err != nil || json.Unmarshal(b, &r) != nil || r.ID != id || r.Result != "updated" || r.Snapshot <= 0 || r.After != a.runningVersion() || !releaseTag.MatchString(r.Before) {
		return nil
	}
	r.Events = nil
	return &r
}

func (a *App) updateHistory(_ http.ResponseWriter, r *http.Request, p principal) (any, error) {
	if !p.owner() {
		return nil, denied
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	page = max(page, 1)
	items := []updateRecord{}
	var names []string
	if a.updateDir != "" {
		files, err := os.ReadDir(a.updateDir)
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		for _, f := range files {
			if f.Type().IsRegular() && strings.HasSuffix(f.Name(), ".json") {
				names = append(names, f.Name())
			}
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	const size = 10
	page = min(page, max(1, (len(names)+size-1)/size))
	for _, name := range names[(page-1)*size : min(page*size, len(names))] {
		b, e := os.ReadFile(filepath.Join(a.updateDir, name))
		if e != nil {
			return nil, e
		}
		var record updateRecord
		if e = json.Unmarshal(b, &record); e != nil {
			return nil, e
		}
		items = append(items, record)
	}
	return object{"page": page, "total": len(names), "items": items}, nil
}

func (a *App) queueRollback(r *http.Request, p principal, plan updatePlan, id, mode, code string) (any, error) {
	if mode == "" {
		mode = "snapshot"
	} // Existing clients only support snapshot restores.
	if mode != "snapshot" && mode != "program" {
		return nil, invalid("请选择有效的回滚方式")
	}
	prev := a.previousUpdate()
	if prev == nil || prev.ID != id {
		return nil, invalid("回滚点已变化或不可用，请刷新页面")
	}
	if err := a.reauth(r.Context(), p, code); err != nil {
		return nil, err
	}
	plan.start("rollback", time.Now())
	plan.Mode = mode
	plan.Result, plan.Before, plan.Source, plan.RollbackTo = "queued", prev.After, prev.ID, prev.Before
	plan.Verified, plan.Availability, plan.Enabled, plan.Next = true, "available", false, 0
	target := object{"operation": "docker.rollback", "id": id, "version": prev.Before, "mode": mode}
	if mode == "snapshot" {
		target["snapshot"] = prev.Snapshot
	}
	err := a.approved(r.Context(), p, "update.rollback", target, func(tx *sql.Tx) error {
		return a.persistUpdate(tx, plan, p.Name, "update.rollback")
	})
	if err != nil {
		return nil, err
	}
	return a.updateStatus(plan, true), nil
}

// Run only in the previous image against the extracted backup with both
// services stopped. Never open the newer database for writing with old code.
func PrepareVersionRollback(data, job string) error {
	if !updateID.MatchString(job) {
		return invalid("回滚编号无效")
	}
	stage := filepath.Join(filepath.Dir(data), "trial-"+job, "data")
	lock := flock.New(filepath.Join(data, ".lock"))
	ok, err := lock.TryLock()
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("回滚前必须停止运行中的实例")
	}
	defer lock.Unlock()
	readGen := func(dir string) (string, error) {
		b, e := os.ReadFile(filepath.Join(dir, "ACTIVE"))
		if e != nil || !generationRE.Match(b) {
			return "", badArchive
		}
		return string(b), nil
	}
	live, e := readGen(data)
	if e != nil {
		return e
	}
	saved, e := readGen(stage)
	if e != nil {
		return e
	}
	master, e := os.ReadFile(filepath.Join(data, "master.key"))
	if e != nil || len(master) != 32 {
		return badArchive
	}
	a := &App{Config: Config{Data: data}, master: master}
	dest := filepath.Join(stage, "db", saved)
	candidate, e := openDB(filepath.Join(dest, "platform.sqlite"), false)
	if e != nil {
		return e
	}
	defer func() {
		if candidate != nil {
			_ = candidate.close()
		}
	}()
	prior, e := candidate.meta("instance")
	if e != nil {
		return e
	}
	a.db = candidate
	origin, e := a.updatePlan()
	if e != nil || origin.Result != "running" || !origin.Verified || !updateID.MatchString(origin.Job) {
		return badArchive
	}
	liveDB, e := sql.Open("sqlite", dbURL(a.dbPath(live), true))
	if e != nil {
		return e
	}
	var instance string
	e = liveDB.QueryRow("SELECT value FROM meta WHERE name='instance'").Scan(&instance)
	_ = liveDB.Close()
	if e != nil || instance != prior {
		return badArchive
	}
	if e = prepareCandidate(candidate, a.dbPath(live)); e != nil {
		return e
	}
	if e = a.loadState(); e != nil {
		return e
	}
	plan, e := a.updatePlan()
	if e != nil || plan.Job != job || plan.Source != origin.Job || plan.Kind != "rollback" || (plan.Mode != "" && plan.Mode != "snapshot") || plan.Result != "running" || plan.RollbackTo != origin.Before || !plan.Verified {
		return errors.New("回滚任务或实例不匹配")
	}
	if e = verifyCandidate(candidate, a); e != nil {
		return e
	}
	if e = a.verifyAudit(context.Background()); e != nil {
		return e
	}
	if e = candidate.close(); e != nil {
		return e
	}
	candidate = nil
	next := random(16)
	if err := os.Rename(dest, filepath.Dir(a.dbPath(next))); err != nil {
		return err
	}
	syncDir(a.path("db"))
	// The updater has a complete offline copy of the live directory for recovery.
	return atomicFile(a.path("ACTIVE"), []byte(next))
}
