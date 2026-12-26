package server

import (
	"bufio"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Takamiya-reborn/kodkod/internal/cert"
	"github.com/Takamiya-reborn/kodkod/internal/config"
	"github.com/Takamiya-reborn/kodkod/internal/stats"
)

func TestFlowTransportTracksRequestAndResponseBodies(t *testing.T) {
	tracker := &stats.Stats{}
	transport := flowTransport{
		tracker: tracker,
		transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			if _, err := io.ReadAll(req.Body); err != nil {
				t.Fatal(err)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader("download")),
				Request:    req,
			}, nil
		}),
	}

	req, err := http.NewRequest(http.MethodPost, "http://example.test", strings.NewReader("upload"))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadAll(resp.Body); err != nil {
		t.Fatal(err)
	}

	got := tracker.GetFlowStatistics()
	if got.TotalWrite != uint64(len("upload")) {
		t.Errorf("uploaded bytes = %d, want %d", got.TotalWrite, len("upload"))
	}
	if got.TotalRead != uint64(len("download")) {
		t.Errorf("downloaded bytes = %d, want %d", got.TotalRead, len("download"))
	}
}

func TestFlowWriterTracksBytesWritten(t *testing.T) {
	tracker := &stats.Stats{}
	writer := flowWriter{Writer: io.Discard, tracker: tracker, flowType: stats.Read}

	if _, err := writer.Write([]byte("download")); err != nil {
		t.Fatal(err)
	}
	if got := tracker.GetFlowStatistics().TotalRead; got != uint64(len("download")) {
		t.Errorf("downloaded bytes = %d, want %d", got, len("download"))
	}
}

func TestFlowConnTracksBothDirections(t *testing.T) {
	client, proxy := net.Pipe()
	defer client.Close()
	defer proxy.Close()

	tracker := &stats.Stats{}
	conn := flowConn{
		Conn:      proxy,
		tracker:   tracker,
		readType:  stats.Write,
		writeType: stats.Read,
	}

	go func() {
		_, _ = client.Write([]byte("upload"))
	}()
	request := make([]byte, len("upload"))
	if _, err := io.ReadFull(conn, request); err != nil {
		t.Fatal(err)
	}
	response := make([]byte, len("download"))
	readDone := make(chan error, 1)
	go func() {
		_, err := io.ReadFull(client, response)
		readDone <- err
	}()
	if _, err := conn.Write([]byte("download")); err != nil {
		t.Fatal(err)
	}
	if err := <-readDone; err != nil {
		t.Fatal(err)
	}

	got := tracker.GetFlowStatistics()
	if got.TotalWrite != uint64(len("upload")) {
		t.Errorf("uploaded bytes = %d, want %d", got.TotalWrite, len("upload"))
	}
	if got.TotalRead != uint64(len("download")) {
		t.Errorf("downloaded bytes = %d, want %d", got.TotalRead, len("download"))
	}
}

func TestDirectTunnelTracksBothDirections(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	client, proxyConn := net.Pipe()
	defer client.Close()
	tracker := &stats.Stats{}
	server := &Server{stats: tracker}
	done := make(chan struct{})
	go func() {
		server.directTunnel(proxyConn, listener.Addr().String())
		close(done)
	}()

	upstream, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		defer upstream.Close()
		request := make([]byte, len("upload"))
		if _, err := io.ReadFull(upstream, request); err != nil {
			return
		}
		_, _ = upstream.Write([]byte("download"))
	}()

	// directTunnel先应答CONNECT成功再泵数据, 客户端须先读掉应答头
	established := make([]byte, len(connectEstablished))
	if _, err := io.ReadFull(client, established); err != nil {
		t.Fatal(err)
	}
	if string(established) != connectEstablished {
		t.Fatalf("established = %q, want %q", established, connectEstablished)
	}
	if _, err := client.Write([]byte("upload")); err != nil {
		t.Fatal(err)
	}
	response := make([]byte, len("download"))
	if _, err := io.ReadFull(client, response); err != nil {
		t.Fatal(err)
	}
	if string(response) != "download" {
		t.Fatalf("response = %q, want %q", response, "download")
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("direct tunnel did not close after upstream response")
	}

	got := tracker.GetFlowStatistics()
	if got.TotalWrite != uint64(len("upload")) {
		t.Errorf("uploaded bytes = %d, want %d", got.TotalWrite, len("upload"))
	}
	if got.TotalRead != uint64(len("download")) {
		t.Errorf("downloaded bytes = %d, want %d", got.TotalRead, len("download"))
	}
}

type fakeResolver struct {
	ips []net.IP
}

func (f fakeResolver) Resolve(string, int) []net.IP {
	return f.ips
}

// TestTunnelResolvedDialsResolverCandidate 竞速拨号优先走解析器候选IP
func TestTunnelResolvedDialsResolverCandidate(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		conn, acceptErr := listener.Accept()
		if acceptErr == nil {
			accepted <- conn
		}
	}()

	// fake resolver给出监听地址IP: 命中候选即证明未走系统解析
	conn, err := raceDialResolved(listener.Addr().String(), fakeResolver{ips: []net.IP{net.ParseIP("127.0.0.1")}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	upstream := <-accepted
	defer upstream.Close()
	if _, err := conn.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, len("ping"))
	upstream.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := io.ReadFull(upstream, buf); err != nil {
		t.Fatal(err)
	}
}

// TestTunnelResolvedFallsBackToSystemRaceDial 解析器空候选回退系统解析竞速
func TestTunnelResolvedFallsBackToSystemRaceDial(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		conn, acceptErr := listener.Accept()
		if acceptErr == nil {
			accepted <- conn
		}
	}()

	conn, err := raceDialResolved(listener.Addr().String(), noResolve{})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	upstream := <-accepted
	defer upstream.Close()
	if _, err := conn.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, len("ping"))
	upstream.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := io.ReadFull(upstream, buf); err != nil {
		t.Fatal(err)
	}
}

func TestForwardTracksRequestAndResponseBodies(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.Copy(io.Discard, r.Body); err != nil {
			t.Error(err)
		}
		_, _ = w.Write([]byte("download"))
	}))
	defer upstream.Close()

	tracker := &stats.Stats{}
	server := &Server{stats: tracker, resolver: noResolve{}}
	req := httptest.NewRequest(http.MethodPost, "http://source.test/file", strings.NewReader("upload"))
	recorder := httptest.NewRecorder()
	server.forward(recorder, req, &config.DomainConfig{Destination: upstream.URL})

	if recorder.Body.String() != "download" {
		t.Fatalf("response = %q, want %q", recorder.Body.String(), "download")
	}
	got := tracker.GetFlowStatistics()
	if got.TotalWrite != uint64(len("upload")) {
		t.Errorf("uploaded bytes = %d, want %d", got.TotalWrite, len("upload"))
	}
	if got.TotalRead != uint64(len("download")) {
		t.Errorf("downloaded bytes = %d, want %d", got.TotalRead, len("download"))
	}
}

func TestMITMTracksRejectedTLSHandshake(t *testing.T) {
	certService, _ := newTestCertService(t)
	tracker := &stats.Stats{}
	server := &Server{certs: certService, stats: tracker}
	clientConn, proxyConn := net.Pipe()
	done := make(chan struct{})
	go func() {
		server.mitm(proxyConn)
		close(done)
	}()

	client := tls.Client(clientConn, &tls.Config{
		ServerName: "github.com",
		RootCAs:    x509.NewCertPool(),
	})
	if err := client.Handshake(); err == nil {
		t.Fatal("TLS handshake unexpectedly trusted the uninstalled CA")
	}
	clientConn.Close()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("MITM handshake did not stop after client rejection")
	}

	got := tracker.GetFlowStatistics()
	if got.TotalRead == 0 || got.TotalWrite == 0 {
		t.Fatalf("TLS handshake bytes were not tracked: %+v", got)
	}
}

func TestMITMTracksSuccessfulHTTPSRequest(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/probe" {
			t.Errorf("request path = %q, want /probe", r.URL.Path)
		}
		_, _ = w.Write([]byte("download"))
	}))
	defer upstream.Close()

	certService, roots := newTestCertService(t)
	cfg := (&config.Options{DomainConfigs: []*config.DomainConfigEntry{{
		Pattern: config.NewDomainPattern("github.com"),
		Config:  &config.DomainConfig{Destination: upstream.URL},
	}}}).Build()
	tracker := &stats.Stats{}
	server := &Server{cfg: cfg, certs: certService, resolver: noResolve{}, stats: tracker}
	clientConn, proxyConn := net.Pipe()
	done := make(chan struct{})
	go func() {
		server.mitm(proxyConn)
		close(done)
	}()

	client := tls.Client(clientConn, &tls.Config{ServerName: "github.com", RootCAs: roots})
	if err := client.Handshake(); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Write([]byte("GET /probe HTTP/1.1\r\nHost: github.com\r\nConnection: close\r\n\r\n")); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(client), &http.Request{Method: http.MethodGet})
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "download" {
		t.Fatalf("response body = %q, want %q", body, "download")
	}
	clientConn.Close()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("MITM server did not close after the request")
	}

	got := tracker.GetFlowStatistics()
	if got.TotalRead == 0 || got.TotalWrite == 0 {
		t.Fatalf("HTTPS request bytes were not tracked: %+v", got)
	}
}

func newTestCertService(t *testing.T) (*cert.Service, *x509.CertPool) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Kodkod"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	ca, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := cert.WriteCA(filepath.Join(dir, "kodkod.crt"), filepath.Join(dir, "kodkod.key"), ca, key); err != nil {
		t.Fatal(err)
	}
	service := &cert.Service{}
	if err := service.LoadFrom(dir); err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	return service, roots
}

type noResolve struct{}

func (noResolve) Resolve(string, int) []net.IP {
	return nil
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}
