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

// ListenDirect 监听直连TLS端口(443), 承接hosts接管后的客户端直连流量
// 必须先成功监听再写hosts, 否则会把客户端指到死端口
func (s *Server) ListenDirect(port int) bool {
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", intToStr(port)))
	if err != nil {
		log.Error("client takeover listen %d failed: %v", port, err)
		return false
	}
	go func() {
		for {
			conn, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}
			go s.mitm(conn)
		}
	}()
	log.Info("client takeover listening on 127.0.0.1:%d", port)
	return true
}

// listen 主监听循环
func (s *Server) listen(port int) {
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", intToStr(port)))
	if err != nil {
		log.Error("proxy listen failed: %v", err)
		return
	}
	log.Info("proxy listening on 127.0.0.1:%d", port)
	httpServer := &http.Server{ErrorLog: httpErrorLogger, Handler: s}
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
