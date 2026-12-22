package proxy

import (
	"net"
	"net/http"
	"fmt"
	"net/http/httputil"
	"net/url"
	"strings"

	"github.com/Takamiya-reborn/kodkod/internal/alog"
	"github.com/Takamiya-reborn/kodkod/internal/cert"
	"github.com/Takamiya-reborn/kodkod/internal/config"
)

// TlsServer HTTPS 反向代理（443）
type TlsServer struct {
	cfg      *config.Config
	certPool *cert.Service
	resolver ReverseResolver
}

// ReverseResolver 代理使用的域名解析接口
type ReverseResolver interface {
	Resolve(domain string, port int) []net.IP
}

// NewTlsServer 创建 TLS 反向代理
func NewTlsServer(cfg *config.Config, certs *cert.Service, resolver ReverseResolver) *TlsServer {
	return &TlsServer{cfg: cfg, certPool: certs, resolver: resolver}
}

// Handler HTTP 处理链
// 命中配置 -> 反向代理；未命中 -> 404 或 statistics
func (s *TlsServer) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.serve)
	return mux
}

// serve 反向代理处理
func (s *TlsServer) serve(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/flowStatistics" {
		writeStats(w)
		return
	}
	entry, ok := s.cfg.TryGetDomainConfig(hostname(r.Host))
	if !ok {
		// 未配置域名 -> 421 错误
		http.Error(w, "unmatched host", http.StatusBadRequest)
		return
	}
	s.forward(w, r, entry.Config)
}

// hostname 获取请求主机名
func hostname(host string) string {
	host = strings.TrimSpace(host)
	if index := strings.LastIndex(host, ":"); index > 0 {
		host = host[:index]
	}
	return strings.ToLower(host)
}

// forward 转发请求
func (s *TlsServer) forward(w http.ResponseWriter, r *http.Request, cfg *config.DomainConfig) {
	// 配置了自定义响应则直接响应
	if cfg.Response != nil {
		w.WriteHeader(cfg.Response.StatusCode)
		w.Write([]byte(cfg.Response.ContentValue))
		return
	}
	proxy := &httputil.ReverseProxy{
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			alog.Error("forward error: %v", err)
		},
		Rewrite: s.rewriteFn(cfg),
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	target := resolveDestination(scheme, r.Host, cfg.Destination, r.URL.Path, r.URL.RawQuery)
	transport := s.transport(cfg, scheme)
	proxy.Transport = transport
	proxy.ServeHTTP(w, r)
	_ = target
}

// rewriteFn 生成请求重写函数
func (s *TlsServer) rewriteFn(cfg *config.DomainConfig) func(*httputil.ProxyRequest) {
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
			alog.Warn("invalid destination %s: %v", target, err)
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
		prefix = prefix + "/";
	}
	trimmed := strings.TrimPrefix(path, "/")
	target := prefix + trimmed
	if query != "" {
		target = target + "?" + query
	}
	return target
}

// transport 生成自定义传输层（带SNI和IP解析）
func (s *TlsServer) transport(cfg *config.DomainConfig, scheme string) http.RoundTripper {
	return &customTransport{
		cfg:      cfg,
		scheme:   scheme,
		certPool: s.certPool,
		resolver: s.resolver,
	}
}
