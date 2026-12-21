package probe

import (
	"crypto/tls"
	"log"
	"net/http"
	"net"
	"sort"
	"sync"
	"time"
)

const (
	maxCandidatesPerHost = 24
	maxIPsPerHost        = 4
	probeConcurrency     = 10
)

// Table 保存每个加速域名当前可用的 IP 结果，按延迟排序。
type Table struct {
	mu      sync.RWMutex
	entries map[string]*Entry
	timeout time.Duration
	doh     *http.Client // DoH 查询专用，不读代理环境变量
}

// Entry 是一个域名的探测结果。Src 是最优 IP 的来源（哪个 DNS 查到的）。
type Entry struct {
	IPs       []string
	Src       string
	Latencies []int
	ProbedAt  time.Time
}

// probeOK 是单个探测成功结果（含来源）。
type probeOK struct {
	ip  string
	src string
	ms  int
}

func NewTable(timeout time.Duration) *Table {
	return &Table{
		entries: map[string]*Entry{},
		timeout: timeout,
		doh: &http.Client{
			Timeout:   5 * time.Second,
			Transport: &http.Transport{Proxy: nil, ForceAttemptHTTP2: true},
		},
	}
}

func (t *Table) Snapshot() map[string]Entry {
	t.mu.RLock()
	defer t.mu.RUnlock()
	out := make(map[string]Entry, len(t.entries))
	for k, v := range t.entries {
		if v != nil {
			cp := *v
			cp.IPs = append([]string(nil), v.IPs...)
			cp.Latencies = append([]int(nil), v.Latencies...)
			out[k] = cp
		}
	}
	return out
}

// RefreshAll 逐域名测速，返回成功的域名数。
func (t *Table) RefreshAll(hosts []string) int {
	ok := 0
	for _, h := range hosts {
		if ips := t.ProbeDomain(h); len(ips) > 0 {
			ok++
		}
	}
	return ok
}

// ProbeDomain 收集候选 IP 并测速，把结果写入表，返回按延迟排序的可用 IP。
// 干扰（如 RST）是间歇性的，全部失败时自动重试一轮；已有旧结果时保留不清空。
func (t *Table) ProbeDomain(host string) []string {
	cands := t.candidates(host)
	if len(cands) == 0 {
		return nil
	}
	var ok []probeOK
	for attempt := 1; attempt <= 2 && len(ok) == 0; attempt++ {
		ok = t.probeOnce(host, cands)
	}
	sort.Slice(ok, func(i, j int) bool { return ok[i].ms < ok[j].ms })
	if len(ok) > maxIPsPerHost {
		ok = ok[:maxIPsPerHost]
	}

	t.mu.Lock()
	if len(ok) > 0 {
		e := &Entry{ProbedAt: time.Now()}
		for _, r := range ok {
			e.IPs = append(e.IPs, r.ip)
			e.Latencies = append(e.Latencies, r.ms)
		}
		e.Src = ok[0].src
		t.entries[host] = e
	} else if _, exists := t.entries[host]; !exists {
		log.Printf("测速无可用 IP: %s", host)
	}
	t.mu.Unlock()

	var ips []string
	for _, r := range ok {
		ips = append(ips, r.ip)
	}
	return ips
}

// probeOnce 对一批候选 IP 并发探测一轮。
func (t *Table) probeOnce(host string, cands []cand) []probeOK {
	type res struct {
		ip  string
		src string
		ms  int
	}
	sem := make(chan struct{}, probeConcurrency)
	results := make(chan res, len(cands))
	var wg sync.WaitGroup
	for _, c := range cands {
		wg.Add(1)
		go func(c cand) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			ms, err := probeTLS(host, c.ip, t.timeout)
			if err == nil {
				results <- res{c.ip, c.src, ms}
			}
		}(c)
	}
	wg.Wait()
	close(results)

	var ok []probeOK
	for r := range results {
		ok = append(ok, probeOK{ip: r.ip, src: r.src, ms: r.ms})
	}
	return ok
}

// probeTLS 用「TCP 连接 + 真实 TLS 握手（含证书校验）」测延迟。
// 证书校验会自动淘汰被污染/劫持的假 IP。
func probeTLS(host, ip string, timeout time.Duration) (int, error) {
	start := time.Now()
	d := net.Dialer{Timeout: timeout}
	conn, err := d.Dial("tcp", net.JoinHostPort(ip, "443"))
	if err != nil {
		return 0, err
	}
	tc := tls.Client(conn, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12})
	tc.SetDeadline(time.Now().Add(timeout))
	if err := tc.Handshake(); err != nil {
		conn.Close()
		return 0, err
	}
	tc.Close()
	return int(time.Since(start).Milliseconds()), nil
}
