package dns

import (
	"crypto/tls"
	"net"
	"sync"
	"time"
)

// IPAddressService IP延迟测试与缓存
type IPAddressService struct {
	mu      sync.Mutex
	elapsed map[string]*elapsedEntry
	probing map[string]bool // 后台探测中的key, 防并发探测风暴
	client  *DnsClient
	sniFor  func(domain string, addr net.IP) string
}

// elapsedEntry IP延迟缓存
type elapsedEntry struct {
	elapsed time.Duration
	expiry  time.Time
}

// NewIPAddressService 创建 IP 服务, sniFor提供与拨号一致的探测SNI
func NewIPAddressService(client *DnsClient, sniFor func(domain string, addr net.IP) string) *IPAddressService {
	return &IPAddressService{
		elapsed: make(map[string]*elapsedEntry),
		probing: make(map[string]bool),
		client:  client,
		sniFor:  sniFor,
	}
}

// GetAddresses 返回候选IP.
// 探测不阻塞拨号路径: 延迟缓存全新鲜时同步排序返回, 否则立即回原始候选不等探测,
// 探测转后台回填缓存; 半死IP(握手通数据不通)由传输层竞速拨号的握手失败自然淘汰
func (s *IPAddressService) GetAddresses(domain string, port int) []net.IP {
	addresses := s.client.Resolve(domain, port)
	if len(addresses) == 0 {
		return nil
	}
	if s.allFresh(addresses, port) {
		return s.measureAll(addresses, domain, port)
	}
	s.probeAsync(addresses, domain, port)
	return addresses
}

// allFresh 候选是否全部在延迟缓存有效期内
func (s *IPAddressService) allFresh(addresses []net.IP, port int) bool {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, addr := range addresses {
		key := addr.String() + ":" + itoa(port)
		c, ok := s.elapsed[key]
		if !ok || now.After(c.expiry) {
			return false
		}
	}
	return true
}

// probeAsync 后台并行探测回填延迟缓存, 按key去重防并发探测风暴
func (s *IPAddressService) probeAsync(addresses []net.IP, domain string, port int) {
	now := time.Now()
	targets := make([]net.IP, 0, len(addresses))
	s.mu.Lock()
	for _, addr := range addresses {
		key := addr.String() + ":" + itoa(port)
		if c, ok := s.elapsed[key]; ok && now.Before(c.expiry) {
			continue
		}
		if s.probing[key] {
			continue
		}
		s.probing[key] = true
		targets = append(targets, addr)
	}
	s.mu.Unlock()
	if len(targets) == 0 {
		return
	}
	go func() {
		var wg sync.WaitGroup
		for _, addr := range targets {
			wg.Add(1)
			go func(a net.IP) {
				defer wg.Done()
				s.measure(a, domain, port)
			}(addr)
		}
		wg.Wait()
		s.mu.Lock()
		for _, addr := range targets {
			delete(s.probing, addr.String()+":"+itoa(port))
		}
		s.mu.Unlock()
	}()
}

// measureAll 并行测延迟并按耗时升序排序
func (s *IPAddressService) measureAll(addresses []net.IP, domain string, port int) []net.IP {
	type item struct {
		index   int
		elapsed time.Duration
	}
	results := make([]item, len(addresses))
	var wg sync.WaitGroup
	for i, addr := range addresses {
		wg.Add(1)
		go func(idx int, a net.IP) {
			defer wg.Done()
			results[idx] = item{idx, s.measure(a, domain, port)}
		}(i, addr)
	}
	wg.Wait()
	live := make([]item, 0)
	for _, r := range results {
		if r.elapsed < maxDuration {
			live = append(live, r)
		}
	}
	if len(live) == 0 {
		// 测速全挂不代表拨号全挂, 保底返回原始候选
		return addresses
	}
	for i := 1; i < len(live); i++ {
		for j := i; j > 0 && live[j].elapsed < live[j-1].elapsed; j-- {
			live[j], live[j-1] = live[j-1], live[j]
		}
	}
	sorted := make([]net.IP, 0, len(live))
	for _, li := range live {
		sorted = append(sorted, addresses[li.index])
	}
	return sorted
}

// Invalidate 清空延迟缓存
func (s *IPAddressService) Invalidate() {
	s.mu.Lock()
	s.elapsed = make(map[string]*elapsedEntry)
	s.mu.Unlock()
}

// maxDuration 无穷大时间
var maxDuration = time.Duration(1<<63 - 1)

// measure 测IP可用性: 443做TLS握手+HTTP首字节探测, 80做HTTP首字节探测, 其余端口只测TCP连接
// TCP握手通但数据被吞的半死边缘握手最快, 只按连接延迟排序会让冷启动第一枪打歪
func (s *IPAddressService) measure(addr net.IP, domain string, port int) time.Duration {
	key := addr.String() + ":" + itoa(port)
	s.mu.Lock()
	if cached, ok := s.elapsed[key]; ok && time.Now().Before(cached.expiry) {
		s.mu.Unlock()
		return cached.elapsed
	}
	s.mu.Unlock()
	start := time.Now()
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(addr.String(), itoa(port)), 5*time.Second)
	elapsed := time.Since(start)
	entry := &elapsedEntry{expiry: time.Now().Add(1 * time.Minute)}
	if err != nil {
		entry.elapsed = maxDuration
		entry.expiry = time.Now().Add(1 * time.Minute)
	} else if port == 443 {
		// TLS握手+真实请求测TTFB, 握手通但传输黑洞的半死边缘也要淘汰
		// 探测SNI必须与真实拨号一致: 不发SNI的域名(如github.com)带SNI探测会被墙黑洞,
		// 全部误判死亡导致候选排序失效+请求路径挂6秒
		probeSni := domain
		if s.sniFor != nil {
			probeSni = s.sniFor(domain, addr)
		}
		conn.SetDeadline(time.Now().Add(6 * time.Second))
		tlsConn := tls.Client(conn, &tls.Config{
			ServerName:         probeSni,
			InsecureSkipVerify: true,
		})
		if hsErr := tlsConn.Handshake(); hsErr != nil {
			conn.Close()
			entry.elapsed = maxDuration
			entry.expiry = time.Now().Add(1 * time.Minute)
			s.mu.Lock()
			s.elapsed[key] = entry
			s.mu.Unlock()
			return entry.elapsed
		}
		if !httpProbe(tlsConn, domain, entry, start) {
			conn.Close()
			s.mu.Lock()
			s.elapsed[key] = entry
			s.mu.Unlock()
			return entry.elapsed
		}
		conn.Close()
	} else if port == 80 {
		// 明文HTTP同样做首字节探测, 探测全程3s限时
		conn.SetDeadline(time.Now().Add(3 * time.Second))
		if !httpProbe(conn, domain, entry, start) {
			conn.Close()
			s.mu.Lock()
			s.elapsed[key] = entry
			s.mu.Unlock()
			return entry.elapsed
		}
		conn.Close()
	} else {
		entry.elapsed = elapsed
		conn.Close()
	}
	s.mu.Lock()
	s.elapsed[key] = entry
	s.mu.Unlock()
	return entry.elapsed
}

// httpProbe 发GET等首字节, 证明数据通路; 失败置死返回false, 成功回填实测耗时
func httpProbe(conn net.Conn, domain string, entry *elapsedEntry, start time.Time) bool {
	request := "GET / HTTP/1.1\r\nHost: " + domain + "\r\nUser-Agent: kodkod-probe\r\nConnection: close\r\n\r\n"
	buf := make([]byte, 1)
	if _, wErr := conn.Write([]byte(request)); wErr != nil {
		entry.elapsed = maxDuration
		entry.expiry = time.Now().Add(1 * time.Minute)
		return false
	}
	if _, rErr := conn.Read(buf); rErr != nil {
		entry.elapsed = maxDuration
		entry.expiry = time.Now().Add(1 * time.Minute)
		return false
	}
	entry.elapsed = time.Since(start)
	return true
}
