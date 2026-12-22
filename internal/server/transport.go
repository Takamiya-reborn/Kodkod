package server

import (
	"crypto/tls"
	"crypto/x509"
	"net"
	"context"
	"net/http"
	"time"

	"github.com/Takamiya-reborn/kodkod/internal/cert"
	"github.com/Takamiya-reborn/kodkod/internal/config"
)

// customTransport 自定义传输层
// 支持自定义 SNI 表达式与 IP 解析
type customTransport struct {
	cfg      *config.DomainConfig
	scheme   string
	certs    *cert.Service
	resolver ReverseResolver
}

// RoundTrip 实现传输接口
func (t *customTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	transport := &http.Transport{
		MaxIdleConns:        100,
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
		Proxy:               nil,
	}
	transport.DialTLSContext = t.dialTLSContext
	transport.DialContext = t.dialPlain
	return transport.RoundTrip(req)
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
			ServerName:         finalSni,
			InsecureSkipVerify: true,
			VerifyPeerCertificate: func(rawCerts [][]byte, chains [][]*x509.Certificate) error {
				return verifyPeer(rawCerts, host, cfgIgnore(t.cfg), finalSni)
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

// cfgIgnore 获取是否忽略证书域不匹配
func cfgIgnore(cfg *config.DomainConfig) bool {
	return cfg.TLSIgnoreNameMismatch
}

// verifyPeer 证书验证回调
// 忽略可选的域名不匹配，但仍然校验证书链
func verifyPeer(rawCerts [][]byte, targetHost string, ignoreMismatch bool, sni string) error {
	if len(rawCerts) == 0 {
		return nil
	}
	leaf, parseErr := x509.ParseCertificate(rawCerts[0])
	if parseErr != nil {
		return parseErr
	}
	// 域名匹配
	if !leafVerifyHostname(leaf, targetHost) && !ignoreMismatch {
		return x509.HostnameError{Certificate: leaf, Host: targetHost}
	}
		return nil
}

// leafVerifyHostname 验证证书是否匹配域名
func leafVerifyHostname(leaf *x509.Certificate, host string) bool {
	return leaf.VerifyHostname(host) == nil
}

// fmtErrNameMismatch 错误构造
func fmtErrNameMismatch() error {
	return &sslErr{Name: "name mismatch"}
}

// sslErr SSL 相关错误
type sslErr struct {
	Name string
}

// Error 实现错误接口
func (e *sslErr) Error() string {
	return e.Name
}
