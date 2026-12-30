package server

import (
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Takamiya-reborn/kodkod/internal/cert"
	"github.com/Takamiya-reborn/kodkod/internal/config"
	"github.com/Takamiya-reborn/kodkod/internal/dns"
	"github.com/Takamiya-reborn/kodkod/internal/log"
	"github.com/Takamiya-reborn/kodkod/internal/stats"
)

const (
	// connectEstablished CONNECT隧道建立应答
	connectEstablished = "HTTP/1.1 200 Connection Established\r\n\r\n"
	// connectBadGateway 上游拨号失败应答
	connectBadGateway = "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"
)

// ServeHTTP 代理入口: CONNECT走隧道/MITM, 其余转发
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// 本机CRL下载, 握手前吊销校验用
	if r.URL.Path == cert.CRLPath && isLocalHost(r.Host) {
		writeCRL(w, s.certs)
		return
	}
	if r.Method == "CONNECT" {
		s.handleConnect(w, r)
		return
	}
	if r.URL.IsAbs() {
		entry, ok := s.cfg.TryGetDomainConfig(hostname(r.Host))
		if !ok {
			// 未配置域名按默认规则转发
			s.forward(w, r, defaultForwardConfig)
			return
		}
		s.forward(w, r, entry.Config)
		return
	}
	if r.URL.Path == "/flowStatistics" {
		writeStats(w)
		return
	}
	if r.URL.Path == "/" {
		writePac(w, s.cfg.GetDomainPatterns(), s.cfg.HTTPProxyPort)
		return
	}
	http.NotFound(w, r)
}

// handleConnect 隧道: 配置域名MITM, 其余直连
func (s *Server) handleConnect(w http.ResponseWriter, r *http.Request) {
	hijacker, ok := w.(http.Hijacker)
	if ok != true {
		http.Error(w, "hijack unavailable", 500)
		return
	}
	conn, rw, err := hijacker.Hijack()
	if err != nil {
		return
	}

	host := r.URL.Host
	if entry, matched := s.cfg.TryGetDomainConfig(hostname(host)); matched && entry.Config.Tunnel {
		// Tunnel域名直连隧道: 多源解析竞速拨号, TLS原样透传(客户端自带CA包不信任本机证书库)
		s.tunnelResolved(conn, host)
		return
	}
	if !s.cfg.IsMatch(hostname(host)) {
		// 先拨号再应答, 失败回502
		s.directTunnel(conn, host)
		return
	}
	rw.WriteString(connectEstablished)
	rw.Flush()
	s.mitm(conn)
}

// directTunnel 直连隧道
func (s *Server) directTunnel(conn net.Conn, host string) {
	upstream, err := raceDial(host)
	if err != nil {
		conn.Write([]byte(connectBadGateway))
		conn.Close()
		return
	}
	s.pumpTunnel(conn, upstream)
}

// tunnelResolved Tunnel域名直连隧道: 多源解析竞速拨号, TLS原样透传
func (s *Server) tunnelResolved(conn net.Conn, host string) {
	upstream, err := raceDialResolved(host, s.resolver)
	if err != nil {
		// 拨号失败回502并断开, 不透传
		conn.Write([]byte(connectBadGateway))
		conn.Close()
		return
	}
	s.pumpTunnel(conn, upstream)
}

// pumpTunnel 隧道双向泵: 拨号成功后先应答客户端, 再双向转发
func (s *Server) pumpTunnel(conn net.Conn, upstream net.Conn) {
	conn.Write([]byte(connectEstablished))
	go io.Copy(flowWriter{Writer: upstream, tracker: s.stats, flowType: stats.Write}, conn)
	io.Copy(flowWriter{Writer: conn, tracker: s.stats, flowType: stats.Read}, upstream)
	conn.Close()
	upstream.Close()
}

// raceDial 竞速直连: 串行拨号会被黑洞IP挂死(逐个SYN重试),
// 并行试系统解析出的候选, 首个成功者胜出
func raceDial(host string) (net.Conn, error) {
	hostName, port, err := net.SplitHostPort(host)
	if err != nil {
		return nil, err
	}
	addresses := []net.IP{}
	if ip := net.ParseIP(hostName); ip != nil {
		addresses = append(addresses, ip)
	} else {
		ips, lookupErr := net.LookupIP(hostName)
		if lookupErr != nil {
			return nil, lookupErr
		}
		seen := make(map[string]bool)
		for _, ip := range ips {
			if ip.IsLoopback() || seen[ip.String()] {
				continue
			}
			seen[ip.String()] = true
			addresses = append(addresses, ip)
			if len(addresses) >= 8 {
				break
			}
		}
	}
	usable := dns.FilterAddresses(addresses)
	if len(usable) == 0 {
		// 系统解析仅剩纯IPv6且IPv6处于不可达记忆期: 快速失败, 不撞无路由拨号
		return nil, fmt.Errorf("%w: %s", dns.ErrFamilyUnavailable, host)
	}
	return raceDialIPs(usable, port)
}

// raceDialResolved Tunnel域名多源解析竞速拨号: 解析器候选IP并行竞速,
// 空候选时回退系统解析, hosts污染/边缘黑洞下仍可达
func raceDialResolved(host string, resolver ReverseResolver) (net.Conn, error) {
	hostName, port, err := net.SplitHostPort(host)
	if err != nil {
		return nil, err
	}
	if resolver != nil {
		if portNum, convErr := strconv.Atoi(port); convErr == nil {
			if addresses := resolver.Resolve(hostName, portNum); len(addresses) > 0 {
				return raceDialIPs(addresses, port)
			}
		}
	}
	return raceDial(host)
}

// raceDialIPs 候选IP并行竞速拨号, 首个成功者胜出
func raceDialIPs(addresses []net.IP, port string) (net.Conn, error) {
	type result struct {
		conn net.Conn
		addr net.IP
		err  error
	}
	results := make(chan result, len(addresses))
	for _, addr := range addresses {
		go func(a net.IP) {
			conn, dialErr := net.DialTimeout("tcp", net.JoinHostPort(a.String(), port), 5*time.Second)
			results <- result{conn: conn, addr: a, err: dialErr}
		}(addr)
	}
	var firstErr error
	for i := range addresses {
		r := <-results
		if r.err != nil {
			dns.NoteDialFailure(r.addr, r.err)
			if firstErr == nil {
				firstErr = r.err
			}
			continue
		}
		// 迟到的成功者直接关闭: 逐条计数, channel不close避免range泄漏
		remaining := len(addresses) - i - 1
		go func() {
			for j := 0; j < remaining; j++ {
				if other := <-results; other.conn != nil {
					other.conn.Close()
				}
			}
		}()
		return r.conn, nil
	}
	return nil, firstErr
}

// mitm 中间人, TLS握手后转反向代理
func (s *Server) mitm(conn net.Conn) {
	tlsConn := tls.Server(flowConn{
		Conn:      conn,
		tracker:   s.stats,
		readType:  stats.Write,
		writeType: stats.Read,
	}, tlsConfigWithCert(s.certs))
	if err := tlsConn.Handshake(); err != nil {
		// EOF多为客户端预连接后弃用, 属噪音
		if errors.Is(err, io.EOF) || strings.Contains(err.Error(), "closed") {
			log.Debug("mitm handshake closed by client: %v", err)
		} else {
			log.Warn("mitm handshake failed: %v", err)
		}
		conn.Close()
		return
	}
	// HTTP处理器, tracker为nil避免TLS层重复计数
	server := &http.Server{ErrorLog: httpErrorLogger, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.forwardTLS(w, r)
	})}
	server.Serve(&singleConnListener{conn: tlsConn})
}

// tlsConfigWithCert 按SNI现场颁发证书
func tlsConfigWithCert(certs *cert.Service) *tls.Config {
	return &tls.Config{
		GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
			name := hello.ServerName
			if name == "" {
				name = "127.0.0.1"
			}
			serverCert, err := certs.GetOrCreateServerCert(name)
			if err != nil {
				return nil, err
			}
			return &tls.Config{Certificates: []tls.Certificate{serverCert}}, nil
		},
	}
}

// singleConnListener 单连接监听器
type singleConnListener struct {
	conn net.Conn
}

// Accept 返回单连接
func (l *singleConnListener) Accept() (net.Conn, error) {
	c := l.conn
	l.conn = nil
	if c == nil {
		return nil, net.ErrClosed
	}
	return c, nil
}

// Close 关闭监听
func (l *singleConnListener) Close() error {
	return nil
}

// Addr 获取地址
func (l *singleConnListener) Addr() net.Addr {
	return nil
}

// writePac 响应PAC脚本
func writePac(w http.ResponseWriter, patterns []*config.DomainPattern, port int) {
	w.Header().Set("Content-Type", "application/x-ns-proxy-autoconfig")
	var sb strings.Builder
	sb.WriteString("function FindProxyForURL(url, host){\n")
	sb.WriteString("    var proxy = 'PROXY 127.0.0.1:")
	sb.WriteString(strconv.Itoa(port))
	sb.WriteString("';\n")
	for _, p := range patterns {
		sb.WriteString("    if (shExpMatch(host, '")
		sb.WriteString(p.String())
		sb.WriteString("')) return proxy;\n")
	}
	sb.WriteString("    return 'DIRECT';\n")
	sb.WriteString("}\n")
	w.Write([]byte(sb.String()))
}

// forwardTLS TLS连接后的反向代理
func (s *Server) forwardTLS(w http.ResponseWriter, r *http.Request) {
	entry, ok := s.cfg.TryGetDomainConfig(hostname(r.Host))
	if ok != true {
		http.Error(w, "unmatched host", 400)
		return
	}
	s.forwardWithTracker(w, r, entry.Config, nil)
}

// hostname 主机名（去端口小写）
func hostname(host string) string {
	h := strings.TrimSpace(host)
	if i := strings.LastIndex(h, ":"); i > 0 {
		h = h[:i]
	}
	return strings.ToLower(h)
}

// isLocalHost 目标是否本机
func isLocalHost(host string) bool {
	h := hostname(host)
	return h == "127.0.0.1" || h == "localhost" || h == "::1"
}

// writeCRL 应答本机CRL下载
func writeCRL(w http.ResponseWriter, certs *cert.Service) {
	raw := certs.CRL()
	if raw == nil {
		http.Error(w, "crl unavailable", 500)
		return
	}
	w.Header().Set("Content-Type", "application/pkix-crl")
	w.Write(raw)
}
