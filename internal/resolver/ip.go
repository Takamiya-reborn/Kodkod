package resolver

import (
	"net"
	"sync"
	"time"
)

// IPAddressService IP延迟测试与缓存
type IPAddressService struct {
	mu        sync.Mutex
	elapsed   map[string]*elapsedEntry
	client    *DnsClient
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
	addresses := s.client.Resolve(domain, port, false)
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
			results[idx] = item{idx, s.measure(a, port)}
		}(i, addr)
	}
	wg.Wait()
	// 收集未超时的IP，按延迟排序
	live := make([]item, 0)
	for _, r := range results {
		if r.elapsed < maxDuration {
			live = append(live, r)
		}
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

// maxDuration 无穷大时间
var maxDuration = time.Duration(1 << 63 - 1)

// measure 测量到指定IP的延迟
func (s *IPAddressService) measure(addr net.IP, port int) time.Duration {
	key := addr.String() + ":" + itoa(port)
	s.mu.Lock()
	if cached, ok := s.elapsed[key]; ok && time.Now().Before(cached.expiry) {
		s.mu.Unlock()
		return cached.elapsed
	}
	s.mu.Unlock()
	// TCP 连接测试
	start := time.Now()
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(addr.String(), itoa(port)), 5*time.Second)
	elapsed := time.Since(start)
	entry := &elapsedEntry{elapsed: elapsed, expiry: time.Now().Add(5 * time.Minute)}
	if err != nil {
		entry.elapsed = maxDuration
		entry.expiry = time.Now().Add(1 * time.Minute)
	} else {
		conn.Close()
	}
	s.mu.Lock()
	s.elapsed[key] = entry
	s.mu.Unlock()
	return entry.elapsed
}
