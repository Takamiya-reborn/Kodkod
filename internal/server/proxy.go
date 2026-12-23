package server

import (
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"

	"github.com/Takamiya-reborn/kodkod/internal/cert"
	"github.com/Takamiya-reborn/kodkod/internal/config"
	"github.com/Takamiya-reborn/kodkod/internal/log"
	"github.com/Takamiya-reborn/kodkod/internal/stats"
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
		writePac(w, s.cfg.GetDomainPatterns())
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
	if !s.cfg.IsMatch(hostname(host)) {
		// 先拨号再应答, 失败回502
		s.directTunnel(conn, host)
		return
	}
	rw.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n")
	rw.Flush()
	s.mitm(conn)
}

// directTunnel 直连隧道
func (s *Server) directTunnel(conn net.Conn, host string) {
	upstream, err := net.Dial("tcp", host)
	if err != nil {
		conn.Write([]byte("HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"))
		conn.Close()
		return
	}
	go io.Copy(flowWriter{Writer: upstream, tracker: s.stats, flowType: stats.Write}, conn)
	io.Copy(flowWriter{Writer: conn, tracker: s.stats, flowType: stats.Read}, upstream)
	conn.Close()
	upstream.Close()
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
func writePac(w http.ResponseWriter, patterns []*config.DomainPattern) {
	w.Header().Set("Content-Type", "application/x-ns-proxy-autoconfig")
	var sb strings.Builder
	sb.WriteString("function FindProxyForURL(url, host){\n")
	sb.WriteString("    var proxy = 'PROXY 127.0.0.1:38457';\n")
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
