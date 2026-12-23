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

// defaultForwardConfig 默认转发规则(共享指针,保证transport缓存命中)
var defaultForwardConfig = &config.DomainConfig{TLSSni: true}

// forward 转发请求
func (s *Server) forward(w http.ResponseWriter, r *http.Request, cfg *config.DomainConfig) {
	s.forwardWithTracker(w, r, cfg, s.stats)
}

func (s *Server) forwardWithTracker(w http.ResponseWriter, r *http.Request, cfg *config.DomainConfig, tracker *stats.Stats) {
	if cfg == nil {
		cfg = defaultForwardConfig
	}
	// 配置了自定义响应则直接响应
	if cfg.Response != nil {
		w.WriteHeader(cfg.Response.StatusCode)
		w.Write([]byte(cfg.Response.ContentValue))
		return
	}
	tw := &trackedWriter{ResponseWriter: w}
	proxy := &httputil.ReverseProxy{
		Rewrite:       s.rewriteFn(cfg),
		FlushInterval: -1, // 流式响应实时透传(git clone等)
		Transport:     flowTransport{transport: transportFor(cfg, s.resolver), tracker: tracker},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			logForwardError(r, err)
			// 未写出响应时回502,避免客户端连接重置
			if t, ok := w.(*trackedWriter); ok && !t.wrote {
				http.Error(t.ResponseWriter, "bad gateway", http.StatusBadGateway)
			}
		},
	}
	proxy.ServeHTTP(tw, r)
}

// logForwardError 转发错误分级记录
// 客户端主动断开与浏览器探测域名(.invalid)属正常噪音, 降为debug, 避免日志页吓人
func logForwardError(r *http.Request, err error) {
	if r != nil && r.Context().Err() != nil {
		log.Debug("forward canceled: %s %s", r.Method, r.Host)
		return
	}
	if r != nil && strings.HasSuffix(hostname(r.Host), ".invalid") {
		log.Debug("forward probe rejected: %s", r.Host)
		return
	}
	log.Error("forward error: %v", err)
}

// trackedWriter 记录响应是否已写出(错误时决定能否回502)
type trackedWriter struct {
	http.ResponseWriter
	wrote bool
}

func (w *trackedWriter) WriteHeader(code int) {
	w.wrote = true
	w.ResponseWriter.WriteHeader(code)
}

func (w *trackedWriter) Write(p []byte) (int, error) {
	w.wrote = true
	return w.ResponseWriter.Write(p)
}

// Flush 透传刷新(ReverseProxy流式响应依赖http.Flusher)
func (w *trackedWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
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
// 同一配置共享transport,复用连接池与HTTP/2
func (s *Server) transport(cfg *config.DomainConfig, scheme string) http.RoundTripper {
	return transportFor(cfg, s.resolver)
}
