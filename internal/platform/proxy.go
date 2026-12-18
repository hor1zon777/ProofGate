package platform

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"regexp"
	"strings"
)

// Parse once per configuration change. Only the configured header may
// identify a visitor, even if several CDN headers arrive together.
type proxyPolicy struct {
	config   cdnConfig
	networks []netip.Prefix
	header   string
}

var ipHeaderName = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9-]{0,63}$`)

func parseProxy(raw, header string) (proxyPolicy, error) {
	p := proxyPolicy{config: cdnConfig{Enabled: raw != "", Proxy: raw, IPHeader: header}}
	if raw == "" && header == "" {
		return p, nil
	}
	if header != "" && !ipHeaderName.MatchString(header) {
		return p, errors.New("客户端 IP 请求头名称无效")
	}
	p.header = http.CanonicalHeaderKey(header)
	for _, item := range strings.Fields(strings.ReplaceAll(raw, ",", " ")) {
		if addr, err := netip.ParseAddr(item); err == nil && addr.Zone() == "" {
			addr = addr.Unmap()
			p.networks = append(p.networks, netip.PrefixFrom(addr, addr.BitLen()))
			continue
		}
		prefix, err := netip.ParsePrefix(item)
		if err != nil || prefix.Bits() == 0 || prefix != prefix.Masked() || prefix.Addr().Is4In6() {
			return p, errors.New("请填写可信代理 IP 或规范的 CIDR 网段，不能信任全部地址")
		}
		p.networks = append(p.networks, prefix)
	}
	if len(p.networks) == 0 {
		return p, errors.New("请为客户端 IP 请求头指定可信代理 IP 或网段")
	}
	// Only the original single-IP configuration permitted a missing X-Real-IP.
	if p.header == "" && (len(p.networks) > 1 || strings.Contains(raw, "/")) {
		p.header = "X-Real-Ip"
	}
	return p, nil
}

func (p proxyPolicy) trusts(addr netip.Addr) bool {
	for _, network := range p.networks {
		if network.Contains(addr) {
			return true
		}
	}
	return false
}

func forwardedAddr(value string) (netip.Addr, bool) {
	value = strings.TrimSpace(value)
	addr, err := netip.ParseAddr(value)
	if err != nil {
		// Some CDNs include a port, e.g. CloudFront-Viewer-Address.
		endpoint, err := netip.ParseAddrPort(value)
		if err != nil {
			return netip.Addr{}, false
		}
		addr = endpoint.Addr()
	}
	addr = addr.Unmap()
	return addr, addr.Zone() == "" && !addr.IsUnspecified() && !addr.IsMulticast()
}

func (p proxyPolicy) visitor(values []string) (netip.Addr, bool) {
	if p.header != "X-Forwarded-For" {
		if len(values) != 1 {
			return netip.Addr{}, false
		}
		return forwardedAddr(values[0])
	}
	// Repeated XFF fields form one ordered chain. Stop at the first
	// untrusted hop from the right and ignore any prefix it supplied.
	hops := 0
	for i := len(values) - 1; i >= 0; i-- {
		value := values[i]
		for {
			hops++
			if hops > 64 {
				return netip.Addr{}, false
			}
			comma := strings.LastIndexByte(value, ',')
			addr, ok := forwardedAddr(value[comma+1:])
			if !ok || !p.trusts(addr) {
				return addr, ok
			}
			if comma < 0 {
				break
			}
			value = value[:comma]
		}
	}
	return netip.Addr{}, false
}

type forwardedIPKey struct{}

func (p proxyPolicy) headerValues(r *http.Request) []string {
	header := p.header
	if header == "" {
		header = "X-Real-IP"
	}
	return r.Header.Values(header)
}

// Always start at the TCP peer, including when previewing a new policy on
// a request whose context already contains the current policy's visitor IP.
func (p proxyPolicy) inspect(r *http.Request) (string, bool, error) {
	if len(p.networks) == 0 {
		return "", false, nil
	}
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil || !p.trusts(peer.Addr().Unmap()) {
		return "", false, nil
	}
	if !p.config.Enabled {
		// The reverse proxy can still terminate HTTPS.
		return "", true, nil
	}
	values := p.headerValues(r)
	if len(values) == 0 && p.header == "" {
		// Legacy deployments may send only X-Forwarded-Proto.
		return "", true, nil
	}
	ip, ok := p.visitor(values)
	if !ok {
		return "", true, invalid("可信代理未提供有效的客户端 IP 请求头")
	}
	return ip.String(), true, nil
}

func (p proxyPolicy) resolve(r *http.Request) (*http.Request, bool, error) {
	ip, trusted, err := p.inspect(r)
	if ip == "" {
		return r, trusted, err
	}
	return r.WithContext(context.WithValue(r.Context(), forwardedIPKey{}, ip)), trusted, nil
}

func requestHTTPS(r *http.Request, trusted bool) bool {
	if !trusted {
		return r.TLS != nil
	}
	values := r.Header.Values("X-Forwarded-Proto")
	return len(values) == 1 && values[0] == "https"
}
