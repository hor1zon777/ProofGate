package platform

import (
	"database/sql"
	"errors"
	"net"
	"net/http"
	"strings"
)

type cdnConfig struct {
	Enabled  bool   `json:"enabled"`
	Proxy    string `json:"proxy"`
	IPHeader string `json:"ipHeader"`
}

type ipPreview struct {
	Peer      string `json:"peer"`
	Active    string `json:"active,omitempty"`
	Forwarded string `json:"forwarded"`
	Effective string `json:"effective"`
	Trusted   bool   `json:"trusted"`
	Problem   string `json:"problem,omitempty"`
}

func (a *App) previewIP(r *http.Request, policy *proxyPolicy, security securityPolicy) ipPreview {
	peer, _, _ := net.SplitHostPort(r.RemoteAddr)
	ip, trusted, err := policy.inspect(r)
	v := ipPreview{Peer: peer, Effective: peer, Trusted: trusted}
	// Only expose parsed addresses. A custom header can contain sensitive
	// non-IP data and its raw value must never appear in the response.
	if addr, ok := policy.visitor(policy.headerValues(r)); ok {
		v.Forwarded = addr.String()
	}
	if ip != "" {
		v.Effective = ip
	}
	switch {
	case err != nil:
		v.Problem = "当前代理未提供有效的客户端 IP，请检查请求头名称和代理配置。"
	case strings.HasPrefix(a.AdminOrigin, "https:") && !requestHTTPS(r, trusted):
		v.Problem = "当前连接将无法通过 HTTPS 检查，请核对可信代理和 X-Forwarded-Proto。"
	case !security.allows(v.Effective):
		v.Problem = "识别出的 IP " + v.Effective + " 不在管理端允许的网段内。"
	}
	return v
}

func (a *App) cdnStatus(r *http.Request, s securityPolicy) object {
	policy := a.proxy.Load()
	return object{"config": policy.config, "current": a.previewIP(r, policy, s), "override": a.proxyOverride}
}

func (a *App) proposedCDN(c cdnConfig) (proxyPolicy, error) {
	current := a.proxy.Load()
	if c == current.config {
		return *current, nil
	}
	if !c.Enabled {
		// Disabling IP forwarding must not change which peers are trusted
		// for HTTPS, even if the form also contains unsaved edits.
		policy := *current
		policy.config.Enabled = false
		return policy, nil
	}
	c.Proxy, c.IPHeader = strings.TrimSpace(c.Proxy), strings.TrimSpace(c.IPHeader)
	if c.Proxy == "" || len(c.Proxy) > 16384 {
		return proxyPolicy{}, errors.New("请填写可信代理 IP 或 CIDR 网段，最多 16384 字节")
	}
	if c.IPHeader == "" {
		c.IPHeader = "X-Real-IP"
	}
	return parseProxy(c.Proxy, c.IPHeader)
}

func (a *App) cdnPreview(_ http.ResponseWriter, r *http.Request, p principal) (any, error) {
	if !p.owner() {
		return nil, denied
	}
	var config cdnConfig
	if err := decode(r, &config); err != nil {
		return nil, err
	}
	policy, err := a.proposedCDN(config)
	if err != nil {
		return ipPreview{Problem: err.Error()}, nil
	}
	s, err := securityConfig(a.db.read)
	if err != nil {
		return nil, err
	}
	check := a.previewIP(r, &policy, s)
	check.Active = clientIP(r)
	return check, nil
}

func (a *App) saveCDN(_ http.ResponseWriter, r *http.Request, p principal) (any, error) {
	if !p.owner() {
		return nil, denied
	}
	var b struct {
		Config *cdnConfig
		Code   string
	}
	if err := decode(r, &b); err != nil {
		return nil, err
	}
	if b.Config == nil {
		return nil, invalid("请提供 CDN 与真实 IP 设置")
	}
	a.accessMu.Lock()
	defer a.accessMu.Unlock()
	policy, err := a.proposedCDN(*b.Config)
	if err != nil {
		return nil, invalid(err.Error())
	}
	s, err := securityConfig(a.db.read)
	if err != nil {
		return nil, err
	}
	before := a.proxy.Load()
	if a.previewIP(r, before, s).Problem != "" {
		return nil, denied
	}
	if check := a.previewIP(r, &policy, s); check.Problem != "" {
		return nil, invalid(check.Problem)
	}
	if err = a.reauth(r.Context(), p, b.Code); err != nil {
		return nil, err
	}
	change := object{"before": before.config, "after": policy.config}
	err = a.approved(r.Context(), p, "cdn", change, func(t *sql.Tx) error {
		var v endpoints
		var raw string
		err := t.QueryRow("SELECT value FROM meta WHERE name='deployment'").Scan(&raw)
		if errors.Is(err, sql.ErrNoRows) {
			v.Origin, v.AdminOrigin = a.Origin, a.AdminOrigin
		} else if err != nil {
			return err
		} else if v, err = jsonValue[endpoints](raw); err != nil {
			return err
		}
		v.Proxy, v.IPHeader, v.IPDisabled = policy.config.Proxy, policy.config.IPHeader, !policy.config.Enabled
		if _, err = t.Exec("INSERT OR REPLACE INTO meta(name,value) VALUES('deployment',?)", asJSON(v)); err != nil {
			return err
		}
		return a.audit(t, p.Name, "", "security.cdn", change)
	})
	if err != nil {
		return nil, err
	}
	// Publish only after both settings and audit have committed.
	a.proxy.Store(&policy)
	return a.cdnStatus(r, s), nil
}
