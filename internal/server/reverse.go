package server

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"

	"github.com/Takamiya-reborn/kodkod/internal/cert"
	"github.com/Takamiya-reborn/kodkod/internal/config"
	"github.com/Takamiya-reborn/kodkod/internal/log"
	"github.com/Takamiya-reborn/kodkod/internal/stats"
)

// TlsServer HTTPS 反向代理（443）
type TlsServer struct {
	cfg      *config.Config
	certs    *cert.Service
	resolver ReverseResolver
}

// ReverseResolver 代理使用的域名解析接口
type ReverseResolver interface {
	Resolve(domain string, port int) []net.IP
}

// NewTlsServer 创建 TLS 反向代理
func NewTlsServer(cfg *config.Config, certs *cert.Service, resolver ReverseResolver) *Server {
	return &Server{cfg: cfg, certs: certs, resolver: resolver}
}

// forward 转发请求
func (s *Server) forward(w http.ResponseWriter, r *http.Request, cfg *config.DomainConfig) {
	s.forwardWithTracker(w, r, cfg, s.stats)
}

func (s *Server) forwardWithTracker(w http.ResponseWriter, r *http.Request, cfg *config.DomainConfig, tracker *stats.Stats) {
	if cfg == nil {
		cfg = &config.DomainConfig{TLSSni: true}
	}
	// 配置了自定义响应则直接响应
	if cfg.Response != nil {
		w.WriteHeader(cfg.Response.StatusCode)
		w.Write([]byte(cfg.Response.ContentValue))
		return
	}
	proxy := &httputil.ReverseProxy{
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			log.Error("forward error: %v", err)
		},
		Rewrite: s.rewriteFn(cfg),
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	target := resolveDestination(scheme, r.Host, cfg.Destination, r.URL.Path, r.URL.RawQuery)
	transport := s.transport(cfg, scheme)
	proxy.Transport = flowTransport{transport: transport, tracker: tracker}
	proxy.ServeHTTP(w, r)
	_ = target
}

// rewriteFn 生成请求重写函数
func (s *Server) rewriteFn(cfg *config.DomainConfig) func(*httputil.ProxyRequest) {
	return func(pr *httputil.ProxyRequest) {
		// 使用 Host 请求头（与原版 context.Request.Host 一致）
		host := pr.In.Host
		if h := pr.In.Header.Get("Host"); h != "" {
			host = h
		}
		path := pr.In.URL.Path
		scheme := "http"
		if pr.In.TLS != nil {
			scheme = "https"
		}
		target := resolveDestination(scheme, host, cfg.Destination, path, pr.In.URL.RawQuery)
		parsed, err := url.Parse(target)
		if err != nil {
			log.Warn("invalid destination %s: %v", target, err)
			return
		}
		pr.Out.URL = parsed
		pr.Out.Host = parsed.Host
	}
}

// resolveDestination 计算最终目标URL
// 与原版 GetDestinationPrefix 语义一致
func resolveDestination(scheme string, host string, destination string, path string, query string) string {
	defaultPrefix := fmt.Sprintf("%s://%s", scheme, host)
	prefix := defaultPrefix
	if destination != "" {
		prefix = destination
	}
	// 确保前缀以 / 结尾，避免路径直接拼接
	if !strings.HasSuffix(prefix, "/") {
		prefix = prefix + "/"
	}
	trimmed := strings.TrimPrefix(path, "/")
	target := prefix + trimmed
	if query != "" {
		target = target + "?" + query
	}
	return target
}

// transport 生成自定义传输层（带SNI和IP解析）
func (s *Server) transport(cfg *config.DomainConfig, scheme string) http.RoundTripper {
	return &customTransport{
		cfg:      cfg,
		scheme:   scheme,
		certs:    s.certs,
		resolver: s.resolver,
	}
}
