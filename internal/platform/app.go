package platform

import (
	"context"
	"crypto/hmac"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	_ "time/tzdata"

	"github.com/gofrs/flock"
)

type Config struct {
	Data, Origin, AdminOrigin, Replica, TrustedProxy string
	IPHeader                                         string
	MasterKey                                        string
	Web                                              fs.FS
	Demo                                             bool
}

type App struct {
	Config
	proxy            atomic.Pointer[proxyPolicy]
	accessMu         sync.Mutex // serialize changes to the admin allowlist and IP resolution
	proxyOverride    bool
	mu               sync.RWMutex // protects the active database generation
	maintaining      atomic.Bool
	fileLock         *flock.Flock
	db               *database
	master           []byte
	epoch, instance  string
	limiter          *limiter
	authSlots        chan struct{}
	powSlots         chan struct{}
	jobs             jobState
	updateMu         sync.Mutex
	updateSeen       time.Time
	updateHold       atomic.Bool
	updateDir        string
	maintenanceInfo  maintenanceStatus
	health           healthWindow
	healthState      monitorState
	journalMu        sync.Mutex
	protectionMu     sync.Mutex
	protectionFailed atomic.Bool
	stop             context.CancelFunc
	workers          sync.WaitGroup
}

func Open(cfg Config) (*App, error) {
	var err error
	cfg.Data, err = filepath.Abs(cfg.Data)
	if err != nil {
		return nil, err
	}
	if cfg.AdminOrigin == "" {
		cfg.AdminOrigin = cfg.Origin
	}
	if !validOrigin(cfg.Origin) || !validOrigin(cfg.AdminOrigin) {
		return nil, errors.New("invalid origin (use an HTTPS origin or loopback HTTP without trailing slash)")
	}
	proxy, err := parseProxy(cfg.TrustedProxy, cfg.IPHeader)
	if err != nil {
		return nil, err
	}
	if cfg.Replica != "" {
		cfg.Replica, err = filepath.Abs(cfg.Replica)
		if err != nil {
			return nil, err
		}
		if rel, e := filepath.Rel(cfg.Data, cfg.Replica); e == nil && filepath.IsLocal(rel) {
			return nil, errors.New("replica directory must be outside data directory")
		}
	}
	if _, err = os.Stat(cfg.Data); errors.Is(err, os.ErrNotExist) {
		if err = os.MkdirAll(filepath.Dir(cfg.Data), 0700); err != nil {
			return nil, err
		}
		if err = os.Mkdir(cfg.Data, 0700); err != nil {
			return nil, err
		}
		if err = privateDirectory(cfg.Data); err != nil {
			_ = os.Remove(cfg.Data)
			return nil, err
		}
	}
	for _, d := range []string{filepath.Join(cfg.Data, "backups"), filepath.Join(cfg.Data, "db")} {
		if err = os.MkdirAll(d, 0700); err != nil {
			return nil, err
		}
	}
	a := &App{Config: cfg, limiter: newLimiter(), authSlots: make(chan struct{}, 3), powSlots: make(chan struct{}, 16)}
	a.proxy.Store(&proxy)
	a.fileLock = flock.New(filepath.Join(cfg.Data, ".lock"))
	ok, err := a.fileLock.TryLock()
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("data directory is already in use")
	}
	ready := false
	defer func() {
		if !ready {
			a.Close()
		}
	}()
	if err = a.recoverInterrupted(); err != nil {
		return nil, err
	}
	active, err := os.ReadFile(a.path("ACTIVE"))
	fresh := errors.Is(err, os.ErrNotExist)
	if !fresh && err != nil {
		return nil, err
	}
	if fresh {
		entries, e := os.ReadDir(a.path("db"))
		if e != nil {
			return nil, e
		}
		if len(entries) > 0 {
			return nil, errors.New("ACTIVE missing with existing generations; inspect data directory")
		}
	}
	keyFile := a.path("master.key")
	if cfg.MasterKey != "" {
		keyFile = cfg.MasterKey
	}
	a.master, err = os.ReadFile(keyFile)
	if fresh && cfg.MasterKey == "" && errors.Is(err, os.ErrNotExist) {
		a.master = bytesN(32)
		err = atomicFile(keyFile, a.master)
	}
	if err != nil || len(a.master) != 32 {
		return nil, errors.New("master.key must exist and contain 32 bytes")
	}
	if fresh {
		active = []byte(random(16))
	}
	generation := string(active)
	if !generationRE.MatchString(generation) {
		return nil, errors.New("bad active generation")
	}
	if fresh {
		if err = os.Mkdir(a.path("db", generation), 0700); err != nil {
			return nil, err
		}
	}
	if a.db, err = openDB(a.dbPath(generation), fresh); err != nil {
		return nil, err
	}
	if fresh {
		if _, err = a.db.write.Exec("INSERT INTO meta VALUES('key_check',?)", encode(a.key("database"))); err != nil {
			return nil, err
		}
		if err = atomicFile(a.path("ACTIVE"), active); err != nil {
			return nil, err
		}
	}
	if err = a.loadState(); err != nil {
		return nil, err
	}
	if cfg.Demo {
		if err = a.ensureDemo(); err != nil {
			return nil, err
		}
	}
	ready = true
	return a, nil
}

func (a *App) loadState() error {
	check, e := a.db.meta("key_check")
	if e != nil || !hmac.Equal([]byte(check), []byte(encode(a.key("database")))) {
		return errors.New("database and master.key do not match")
	}
	if a.epoch, e = a.db.meta("epoch"); e != nil || a.epoch == "" {
		return errors.New("missing signing epoch")
	}
	if a.instance, e = a.db.meta("instance"); e != nil || a.instance == "" {
		return errors.New("missing instance")
	}
	return a.initProtection()
}

var generationRE = regexp.MustCompile(`^[\w-]{22}$`)

func (a *App) path(parts ...string) string {
	return filepath.Join(append([]string{a.Data}, parts...)...)
}
func (a *App) dbPath(id string) string { return a.path("db", id, "platform.sqlite") }
func (a *App) generation() string      { return filepath.Base(filepath.Dir(a.db.file)) }

func (a *App) Start() {
	ctx, cancel := context.WithCancel(context.Background())
	a.stop = cancel
	if os.Getenv("PROOFGATE_UPDATES") == "1" {
		a.updateHold.Store(updateHeld())
		report(a.startUpdateSocket(ctx, "/run/proofgate/updates.sock"))
		if a.updateHold.Load() {
			// During the probe only the authenticated progress API may run.
			a.workers.Go(func() {
				ticker := time.NewTicker(200 * time.Millisecond)
				defer ticker.Stop()
				for {
					select {
					case <-ctx.Done():
						return
					case <-ticker.C:
						if !updateHeld() {
							a.updateHold.Store(false)
							a.startWorkers(ctx)
							return
						}
					}
				}
			})
			return
		}
	}
	a.startWorkers(ctx)
}

func (a *App) startWorkers(ctx context.Context) {
	a.workers.Go(func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			a.mu.RLock()
			if !a.maintaining.Load() {
				report(a.evaluate(ctx))
				report(a.checkRollbacks(ctx))
			}
			a.mu.RUnlock()
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	})
	a.workers.Go(func() {
		tick := time.NewTicker(5 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				a.mu.RLock()
				if !a.maintaining.Load() {
					report(a.db.aggregate(ctx))
					report(a.db.refreshReports(ctx, 12))
				}
				a.mu.RUnlock()
			}
		}
	})
	a.workers.Go(func() {
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		for {
			a.mu.RLock()
			if !a.maintaining.Load() {
				a.scheduled(ctx)
				a.cleanup(ctx)
				err := a.maintainProtection(ctx)
				a.protectionFailed.Store(err != nil)
				if ctx.Err() == nil {
					report(err)
				}
			}
			a.mu.RUnlock()
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
	})
}
func (a *App) Close() {
	if a.stop != nil {
		a.stop()
	}
	a.workers.Wait()
	if a.db != nil {
		_ = a.db.close()
	}
	if a.fileLock != nil {
		_ = a.fileLock.Unlock()
	}
}

type handler func(http.ResponseWriter, *http.Request) (any, error)
type adminHandler func(http.ResponseWriter, *http.Request, principal) (any, error)

func (a *App) Handler() http.Handler {
	mux := http.NewServeMux()
	api := func(pattern string, h handler) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			maintenance := func() {
				if pattern == "GET /api/session" {
					jsonResponse(w, 200, object{"maintenance": true})
					return
				}
				fail(w, busy)
			}
			if a.maintaining.Load() {
				maintenance()
				return
			}
			a.mu.RLock()
			defer a.mu.RUnlock()
			if a.maintaining.Load() {
				maintenance()
				return
			}
			limit := int64(32 * 1024)
			if strings.HasPrefix(r.URL.Path, "/api/sites/") {
				limit = 512 << 10
			}
			if r.URL.Path == "/api/backups/import" {
				limit = maxArchive
			}
			r.Body = http.MaxBytesReader(w, r.Body, limit)
			if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/demo/") {
				expect := a.AdminOrigin
				if strings.HasPrefix(r.URL.Path, "/demo/") {
					expect = a.Origin
				}
				if r.Method != "GET" && (r.Header.Get("Origin") != expect || r.Header.Get("X-Pow-Request") != "1") {
					fail(w, denied)
					return
				}
			}
			start := time.Now()
			result, err := h(w, r)
			a.health.track(r.URL.Path, start, err)
			if err != nil {
				fail(w, err)
				return
			}
			if result != nil {
				jsonResponse(w, 200, result)
			}
		})
	}
	admin := func(pattern string, h adminHandler) {
		api(pattern, func(w http.ResponseWriter, r *http.Request) (any, error) {
			p, e := a.auth(r)
			if e != nil {
				return nil, e
			}
			if strings.HasPrefix(r.URL.Path, "/api/backups/") && r.Method == http.MethodPost {
				// Only authenticated backup operators may start longer transfers.
				if p.backup("list") {
					ctrl := http.NewResponseController(w)
					deadline := time.Now().Add(4 * time.Hour)
					_ = ctrl.SetWriteDeadline(deadline)
					if r.URL.Path == "/api/backups/import" && p.backup("import") {
						_ = ctrl.SetReadDeadline(deadline)
					}
				}
			}
			return h(w, r, p)
		})
	}

	api("GET /v1/appearance/{id}", a.publicBrand)
	admin("GET /api/sites/{id}/appearance", a.editBrand)
	admin("POST /api/sites/{id}/appearance", a.editBrand)
	api("POST /v1/challenges", a.challenges)
	api("POST /v1/solutions", a.solutions)
	api("POST /v1/siteverify", a.siteVerify)
	api("POST /v1/feedback", a.feedback)
	api("POST /v1/observations", a.observeClient)
	admin("GET /api/analysis", a.analysis)
	admin("POST /api/reconciliation", a.reconcileCosts)
	admin("GET /api/monitor", a.monitor)
	admin("GET /api/alerts", a.alerts)
	admin("POST /api/alerts/config", a.configureAlerts)
	admin("POST /api/alerts/{id}/ack", a.acknowledge)
	if a.Demo {
		api("POST /demo/challenge", a.demoChallenge)
		api("POST /demo/submit", a.demoSubmit)
	}
	api("POST /api/enroll", a.enroll)
	api("POST /api/register", a.register)
	api("POST /api/login", a.login)
	api("POST /api/passkey/start", a.passkeyStart)
	api("POST /api/passkey/finish/{id}", a.passkeyFinish)
	admin("POST /api/security/passkeys/start", a.keyStart)
	admin("POST /api/security/passkeys/finish/{id}", a.keyFinish)
	admin("GET /api/security", a.security)
	admin("POST /api/security/cdn/preview", a.cdnPreview)
	admin("POST /api/security/cdn", a.saveCDN)
	admin("GET /api/updates", a.updates)
	admin("GET /api/updates/history", a.updateHistory)
	admin("POST /api/updates", a.updates)
	admin("POST /api/updates/proxy", a.setGitHubProxy)
	admin("POST /api/updates/{action}", a.manualUpdate)
	admin("POST /api/security/{action}", a.securityAction)
	api("GET /api/session", a.session)
	api("POST /api/logout", a.logout)
	admin("GET /api/keys", a.keys)
	admin("POST /api/keys", a.rotateInternal)
	admin("GET /api/protection", a.protection)
	admin("POST /api/protection/{action}", a.protectionAction)
	admin("GET /api/users", a.users)
	admin("POST /api/users/invite", a.invite)
	admin("POST /api/users/{id}/toggle", a.toggleUser)
	admin("POST /api/users/{id}/revoke", a.revokeInvite)
	admin("POST /api/password", a.changePassword)
	admin("POST /api/profile", a.updateProfile)
	admin("GET /api/sites", a.sites)
	admin("POST /api/sites", a.createSite)
	admin("POST /api/sites/{id}", a.editSite)
	admin("POST /api/sites/{id}/key", a.rotate)
	admin("GET /api/sites/{id}/history", a.history)
	admin("GET /api/sites/{id}/evaluation", a.evaluation)
	admin("POST /api/sites/{id}/simulate", a.simulate)
	admin("GET /api/sites/{id}/decisions", a.decisions)
	admin("POST /api/sites/{id}/decisions/{flow}/review", a.review)
	admin("GET /api/bans", a.bans)
	admin("POST /api/bans", a.ban)
	admin("POST /api/bans/{id}/remove", a.unban)
	admin("GET /api/dashboard", a.dashboard)
	admin("GET /api/events", a.events)
	admin("GET /api/audit", a.audits)
	admin("GET /api/backups", a.backups)
	admin("POST /api/backups", a.manualBackup)
	admin("POST /api/backups/plan", a.setPlan)
	admin("POST /api/backups/import", a.importBackup)
	admin("POST /api/backups/{id}/{action}", a.backupAction)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if a.maintaining.Load() {
			fail(w, busy)
			return
		}
		a.mu.RLock()
		defer a.mu.RUnlock()
		if a.maintaining.Load() || a.db.read.PingContext(r.Context()) != nil {
			fail(w, busy)
			return
		}
		jsonResponse(w, 200, object{"ok": true})
	})
	mux.HandleFunc("GET /", a.servePage)
	return a.boundary(mux)
}

func (a *App) boundary(next http.Handler) http.Handler {
	pub, _ := url.Parse(a.Origin)
	admin, _ := url.Parse(a.AdminOrigin)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a.updateHold.Load() && (r.Method != http.MethodGet || r.URL.Path != "/api/updates") {
			fail(w, busy)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		w.Header().Set("Cache-Control", "no-store")
		if r.Host != pub.Host && r.Host != admin.Host {
			http.Error(w, "invalid host", 421)
			return
		}
		path := r.URL.Path
		if !a.Demo && strings.HasPrefix(path, "/demo/") {
			http.NotFound(w, r)
			return
		}
		isAdmin := path == "/admin" || strings.HasPrefix(path, "/admin/") || strings.HasPrefix(path, "/api/")
		if (isAdmin && r.Host != admin.Host) || (!isAdmin && r.Host != pub.Host && path != "/" && !strings.HasPrefix(path, "/assets/") && path != "/mark.svg") {
			http.NotFound(w, r)
			return
		}
		host := pub
		if r.Host == admin.Host {
			host = admin
		}
		r, proxied, err := a.proxy.Load().resolve(r)
		if err != nil {
			fail(w, err)
			return
		}
		if host.Scheme == "https" && !requestHTTPS(r, proxied) {
			http.Error(w, "HTTPS required", 400)
			return
		}
		if isAdmin {
			if a.maintaining.Load() && path != "/api/session" {
				fail(w, busy)
				return
			}
			a.mu.RLock()
			s, e := securityConfig(a.db.read)
			a.mu.RUnlock()
			if e != nil {
				fail(w, busy)
				return
			}
			if !s.allows(clientIP(r)) {
				fail(w, denied)
				return
			}
		}
		if host.Scheme == "https" {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000")
		}
		if path != "/frame" {
			w.Header().Set("X-Frame-Options", "DENY")
		}
		next.ServeHTTP(w, r)
	})
}

func (a *App) servePage(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Path
	if p == "/" && (!a.Demo || !strings.HasSuffix(a.Origin, "//"+r.Host)) {
		http.Redirect(w, r, a.AdminOrigin+"/admin", http.StatusFound)
		return
	}
	ancestors := "'none'"
	file := strings.TrimPrefix(p, "/")
	switch p {
	case "/":
		file = "index.html"
	case "/admin", "/admin/":
		file = "admin.html"
	case "/frame":
		if a.maintaining.Load() {
			fail(w, busy)
			return
		}
		a.mu.RLock()
		defer a.mu.RUnlock()
		if a.maintaining.Load() {
			fail(w, busy)
			return
		}
		site, e := loadSite(a.db.read, r.URL.Query().Get("site"))
		if e != nil || !site.Active || site.ID == demoID && !a.Demo {
			http.NotFound(w, r)
			return
		}
		ancestors = strings.Join(site.Origins, " ")
		file = "frame.html"
	case "/pow-kdf.wasm":
		w.Header().Set("Content-Type", "application/wasm")
	// Keep previously published scripts byte-identical for pinned integrity hashes.
	case "/powcaptcha.js", "/sdk/1.4.0/powcaptcha.js", "/sdk/1.4.1/powcaptcha.js":
		w.Header().Set("Access-Control-Allow-Origin", "*")
		if p == "/powcaptcha.js" {
			file = "sdk/1.4.1/powcaptcha.js"
		} else {
			w.Header().Set("Cache-Control", "public,max-age=31536000,immutable")
		}
	case sdkRoute, "/proofgate.js":
		file = "proofgate.js"
		w.Header().Set("Access-Control-Allow-Origin", "*")
		if p == sdkRoute {
			w.Header().Set("Cache-Control", "public,max-age=31536000,immutable")
		}
	case "/mark.svg":
	default:
		if !strings.HasPrefix(p, "/assets/") || !fs.ValidPath(file) {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "public,max-age=31536000,immutable")
	}
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; worker-src 'self'; connect-src 'self'; frame-src 'self'; frame-ancestors "+ancestors+"; base-uri 'none'; form-action 'self'")
	if a.Web == nil {
		http.NotFound(w, r)
		return
	}
	if strings.HasPrefix(p, "/assets/worker-") && strings.HasSuffix(p, ".js") {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self' 'wasm-unsafe-eval'; connect-src 'self'")
	}
	http.ServeFileFS(w, r, a.Web, file)
}

func report(err error) {
	if err != nil {
		log.Printf("platform: %s", redact(err.Error()))
	}
}
