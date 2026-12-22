package server

import (
	"net"
	"net/http"

	"github.com/Takamiya-reborn/kodkod/internal/cert"
	"github.com/Takamiya-reborn/kodkod/internal/config"
	"github.com/Takamiya-reborn/kodkod/internal/log"
	"github.com/Takamiya-reborn/kodkod/internal/stats"
)

// Server 纯代理服务器
type Server struct {
	cfg      *config.Config
	certs    *cert.Service
	resolver ReverseResolver
	stats    *stats.Stats
	stopCh   chan struct{}
}

// Start 启动代理监听
func Start(port int, cfg *config.Config, certs *cert.Service, resolver ReverseResolver, s *stats.Stats) *Server {
	server := &Server{
		cfg:      cfg,
		certs:    certs,
		resolver: resolver,
		stats:    s,
		stopCh:   make(chan struct{}),
	}
	statsSource = s
	go server.listen(port)
	return server
}

// listen 主监听循环
func (s *Server) listen(port int) {
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", intToStr(port)))
	if err != nil {
		log.Error("proxy listen failed: %v", err)
		return
	}
	log.Info("proxy listening on 127.0.0.1:%d", port)
	httpServer := &http.Server{ErrorLog: fileErrorLogger, Handler: s}
	httpServer.Serve(ln)
}

// intToStr 整数转字符串
func intToStr(v int) string {
	if v == 0 {
		return "0"
	}
	digits := ""
	for v > 0 {
		digits = string(rune('0'+v%10)) + digits
		v /= 10
	}
	return digits
}
