package platform

import (
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Only an endpoint is configurable. The repository is fixed by the checkout
// and the updater always obtains the release object ID from GitHub.
type githubProxy struct {
	Mode string `json:"mode"`
	URL  string `json:"url"`
}

var proxyHostLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
var proxyPath = regexp.MustCompile(`^(/[A-Za-z0-9_-][A-Za-z0-9._-]*)*$`)

func (g *githubProxy) validate() error {
	bad := invalid("请填写有效的代理地址，不能包含账号、密码、查询参数或片段")
	if len(g.URL) > 384 || strings.ContainsAny(g.URL, "?#%\\") {
		return bad
	}
	u, err := url.Parse(g.URL)
	if err != nil || u.User != nil || u.Hostname() == "" || len(u.Hostname()) > 253 || strings.HasSuffix(u.Host, ":") {
		return bad
	}
	host := strings.ToLower(u.Hostname())
	addr, ipErr := netip.ParseAddr(host)
	if ipErr != nil {
		for _, part := range strings.Split(host, ".") {
			if !proxyHostLabel.MatchString(part) {
				return bad
			}
		}
	} else if addr.Is6() {
		host = "[" + host + "]"
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 || strconv.Itoa(int(n)) != port {
			return bad
		}
		host += ":" + port
	}
	if !strings.EqualFold(host, u.Host) {
		return bad
	}
	path := strings.TrimSuffix(u.Path, "/")
	switch g.Mode {
	case "forward":
		if (u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "socks5h") || path != "" {
			return invalid("正向代理仅支持 HTTP、HTTPS 或 SOCKS5H，不能包含路径")
		}
	case "prefix":
		if u.Scheme != "https" || !proxyPath.MatchString(path) {
			return invalid("请填写 HTTPS 加速前缀，不要附加 GitHub 仓库地址")
		}
	default:
		return invalid("请选择 GitHub 加速方式")
	}
	g.URL = u.Scheme + "://" + host + path
	return nil
}

func (a *App) setGitHubProxy(_ http.ResponseWriter, r *http.Request, p principal) (any, error) {
	if !p.owner() {
		return nil, denied
	}
	var b struct {
		Enabled *bool
		Code    string
		githubProxy
	}
	if err := decode(r, &b); err != nil {
		return nil, err
	}
	if b.Enabled == nil {
		return nil, invalid("请选择是否使用 GitHub 加速代理")
	}
	var next *githubProxy
	if *b.Enabled {
		next = &b.githubProxy
		if err := next.validate(); err != nil {
			return nil, err
		}
	}
	a.updateMu.Lock()
	defer a.updateMu.Unlock()
	plan, err := a.updatePlan()
	if err != nil {
		return nil, err
	}
	if plan.Result == "queued" || plan.Result == "running" || plan.Result == "blocked" {
		return nil, problem(409, "task_running", "请等待更新任务结束或完成恢复后再修改代理")
	}
	if err = a.reauth(r.Context(), p, b.Code); err != nil {
		return nil, err
	}
	plan.GitHubProxy = next
	// Do not authorize an upgrade from a check made on another route.
	if plan.Kind == "check" {
		plan.Result, plan.Availability, plan.Verified = "", "", false
		plan.Latest, plan.Revision, plan.Notes = "", "", ""
		plan.Job, plan.Kind, plan.Last = "", "", 0
	}
	if err = a.saveUpdate(r.Context(), plan, p.Name, "update.proxy"); err != nil {
		return nil, err
	}
	return a.updateStatus(plan, time.Since(a.updateSeen) < time.Minute), nil
}

// The private socket returns one bounded line only for the active fetch.
// Keep the existing poll protocol compatible with installed worker images.
func (a *App) workerGitHubProxy(w http.ResponseWriter, r *http.Request) {
	plan, err := a.updatePlan()
	if err != nil {
		fail(w, err)
		return
	}
	if plan.Job != r.PathValue("id") || plan.Result != "running" || plan.Verified ||
		(plan.Kind != "check" && plan.Kind != "upgrade" && plan.Kind != "auto") {
		fail(w, denied)
		return
	}
	if g := plan.GitHubProxy; g != nil {
		if err := g.validate(); err != nil {
			fail(w, err)
			return
		}
		fmt.Fprintf(w, "%s %s", g.Mode, g.URL)
		return
	}
	fmt.Fprint(w, "direct")
}
