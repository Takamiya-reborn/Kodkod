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
	client  *DnsClient
}

// elapsedEntry IP延迟缓存
type elapsedEntry struct {
	elapsed time.Duration
	expiry  time.Time
}

// NewIPAddressService 创建 IP 服务
func NewIPAddressService(client *DnsClient) *IPAddressService {
	return &IPAddressService{
		elapsed: make(map[string]*elapsedEntry),
		client:  client,
	}
}

// GetAddresses 并行获取可连接IP并按延迟排序
func (s *IPAddressService) GetAddresses(domain string, port int) []net.IP {
	addresses := s.client.Resolve(domain, port)
	if len(addresses) == 0 {
		return nil
	}
	// 并行测延迟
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
	sorted := make([]net.IP, 0)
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

// measure 测IP可用性, 443做真实TLS握手防黑洞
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
	entry := &elapsedEntry{expiry: time.Now().Add(5 * time.Minute)}
	if err != nil {
		entry.elapsed = maxDuration
		entry.expiry = time.Now().Add(1 * time.Minute)
	} else {
		if port == 443 {
			// 握手须有deadline, 防ClientHello挂死黑洞
			conn.SetDeadline(time.Now().Add(5 * time.Second))
			tlsConn := tls.Client(conn, &tls.Config{
				ServerName:         domain,
				InsecureSkipVerify: true,
			})
			hsErr := tlsConn.Handshake()
			elapsed = time.Since(start)
			conn.Close()
			if hsErr != nil {
				entry.elapsed = maxDuration
				entry.expiry = time.Now().Add(1 * time.Minute)
			} else {
				entry.elapsed = elapsed
			}
		} else {
			entry.elapsed = elapsed
			conn.Close()
		}
	}
	s.mu.Lock()
	s.elapsed[key] = entry
	s.mu.Unlock()
	return entry.elapsed
}
