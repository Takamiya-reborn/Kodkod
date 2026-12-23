package server

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/Takamiya-reborn/kodkod/internal/config"
	"golang.org/x/net/http2"
)

// transportCache 传输层缓存(按域名配置复用)
// 同一配置共享transport:连接池复用+HTTP/2多路复用,避免每请求重新握手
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

// customTransport 自定义传输层
// 支持自定义 SNI 表达式与 IP 解析
type customTransport struct {
	cfg      *config.DomainConfig
	resolver ReverseResolver
	inner    *http.Transport
}

// newCustomTransport 构造传输层(内部连接池+HTTP/2)
func newCustomTransport(cfg *config.DomainConfig, resolver ReverseResolver) *customTransport {
	t := &customTransport{cfg: cfg, resolver: resolver}
	t.inner = &http.Transport{
		Proxy:                 nil,
		DialContext:           t.dialPlain,
		DialTLSContext:        t.dialTLSContext,
		MaxIdleConns:          256,
		MaxIdleConnsPerHost:   32,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
	// 自定义DialTLS时需显式挂载HTTP/2
	if h2, err := http2.ConfigureTransports(t.inner); err == nil {
		h2.ReadIdleTimeout = 30 * time.Second
		h2.PingTimeout = 15 * time.Second
	}
	return t
}

// RoundTrip 实现传输接口
func (t *customTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return t.inner.RoundTrip(req)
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
	addresses := t.resolver.Resolve(host, portNum)
	var lastErr error
	for _, addr := range addresses {
		conn, dialErr := net.DialTimeout(network,
			net.JoinHostPort(addr.String(), port), 10*time.Second)
		if dialErr != nil {
			lastErr = dialErr
			continue
		}
		return conn, nil
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return net.Dial(network, address)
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
	addresses := t.resolver.Resolve(host, portNum)
	var lastErr error
	for _, addr := range addresses {
		conn, dialErr := net.DialTimeout(network, net.JoinHostPort(addr.String(), port), 10*time.Second)
		if dialErr != nil {
			lastErr = dialErr
			continue
		}
		finalSni := config.ApplySniIPAddress(sni, addr)
		tlsConn := tls.Client(conn, &tls.Config{
			ServerName: finalSni,
			NextProtos: []string{"h2", "http/1.1"},
			// 关闭内置验证后由verifyPeer手动校验证书链
			InsecureSkipVerify: true,
			VerifyPeerCertificate: func(rawCerts [][]byte, chains [][]*x509.Certificate) error {
				return verifyPeer(rawCerts, host, t.cfg.TLSIgnoreNameMismatch)
			},
		})
		if hsErr := tlsConn.HandshakeContext(ctx); hsErr != nil {
			conn.Close()
			lastErr = hsErr
			continue
		}
		return tlsConn, nil
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return net.Dial(network, address)
}

// verifyPeer 证书验证回调
// InsecureSkipVerify 关闭内置验证后手动校验:证书链(系统根)+域名匹配
// ignoreMismatch 仅放宽域名匹配,链验证仍然生效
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
		// 链有效但仅域名校验失败时,按配置决定是否忽略
		if _, isHostname := err.(x509.HostnameError); isHostname && ignoreMismatch {
			return nil
		}
		return err
	}
	return nil
}
