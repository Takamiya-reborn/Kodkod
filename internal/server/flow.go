package server

import (
	"io"
	"net"
	"net/http"

	"github.com/Takamiya-reborn/kodkod/internal/stats"
)

type flowTransport struct {
	transport http.RoundTripper
	tracker   *stats.Stats
}

func (t flowTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		req.Body = flowReadCloser{ReadCloser: req.Body, tracker: t.tracker, flowType: stats.Write}
	}
	resp, err := t.transport.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	// 101协议切换响应的Body是连接本体, 包一层会丢Write接口导致websocket切换失败
	if resp.StatusCode == http.StatusSwitchingProtocols {
		return resp, nil
	}
	if resp.Body != nil {
		resp.Body = flowReadCloser{ReadCloser: resp.Body, tracker: t.tracker, flowType: stats.Read}
	}
	return resp, nil
}

type flowReadCloser struct {
	io.ReadCloser
	tracker  *stats.Stats
	flowType stats.FlowType
}

func (r flowReadCloser) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	if n > 0 && r.tracker != nil {
		r.tracker.OnFlow(r.flowType, n)
	}
	return n, err
}

type flowWriter struct {
	io.Writer
	tracker  *stats.Stats
	flowType stats.FlowType
}

func (w flowWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	if n > 0 && w.tracker != nil {
		w.tracker.OnFlow(w.flowType, n)
	}
	return n, err
}

type flowConn struct {
	net.Conn
	tracker   *stats.Stats
	readType  stats.FlowType
	writeType stats.FlowType
}

func (c flowConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 && c.tracker != nil {
		c.tracker.OnFlow(c.readType, n)
	}
	return n, err
}

func (c flowConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	if n > 0 && c.tracker != nil {
		c.tracker.OnFlow(c.writeType, n)
	}
	return n, err
}
