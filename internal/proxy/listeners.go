package proxy

import (
	"crypto/tls"
	"net"
	"net/http"

	"github.com/Takamiya-reborn/kodkod/internal/alog"
)

// ListenAndServeTLS 启动HTTPS监听
func (s *TlsServer) ListenAndServeTLS(port int) error {
	address := net.JoinHostPort("127.0.0.1", intToStr(port))
	ln, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}
	for {
		conn, acceptErr := ln.Accept()
		if acceptErr != nil {
			return acceptErr
		}
		alog.Info("tls accept")
		go s.handleTLSConn(conn)
	}
}

// intToStr 整数转字符串
func intToStr(v int) string {
	if v == 0 {
		return "0"
	}
	negative := v < 0
	if negative {
		v = -v
	}
	digits := ""
	for v > 0 {
		digits = string(rune('0'+v%10)) + digits
		v = v / 10
	}
	if negative {
		return "-" + digits
	}
	return digits
}

// serveOneConn 单连接服务
func (s *TlsServer) serveOneConn(conn net.Conn) {
	server := &http.Server{Handler: s.Handler()}
	ln := &connListener{conn: conn}
	server.Serve(ln)
}

// bufConn 先回放已读取字节，再读原始连接
type bufConn struct {
	buf    []byte
	offset int
	net.Conn
}

// Read 实现 net.Conn 接口
func (b *bufConn) Read(p []byte) (int, error) {
	if b.offset < len(b.buf) {
		n := copy(p, b.buf[b.offset:])
		b.offset += n
		return n, nil
	}
	return b.Conn.Read(p)
}

// readSNI 之后使用 bufConn 包裹连接

// handleTLSConn 处理单个TLS连接
// 使用 tls.Config.GetConfigForClient 获取SNI
func (s *TlsServer) handleTLSConn(conn net.Conn) {
	tlsConn := tls.Server(conn, &tls.Config{
		GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
			name := hello.ServerName
			if name == "" {
				name = "127.0.0.1"
			}
			serverCert, certErr := s.certPool.GetOrCreateServerCert(name)
			if certErr != nil {
				alog.Warn("server cert failed: %v", certErr)
			}
			return &tls.Config{Certificates: []tls.Certificate{serverCert}}, nil
		},
	})
	if hsErr := tlsConn.Handshake(); hsErr != nil {
		alog.Warn("handshake failed: %v", hsErr)
		conn.Close()
		return
	}
	go s.serveOneConn(tlsConn)
}

// connListener 单连接监听器
type connListener struct {
	conn net.Conn
}

// Accept 返回单个连接
func (l *connListener) Accept() (net.Conn, error) {
	c := l.conn
	l.conn = nil
	if c == nil {
		return nil, net.ErrClosed
	}
	return c, nil
}

// Close 关闭监听
func (l *connListener) Close() error { return nil }

// Addr 获取地址
func (l *connListener) Addr() net.Addr { return nilAddrValue0 }

// nilAddrValue0 哑地址
var nilAddrValue0 = &nilAddrValue{}

// nilAddrValue 哑地址类型
type nilAddrValue struct{}

// Network 网络类型
func (n *nilAddrValue) Network() string { return "tcp" }

// String 文本
func (n *nilAddrValue) String() string { return "127.0.0.1" }
