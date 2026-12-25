package server

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Takamiya-reborn/kodkod/internal/config"
	"github.com/Takamiya-reborn/kodkod/internal/log"
)

// transportCache 传输层缓存, 复用连接池与HTTP/2
var transportCache sync.Map // *config.DomainConfig -> http.RoundTripper

// transportFor 获取指定域名配置的传输层
func transportFor(cfg *config.DomainConfig, resolver ReverseResolver) http.RoundTripper {
	if v, ok := transportCache.Load(cfg); ok {
		return v.(http.RoundTripper)
	}
	t := newCustomTransport(cfg, resolver)
	actual, _ := transportCache.LoadOrStore(cfg, t)
	return actual.(http.RoundTripper)
}

// customTransport 自定义传输层, 支持SNI与IP解析
type customTransport struct {
	cfg      *config.DomainConfig
	resolver ReverseResolver
	inner    *http.Transport
	lastMu   sync.Mutex
	lastAddr net.IP // 最近一次成功拨号的IP, 用于连接期失败记忆
	deadMu   sync.Mutex
	deadUntil map[string]time.Time // 失败IP记忆, 到期前跳过
}

// deadIPPeriod 失败IP的记忆时长
const deadIPPeriod = 3 * time.Minute

// errNotAttempted 候选全被跳过, 未实际连接
var errNotAttempted = errors.New("no candidate attempted")

// newCustomTransport 构造传输层(纯HTTP/1.1: 失败重放语义可靠, 升级请求原生支持)
func newCustomTransport(cfg *config.DomainConfig, resolver ReverseResolver) *customTransport {
	t := &customTransport{
		cfg:       cfg,
		resolver:  resolver,
		deadUntil: make(map[string]time.Time),
	}
	t.inner = &http.Transport{
		Proxy:                 nil,
		DialContext:           t.dialPlain,
		DialTLSContext:        t.dialTLSContext,
		MaxIdleConns:          32,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   6 * time.Second,
		ResponseHeaderTimeout: 5 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
	return t
}

// RoundTrip 实现传输接口, 连接期失败也记死IP防复用黑洞连接
func (t *customTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.inner.RoundTrip(req)
	if err != nil && req.Context().Err() == nil {
		t.lastMu.Lock()
		addr := t.lastAddr
		t.lastMu.Unlock()
		if addr != nil {
			t.markDead(addr)
		}
		t.inner.CloseIdleConnections()
	}
	return resp, err
}

// setLastAddr 记录最近拨号成功的IP
func (t *customTransport) setLastAddr(addr net.IP) {
	t.lastMu.Lock()
	t.lastAddr = addr
	t.lastMu.Unlock()
}

// isDead 该IP是否在失败记忆期内
func (t *customTransport) isDead(addr net.IP) bool {
	t.deadMu.Lock()
	defer t.deadMu.Unlock()
	until, ok := t.deadUntil[addr.String()]
	return ok && time.Now().Before(until)
}

// markDead 记录失败IP
func (t *customTransport) markDead(addr net.IP) {
	t.deadMu.Lock()
	defer t.deadMu.Unlock()
	// 清理过期条目
	for key, until := range t.deadUntil {
		if !time.Now().Before(until) {
			delete(t.deadUntil, key)
		}
	}
	t.deadUntil[addr.String()] = markTime()
}

// markTime 失败记忆到期时刻
func markTime() time.Time {
	return time.Now().Add(deadIPPeriod)
}

// revive 清除失败记忆
func (t *customTransport) revive(addr net.IP) {
	t.deadMu.Lock()
	defer t.deadMu.Unlock()
	delete(t.deadUntil, addr.String())
}

// clearDead 清除候选IP失败记忆
func (t *customTransport) clearDead(addresses []net.IP) {
	t.deadMu.Lock()
	defer t.deadMu.Unlock()
	for _, addr := range addresses {
		delete(t.deadUntil, addr.String())
	}
}

// invalidateResolver 失效测速缓存
func (t *customTransport) invalidateResolver() {
	if inv, ok := t.resolver.(interface{ Invalidate() }); ok {
		inv.Invalidate()
	}
}

// tryCandidates 逐个尝试候选IP, 全跳过返回errNotAttempted
func (t *customTransport) tryCandidates(dial func(net.IP) (net.Conn, error), addresses []net.IP) (net.Conn, error) {
	var lastErr error
	attempted := false
	for _, addr := range addresses {
		if t.isDead(addr) {
			continue
		}
		attempted = true
		conn, dialErr := dial(addr)
		if dialErr != nil {
			lastErr = dialErr
			t.markDead(addr)
			continue
		}
		t.setLastAddr(addr)
		return conn, nil
	}
	if !attempted {
		return nil, errNotAttempted
	}
	return nil, lastErr
}

// raceCandidates 并发竞速候选IP, 首个成功者胜出, 其余关闭; 全死返回errNotAttempted
func (t *customTransport) raceCandidates(dial func(net.IP) (net.Conn, error), addresses []net.IP, maxRace int) (net.Conn, error) {
	alive := make([]net.IP, 0, len(addresses))
	for _, addr := range addresses {
		if !t.isDead(addr) {
			alive = append(alive, addr)
		}
	}
	if len(alive) == 0 {
		return nil, errNotAttempted
	}
	if len(alive) > maxRace {
		alive = alive[:maxRace]
	}
	type result struct {
		conn net.Conn
		addr net.IP
	}
	results := make(chan result, len(alive))
	var wg sync.WaitGroup
	for _, addr := range alive {
		wg.Add(1)
		go func(a net.IP) {
			defer wg.Done()
			conn, err := dial(a)
			if err != nil {
				t.markDead(a)
				return
			}
			results <- result{conn: conn, addr: a}
		}(addr)
	}
	go func() {
		wg.Wait()
		close(results)
	}()
	// 等首个成功者, 秒败候选(如无路由的IPv6)不终结竞速
	var win *result
	for r := range results {
		if r.conn != nil {
			win = &r
			break
		}
	}
	if win == nil {
		return nil, errNotAttempted
	}
	// 迟到的成功者直接关闭
	go func() {
		for r := range results {
			if r.conn != nil {
				r.conn.Close()
			}
		}
	}()
	t.setLastAddr(win.addr)
	t.revive(win.addr)
	return win.conn, nil
}

// dialCandidates 解析并尝试候选IP, 全失败则失效测速缓存; race为true时并发竞速
func (t *customTransport) dialCandidates(host string, port string, portNum int, dial func(net.IP) (net.Conn, error), fallback func() (net.Conn, error), race bool) (net.Conn, error) {
	// .invalid探测域名直接拒绝
	if strings.HasSuffix(strings.ToLower(host), ".invalid") {
		return nil, fmt.Errorf("probe host rejected: %s", host)
	}
	addresses := t.resolver.Resolve(host, portNum)
	try := t.tryCandidates
	if race {
		try = func(d func(net.IP) (net.Conn, error), addrs []net.IP) (net.Conn, error) {
			return t.raceCandidates(d, addrs, 8)
		}
	}
	conn, err := try(dial, addresses)
	if err == nil {
		return conn, nil
	}
	if errors.Is(err, errNotAttempted) && len(addresses) > 0 {
		t.clearDead(addresses)
		conn, err = t.tryCandidates(dial, addresses)
		if err == nil {
			return conn, nil
		}
	}
	if len(addresses) == 0 {
		return fallback()
	}
	t.invalidateResolver()
	// 候选全败/全死: 最后回落系统解析直连, DoH/TCP源给出黑洞边缘时不至于整站不可用
	if fbConn, fbErr := fallback(); fbErr == nil {
		log.Debug("fallback dial via system resolution: %s", host)
		return fbConn, nil
	} else if errors.Is(err, errNotAttempted) {
		return nil, errors.New("all addresses marked failed: " + host + " (system fallback: " + fbErr.Error() + ")")
	}
	return nil, err
}

// dialReal 系统解析兜底直连, 排除loopback防回环
func (t *customTransport) dialReal(network string, host string, port string, wrap func(net.Conn) (net.Conn, error)) (net.Conn, error) {
	if ip := net.ParseIP(host); ip != nil {
		conn, dialErr := net.DialTimeout(network, net.JoinHostPort(host, port), 10*time.Second)
		if dialErr != nil {
			return nil, dialErr
		}
		return t.wrapReal(conn, wrap)
	}
	ips, lookupErr := net.LookupIP(host)
	if lookupErr != nil {
		return nil, lookupErr
	}
	var lastErr error
	for _, ip := range ips {
		if ip.IsLoopback() {
			continue
		}
		conn, dialErr := net.DialTimeout(network, net.JoinHostPort(ip.String(), port), 10*time.Second)
		if dialErr != nil {
			lastErr = dialErr
			continue
		}
		return t.wrapReal(conn, wrap)
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("no usable address for %s", host)
}

// wrapReal 兜底连接TLS包装
func (t *customTransport) wrapReal(conn net.Conn, wrap func(net.Conn) (net.Conn, error)) (net.Conn, error) {
	if wrap == nil {
		return conn, nil
	}
	wrapped, wrapErr := wrap(conn)
	if wrapErr != nil {
		conn.Close()
		return nil, wrapErr
	}
	return wrapped, nil
}

// dialPlain 直连（非TLS方案）
func (t *customTransport) dialPlain(ctx context.Context, network string, address string) (net.Conn, error) {
	host, port, splitErr := net.SplitHostPort(address)
	if splitErr != nil {
		return nil, splitErr
	}
	// 保留请求的目标端口
	portNum := 80
	if p := parsePort(port); p > 0 {
		portNum = p
	}
	return t.dialCandidates(host, port, portNum,
		func(addr net.IP) (net.Conn, error) {
			return net.DialTimeout(network, net.JoinHostPort(addr.String(), port), 10*time.Second)
		},
		func() (net.Conn, error) {
			return t.dialReal(network, host, port, nil)
		}, false)
}

// parsePort 解析端口字符串
func parsePort(port string) int {
	value := 0
	for _, c := range port {
		if c < '0' || c > '9' {
			return -1
		}
		value = value*10 + int(c-'0')
	}
	return value
}

// dialTLSContext TLS 连接（含SNI定制）
func (t *customTransport) dialTLSContext(ctx context.Context, network string, address string) (net.Conn, error) {
	host, port, splitErr := net.SplitHostPort(address)
	if splitErr != nil {
		return nil, splitErr
	}
	portNum := 443
	if p := parsePort(port); p > 0 {
		portNum = p
	}
	sni := t.cfg.GetSniValue(host)
	return t.dialCandidates(host, port, portNum,
		func(addr net.IP) (net.Conn, error) {
			conn, dialErr := net.DialTimeout(network, net.JoinHostPort(addr.String(), port), 10*time.Second)
			if dialErr != nil {
				return nil, dialErr
			}
			// 握手硬限时, 防半死边缘挂死拨号
			conn.SetDeadline(time.Now().Add(6 * time.Second))
			finalSni := config.ApplySniIPAddress(sni, addr)
			tlsConn := tls.Client(conn, &tls.Config{
				ServerName: finalSni,
				NextProtos: []string{"http/1.1"},
				// 关闭内置验证后由verifyPeer手动校验证书链
				InsecureSkipVerify: true,
				VerifyPeerCertificate: func(rawCerts [][]byte, chains [][]*x509.Certificate) error {
					return verifyPeer(rawCerts, host, t.cfg.TLSIgnoreNameMismatch)
				},
			})
			if hsErr := tlsConn.HandshakeContext(ctx); hsErr != nil {
				conn.Close()
				return nil, hsErr
			}
			// 握手完成清deadline, 连接交回连接池
			conn.SetDeadline(time.Time{})
			t.revive(addr)
			return tlsConn, nil
		},
		func() (net.Conn, error) {
			// 兜底必须返回已握手TLS连接; SNI策略与校验方式均与主路径一致:
			// 不发SNI的域名兜底也不发, 校验走verifyPeer手动链校验
			return t.dialReal(network, host, port, func(conn net.Conn) (net.Conn, error) {
				conn.SetDeadline(time.Now().Add(6 * time.Second))
				tlsConfig := &tls.Config{
					NextProtos:           []string{"http/1.1"},
					InsecureSkipVerify:   true,
					VerifyPeerCertificate: func(rawCerts [][]byte, chains [][]*x509.Certificate) error {
						return verifyPeer(rawCerts, host, t.cfg.TLSIgnoreNameMismatch)
					},
				}
				if sni != "" {
					tlsConfig.ServerName = sni
				}
				tlsConn := tls.Client(conn, tlsConfig)
				if hsErr := tlsConn.HandshakeContext(ctx); hsErr != nil {
					return nil, hsErr
				}
				conn.SetDeadline(time.Time{})
				return tlsConn, nil
			})
		}, true)
}

// verifyPeer 手动校验证书链+域名, ignoreMismatch仅放宽域名
func verifyPeer(rawCerts [][]byte, targetHost string, ignoreMismatch bool) error {
	if len(rawCerts) == 0 {
		return nil
	}
	leaf, parseErr := x509.ParseCertificate(rawCerts[0])
	if parseErr != nil {
		return parseErr
	}
	roots, poolErr := x509.SystemCertPool()
	if poolErr != nil {
		return poolErr
	}
	intermediates := x509.NewCertPool()
	for _, der := range rawCerts[1:] {
		if c, perr := x509.ParseCertificate(der); perr == nil {
			intermediates.AddCert(c)
		}
	}
	opts := x509.VerifyOptions{
		Roots:         roots,
		Intermediates: intermediates,
	}
	if !ignoreMismatch {
		opts.DNSName = targetHost
	}
	if _, err := leaf.Verify(opts); err != nil {
		// 仅域名校验失败时按配置忽略
		if _, isHostname := err.(x509.HostnameError); isHostname && ignoreMismatch {
			return nil
		}
		return err
	}
	return nil
}
