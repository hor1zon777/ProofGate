package platform

import (
	"context"
	"database/sql"
	"errors"
	"net"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"
)

const demoID = "local_demo"

type policy struct {
	Cost         *int              `json:"cost,omitempty"`
	Guard        *rollbackGuard    `json:"guard,omitempty"`
	Algorithm    string            `json:"algorithm,omitempty"`
	MobileBudget int               `json:"mobileBudget,omitempty"`
	MobileDuty   int               `json:"mobileDuty,omitempty"`
	Overrides    map[string]policy `json:"overrides,omitempty"`
	Rules        []rule            `json:"rules,omitempty"`
	Work         int               `json:"work"`
	PerIP        int               `json:"perIp"`
	PerSession   int               `json:"perSession"`
	PerSubject   int               `json:"perSubject"`
	PerMinute    int               `json:"perMinute"`
	PerDay       int               `json:"perDay"`
	Boost        int               `json:"boost"`
	StepUp       int               `json:"stepUp"`
	Rollout      int               `json:"rollout"`
	TTL          int               `json:"ttl"`
	Cooldown     int               `json:"cooldown"`
}

func standard() policy {
	return policy{Algorithm: "pbkdf2", MobileBudget: 4000, MobileDuty: 70, Work: 450, PerIP: 45, PerSession: 15, PerSubject: 10, PerMinute: 900, PerDay: 50000, Boost: 50, StepUp: 85, Rollout: 100, TTL: 120}
}
func (p policy) validate() error {
	if p.Cost != nil && (*p.Cost < 0 || *p.Cost > 30) {
		return invalid("业务成本分应为 0 到 30")
	}
	if p.Guard != nil && !p.Guard.valid(p.Rollout) {
		return invalid("自动回滚需要 1–99% 灰度、5–10000 个样本和有效的百分比阈值")
	}
	if p.Work < 100 || p.Work > 2500 || p.TTL < 30 || p.TTL > 300 || p.Cooldown < 0 || p.Cooldown > 3600 {
		return invalid("计算量、有效期或冷却时间超出范围")
	}
	if p.Boost < 1 || p.Boost >= p.StepUp || p.StepUp > 100 || p.Rollout < 0 || p.Rollout > 100 {
		return invalid("请确保加难阈值小于追加验证阈值，比例范围为 0 至 100")
	}
	for _, n := range []int{p.PerIP, p.PerSession, p.PerSubject, p.PerMinute, p.PerDay} {
		if n < 1 || n > 100000000 {
			return invalid("配额必须为 1 到 100000000 之间的整数")
		}
	}
	if e := p.checkCompute(); e != nil {
		return e
	}
	return p.checkRules()
}

type site struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Origins []string `json:"origins"`
	Actions []string `json:"actions"`
	Active  bool     `json:"active"`
	Secret  string   `json:"-"`
	KeyRev  int      `json:"keyRev"`
	Version int      `json:"version"`
	Policy  policy   `json:"policy"`
	Created int64    `json:"created"`
	Updated int64    `json:"updated"`
}

func (s site) validate() error {
	if n := utf8.RuneCountInString(strings.TrimSpace(s.Name)); n < 1 || n > 48 {
		return invalid("站点名称长度应为 1 至 48 个字符")
	}
	if len(s.Origins) < 1 || len(s.Origins) > 12 {
		return invalid("请配置 1 至 12 个精确来源")
	}
	for _, v := range s.Origins {
		if !validOrigin(v) {
			return invalid("来源需为小写 HTTPS 地址，不带路径和末尾斜杠。本机可使用 HTTP")
		}
	}
	if len(s.Actions) < 1 || len(s.Actions) > 20 {
		return invalid("请配置 1 至 20 个动作")
	}
	for _, v := range s.Actions {
		if !actionRE.MatchString(v) {
			return invalid("动作名以小写字母开头，仅允许小写字母、数字、下划线和连字符，最长 32 位")
		}
	}
	for k := range s.Policy.Overrides {
		if !slices.Contains(s.Actions, k) {
			return invalid("独立策略需要对应的业务动作")
		}
	}
	return s.Policy.validate()
}

type scanner interface{ Scan(...any) error }

const siteColumns = "id,name,origins,actions,active,secret_hash,key_rev,version,policy,created,updated"

func scanSite(row scanner) (site, error) {
	var s site
	var origins, actions, rules string
	err := row.Scan(&s.ID, &s.Name, &origins, &actions, &s.Active, &s.Secret, &s.KeyRev, &s.Version, &rules, &s.Created, &s.Updated)
	if errors.Is(err, sql.ErrNoRows) {
		return s, notFound
	}
	if err != nil {
		return s, err
	}
	if s.Origins, err = jsonValue[[]string](origins); err != nil {
		return s, err
	}
	if s.Actions, err = jsonValue[[]string](actions); err != nil {
		return s, err
	}
	s.Policy, err = jsonValue[policy](rules)
	return s, err
}

type queryer interface{ QueryRow(string, ...any) *sql.Row }

func loadSite(db queryer, id string) (site, error) {
	return scanSite(db.QueryRow("SELECT "+siteColumns+" FROM sites WHERE id=?", id))
}
func addSite(t *sql.Tx, s site, actor string) error {
	if err := s.validate(); err != nil {
		return err
	}
	_, e := t.Exec("INSERT INTO sites("+siteColumns+") VALUES(?,?,?,?,?,?,1,1,?,?,?)", s.ID, s.Name, asJSON(s.Origins), asJSON(s.Actions), s.Active, s.Secret, asJSON(s.Policy), stamp(), stamp())
	if e != nil {
		return e
	}
	if _, e = t.Exec("INSERT INTO policies VALUES(?,1,?,?,?)", s.ID, asJSON(s.Policy), actor, stamp()); e != nil {
		return e
	}
	return audit(t, actor, s.ID, "site.created", s)
}
func (a *App) ensureDemo() error {
	return a.db.tx(context.Background(), func(t *sql.Tx) error { return ensureDemoTx(t, a.Origin) })
}
func ensureDemoTx(t *sql.Tx, origin string) error {
	s, e := loadSite(t, demoID)
	if e == nil {
		if !slices.Equal(s.Origins, []string{origin}) {
			_, e = t.Exec("UPDATE sites SET origins=?,version=version+1,updated=? WHERE id=?", asJSON([]string{origin}), stamp(), demoID)
		}
		return e
	}
	if !errors.Is(e, notFound) {
		return e
	}

	return addSite(t, site{ID: demoID, Name: "本地体验站", Origins: []string{origin}, Actions: []string{"demo"}, Active: true, Policy: standard()}, "system")
}

func (a *App) sites(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
	if p.Role == "backup" {
		return nil, denied
	}
	rows, e := a.db.read.QueryContext(r.Context(), "SELECT "+siteColumns+" FROM sites WHERE (? OR id=?) AND (? OR id<>?) ORDER BY created DESC,id", p.owner(), p.Site, a.Demo, demoID)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []site{}
	for rows.Next() {
		s, e := scanSite(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, s)
	}
	return object{"sites": out, "defaults": standard(), "templates": businessTemplates()}, rows.Err()
}
func (a *App) createSite(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
	if !p.owner() {
		return nil, denied
	}
	var b struct {
		Name             string
		Origins, Actions []string
	}
	if e := decode(r, &b); e != nil {
		return nil, e
	}
	secret := "sk_" + random(32)
	s := site{ID: "pc_" + random(16), Name: strings.TrimSpace(b.Name), Origins: b.Origins, Actions: b.Actions, Active: true, Secret: digest(secret), Policy: standard(), KeyRev: 1, Version: 1}
	e := a.db.tx(r.Context(), func(t *sql.Tx) error { return addSite(t, s, p.Name) })
	return object{"site": s, "secret": secret}, e
}
func (a *App) editSite(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
	id := r.PathValue("id")
	if !p.edit(id) {
		return nil, denied
	}
	var b struct {
		site
		Code string
	}
	if e := decode(r, &b); e != nil {
		return nil, e
	}
	s := b.site
	if id != s.ID {
		return nil, invalid("站点不匹配")
	}
	s.Name = strings.TrimSpace(s.Name)
	if e := s.validate(); e != nil {
		return nil, e
	}
	if e := a.reauth(r.Context(), p, b.Code); e != nil {
		return nil, e
	}
	estimate, err := a.replay(r.Context(), s, 7, "")
	if err != nil {
		return nil, err
	}
	e := a.db.tx(r.Context(), func(t *sql.Tx) error {
		old, e := loadSite(t, id)
		if e != nil {
			return e
		}
		if old.Version != s.Version || old.KeyRev != s.KeyRev {
			return problem(409, "stale", "配置已更新，请刷新后再试")
		}
		if s.Active && old.Secret == "" && s.ID != demoID {
			return invalid("密钥尚未配置，请先轮换密钥再启用站点")
		}
		if id == demoID && (!slices.Equal(old.Origins, s.Origins) || !slices.Equal(old.Actions, s.Actions)) {
			return invalid("体验站来源和动作由服务管理")
		}
		if !p.owner() && (!slices.Equal(s.Origins, old.Origins) || !slices.Equal(s.Actions, old.Actions) || s.Name != old.Name || s.Active != old.Active) {
			return denied
		}
		s.Updated = stamp()
		s.Version++
		s.Created = old.Created
		s.KeyRev = old.KeyRev
		if _, e = t.Exec("UPDATE sites SET name=?,origins=?,actions=?,active=?,version=?,policy=?,updated=? WHERE id=?", s.Name, asJSON(s.Origins), asJSON(s.Actions), s.Active, s.Version, asJSON(s.Policy), s.Updated, id); e != nil {
			return e
		}
		if _, e = t.Exec("INSERT INTO policies VALUES(?,?,?,?,?)", id, s.Version, asJSON(s.Policy), p.Name, stamp()); e != nil {
			return e
		}
		if e = recordLaunch(t, old, s, estimate); e != nil {
			return e
		}
		return audit(t, p.Name, id, "site.updated", object{"before": old, "after": s})
	})
	return s, e
}
func (a *App) rotate(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
	id := r.PathValue("id")
	if !p.keys(id) || id == demoID {
		return nil, denied
	}
	var b struct {
		Code   string
		Revoke bool
	}
	if e := decode(r, &b); e != nil {
		return nil, e
	}
	if e := a.reauth(r.Context(), p, b.Code); e != nil {
		return nil, e
	}
	secret := "sk_" + random(32)
	hash := digest(secret)
	action := "key.rotated"
	if b.Revoke {
		secret = ""
		hash = ""
		action = "key.revoked"
	}
	e := a.db.tx(r.Context(), func(t *sql.Tx) error {
		var rev int
		if e := t.QueryRow("UPDATE sites SET secret_hash=?,active=CASE WHEN ? THEN 0 ELSE active END,key_rev=key_rev+1,updated=? WHERE id=? RETURNING key_rev", hash, b.Revoke, stamp(), id).Scan(&rev); e != nil {
			return notFound
		}
		return audit(t, p.Name, id, action, rev)
	})
	return object{"secret": secret}, e
}
func (a *App) history(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
	id := r.PathValue("id")
	if !p.can(id) {
		return nil, denied
	}
	rows, e := a.db.read.Query("SELECT version,policy,actor,at FROM policies WHERE site=? ORDER BY version DESC LIMIT 100", id)
	if e != nil {
		return nil, e
	}
	return rowJSON(rows)
}
func (a *App) subject(site, kind, value string) string {
	return encode(keyed(a.key("rate"), site+"\x00"+kind+"\x00"+value))
}
func (a *App) bans(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
	site := r.URL.Query().Get("site")
	if !p.can(site) {
		return nil, denied
	}
	rows, e := a.db.read.Query("SELECT id,site,kind,substr(subject,1,10) AS subject,until_at,note,created FROM bans WHERE site=? AND until_at>? ORDER BY created DESC LIMIT 300", site, stamp())
	if e != nil {
		return nil, e
	}
	return rowJSON(rows)
}
func (a *App) ban(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
	var b struct {
		Site, Kind, Value, Note string
		Minutes                 int
	}
	if e := decode(r, &b); e != nil {
		return nil, e
	}
	if !p.edit(b.Site) {
		return nil, denied
	}
	if b.Minutes < 1 || b.Minutes > 525600 || len(b.Note) > 240 {
		return nil, invalid("请检查封禁时长和备注")
	}
	switch b.Kind {
	case "ip":
		ip := net.ParseIP(b.Value)
		if ip == nil {
			return nil, invalid("IP 地址无效")
		}
		b.Value = ip.String()
	case "subject", "session":
		if !opRE.MatchString(b.Value) {
			return nil, invalid("请输入接入端使用的匿名标识")
		}
	default:
		return nil, invalid("类型无效")
	}
	sub := a.subject(b.Site, b.Kind, b.Value)
	e := a.db.tx(r.Context(), func(t *sql.Tx) error {
		if _, e := loadSite(t, b.Site); e != nil {
			return e
		}
		_, e := t.Exec(`INSERT INTO bans VALUES(?,?,?,?,?,?,?) ON CONFLICT(site,kind,subject) DO UPDATE SET until_at=excluded.until_at,note=excluded.note`, random(16), b.Site, b.Kind, sub, stamp()+int64(b.Minutes)*60, b.Note, stamp())
		if e != nil {
			return e
		}
		return audit(t, p.Name, b.Site, "ban.add", object{"type": b.Kind, "minutes": b.Minutes, "tag": sub[:10]})
	})
	return object{"success": true}, e
}
func (a *App) unban(w http.ResponseWriter, r *http.Request, p principal) (any, error) {
	e := a.db.tx(r.Context(), func(t *sql.Tx) error {
		var site, tag string
		if err := t.QueryRow("SELECT site,subject FROM bans WHERE id=?", r.PathValue("id")).Scan(&site, &tag); err != nil {
			return notFound
		}
		if !p.edit(site) {
			return denied
		}
		if _, err := t.Exec("DELETE FROM bans WHERE id=?", r.PathValue("id")); err != nil {
			return err
		}
		return audit(t, p.Name, site, "ban.removed", tag[:10])
	})
	return object{"success": true}, e
}
