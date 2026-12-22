package server

import (
	"net"
	"net/http"

	"github.com/Takamiya-reborn/kodkod/internal/config"
)

// listenHTTP HTTP 反向代理（80）
func (s *Servers) listenHTTP(port int, cfg *config.Config, resolver ReverseResolver) {
	tlsSrv := NewTlsServer(cfg, nil, resolver)
_ = tlsSrv
	server := &http.Server{Handler: tlsSrv.Handler()}
	address := net.JoinHostPort("127.0.0.1", intToStr(port))
	ln, err := net.Listen("tcp", address)
	if err != nil {
		return
	}
	server.Serve(ln)
}
