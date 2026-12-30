package server

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/Takamiya-reborn/kodkod/internal/config"
	"github.com/Takamiya-reborn/kodkod/internal/dns"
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
	cfg       *config.DomainConfig
	resolver  ReverseResolver
	inner     *http.Transport
	lastMu    sync.Mutex
	lastAddr  net.IP // 最近一次成功拨号的IP, 用于连接期失败记忆
	deadMu    sync.Mutex
	deadUntil map[string]time.Time // 失败IP记忆, 到期前跳过
}

// deadIPPeriod 失败IP的记忆时长
const deadIPPeriod = 3 * time.Minute

// probeTimeout 胜出连接数据通路验证限时, 需小于ResponseHeaderTimeout
const probeTimeout = 4 * time.Second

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
// 半死首枪(握手通但等不到响应头)对幂等请求透明重试一次, 此时连接池已清空, 重试即重新竞速
func (t *customTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.inner.RoundTrip(req)
	if err == nil {
		return resp, nil
	}
	t.onTripError(req)
	if !retriable(req, resp) {
		return resp, err
	}
	// 首次尝试可能已消费请求体, 重放前必须回卷, 否则带body的请求会发出空body
	if req.GetBody != nil {
		body, bodyErr := req.GetBody()
		if bodyErr != nil {
			return resp, err
		}
		req.Body = body
	}
	log.Debug("retry forward after upstream failure: %s %s", req.Method, req.Host)
	return t.inner.RoundTrip(req)
}

// onTripError 失败记死最近拨号IP并清空连接池
func (t *customTransport) onTripError(req *http.Request) {
	if req.Context().Err() != nil {
		return
	}
	t.lastMu.Lock()
	addr := t.lastAddr
	t.lastMu.Unlock()
	if addr != nil {
		t.markDead(addr)
	}
	t.inner.CloseIdleConnections()
}

// retriable 响应未开始且请求幂等可重放时允许重试
func retriable(req *http.Request, resp *http.Response) bool {
	if resp != nil || req.Context().Err() != nil {
		return false
	}
	switch req.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return req.Body == nil || req.GetBody != nil
	default:
		return false
	}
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

// probeWinner 胜出连接的HTTP往返验证, 淘汰握手通数据不通的半死边缘
// 半死边缘握手最快, 纯握手竞速下必然以5秒响应头超时代价胜出, 必须用往返证明数据通路
// HEAD无请求体无响应体, 任意状态码均可证明通路; 完成且无残留缓冲时连接干净可复用
func probeWinner(conn net.Conn, host string) error {
	conn.SetDeadline(newProbeDeadline())
	defer conn.SetDeadline(time.Time{})
	request := "HEAD / HTTP/1.1\r\nHost: " + host + "\r\nUser-Agent: kodkod-probe\r\nConnection: keep-alive\r\n\r\n"
	if _, err := conn.Write([]byte(request)); err != nil {
		return err
	}
	reader := bufio.NewReader(conn)
	resp, err := http.ReadResponse(reader, &http.Request{Method: http.MethodHead})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	// HEAD响应无body, Copy为防御性兜底
	io.Copy(io.Discard, resp.Body)
	if reader.Buffered() > 0 {
		return errors.New("probe response left buffered data")
	}
	// 服务端声明close后连接不可复用, 让位下一个候选
	if resp.Close {
		return errors.New("probe response closed connection")
	}
	return nil
}

// newProbeDeadline 探针截止时刻
func newProbeDeadline() time.Time {
	return time.Now().Add(probeTimeout)
}

// raceDialAll 并发拨号全部候选, 首个成功者胜出, 其余连接关闭
// 黑洞IP只拖慢自己那一路, 整体耗时受限于单次拨号超时而非候选数
func raceDialAll(dial func(net.IP) (net.Conn, error), addresses []net.IP) (net.Conn, net.IP, error) {
	if len(addresses) == 0 {
		return nil, nil, errNotAttempted
	}
	type result struct {
		conn net.Conn
		addr net.IP
		err  error
	}
	results := make(chan result, len(addresses))
	for _, addr := range addresses {
		go func(a net.IP) {
			conn, err := dial(a)
			results <- result{conn: conn, addr: a, err: err}
		}(addr)
	}
	var lastErr error
	for i := 0; i < len(addresses); i++ {
		r := <-results
		if r.err != nil {
			dns.NoteDialFailure(r.addr, r.err)
			lastErr = r.err
			continue
		}
		// 迟到的成功者直接关闭: 逐条计数, channel不close避免range泄漏
		go func(remaining int) {
			for j := 0; j < remaining; j++ {
				if other := <-results; other.conn != nil {
					other.conn.Close()
				}
			}
		}(len(addresses) - i - 1)
		return r.conn, r.addr, nil
	}
	return nil, nil, lastErr
}

// raceCandidates 并发竞速候选IP, 首个成功者胜出, 其余关闭
// 失败记忆内的候选跳过, 全被跳过返回errNotAttempted; 实拨全败返回真实错误
func (t *customTransport) raceCandidates(dial func(net.IP) (net.Conn, error), addresses []net.IP) (net.Conn, error) {
	alive := make([]net.IP, 0, len(addresses))
	for _, addr := range addresses {
		if !t.isDead(addr) {
			alive = append(alive, addr)
		}
	}
	if len(alive) == 0 {
		return nil, errNotAttempted
	}
	conn, winner, err := raceDialAll(dial, alive)
	if err != nil {
		// 全军覆没: 全部记死, 到期前不再撞黑洞
		for _, addr := range alive {
			t.markDead(addr)
		}
		return nil, err
	}
	t.setLastAddr(winner)
	t.revive(winner)
	return conn, nil
}

// dialCandidates 解析并并发竞速候选IP; 全部在失败记忆中时复活重试一次,
// 实拨全败则失效测速缓存并回落系统解析直连, 不做串行重试防黑洞挂死
func (t *customTransport) dialCandidates(host string, port string, portNum int, dial func(net.IP) (net.Conn, error), fallback func() (net.Conn, error)) (net.Conn, error) {
	// .invalid探测域名直接拒绝
	if strings.HasSuffix(strings.ToLower(host), ".invalid") {
		return nil, fmt.Errorf("probe host rejected: %s", host)
	}
	addresses := t.resolver.Resolve(host, portNum)
	conn, err := t.raceCandidates(dial, addresses)
	if err == nil {
		return conn, nil
	}
	if errors.Is(err, errNotAttempted) && len(addresses) > 0 {
		// 全部在失败记忆中: 清除记忆复活重试一次, 仍为并行竞速不串行
		t.clearDead(addresses)
		conn, err = t.raceCandidates(dial, addresses)
		if err == nil {
			return conn, nil
		}
	}
	if len(addresses) == 0 {
		if dns.IPv6Unavailable() {
			// 解析结果被IPv6不可达记忆清空: 该域名仅剩AAAA, 兜底也只会解析出AAAA, 快速失败
			return nil, fmt.Errorf("%w: %s", dns.ErrFamilyUnavailable, host)
		}
		return fallback()
	}
	// 协议族不可达导致的失败不是解析质量问题, 不清测速缓存, 免得殃及全站排序
	if !dns.IPv6Unavailable() {
		t.invalidateResolver()
	}
	// 候选全败/全死: 回落系统解析直连, DoH/TCP源给出黑洞边缘时不至于整站不可用
	if fbConn, fbErr := fallback(); fbErr == nil {
		log.Debug("fallback dial via system resolution: %s", host)
		return fbConn, nil
	}
	log.Debug("fallback dial failed: %s: %v", host, err)
	return nil, err
}

// dialReal 系统解析兜底直连, 排除loopback防回环; 并发竞速防串行撞黑洞挂死
func (t *customTransport) dialReal(network string, host string, port string, wrap func(net.Conn) (net.Conn, error)) (net.Conn, error) {
	dialOne := func(ip net.IP) (net.Conn, error) {
		conn, dialErr := net.DialTimeout(network, net.JoinHostPort(ip.String(), port), 10*time.Second)
		if dialErr != nil {
			return nil, dialErr
		}
		wrapped, wrapErr := t.wrapReal(conn, wrap)
		if wrapErr != nil {
			return nil, wrapErr
		}
		// 兜底连接同样验证数据通路(TLS或80端口明文), 半死边缘不因回落而漏网
		if wrap != nil || parsePort(port) == 80 {
			if probeErr := probeWinner(wrapped, host); probeErr != nil {
				wrapped.Close()
				return nil, probeErr
			}
		}
		return wrapped, nil
	}
	if ip := net.ParseIP(host); ip != nil {
		return dialOne(ip)
	}
	ips, lookupErr := net.LookupIP(host)
	if lookupErr != nil {
		return nil, lookupErr
	}
	addresses := make([]net.IP, 0, len(ips))
	for _, ip := range ips {
		if ip.IsLoopback() {
			continue
		}
		addresses = append(addresses, ip)
		if len(addresses) >= 8 {
			break
		}
	}
	if len(addresses) == 0 {
		return nil, fmt.Errorf("no usable address for %s", host)
	}
	usable := dns.FilterAddresses(addresses)
	if len(usable) == 0 {
		// 系统解析仅剩纯IPv6且IPv6处于不可达记忆期: 快速失败, 不撞无路由拨号
		return nil, fmt.Errorf("%w: %s", dns.ErrFamilyUnavailable, host)
	}
	conn, _, err := raceDialAll(dialOne, usable)
	return conn, err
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
			conn, dialErr := net.DialTimeout(network, net.JoinHostPort(addr.String(), port), 10*time.Second)
			if dialErr != nil {
				return nil, dialErr
			}
			// 80端口胜者同样验证数据通路
			if portNum == 80 {
				if probeErr := probeWinner(conn, host); probeErr != nil {
					conn.Close()
					t.markDead(addr)
					return nil, probeErr
				}
			}
			return conn, nil
		},
		func() (net.Conn, error) {
			return t.dialReal(network, host, port, nil)
		})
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
			// 握手最快≠数据可达, 胜者先完成HEAD往返验证再接管连接
			if probeErr := probeWinner(tlsConn, host); probeErr != nil {
				tlsConn.Close()
				t.markDead(addr)
				return nil, probeErr
			}
			// 握手完成清deadline, 连接交回连接池
			tlsConn.SetDeadline(time.Time{})
			t.revive(addr)
			return tlsConn, nil
		},
		func() (net.Conn, error) {
			// 兜底必须返回已握手TLS连接; SNI策略与校验方式均与主路径一致:
			// 不发SNI的域名兜底也不发, 校验走verifyPeer手动链校验
			return t.dialReal(network, host, port, func(conn net.Conn) (net.Conn, error) {
				conn.SetDeadline(time.Now().Add(6 * time.Second))
				tlsConfig := &tls.Config{
					NextProtos:         []string{"http/1.1"},
					InsecureSkipVerify: true,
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
		})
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
