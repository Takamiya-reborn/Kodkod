package dns

import (
	"net"
	"sync"
	"time"

	"github.com/miekg/dns"
)

// 缓存时长, 空结果短缓存防请求风暴
const (
	dohSuccessTTL = 5 * time.Minute
	dohEmptyTTL   = 30 * time.Second
	tcpSuccessTTL = time.Minute
	tcpEmptyTTL   = 15 * time.Second
)

// DnsClient 多级解析: L1 DoH, L2 TCP防污染
type DnsClient struct {
	mu          sync.Mutex
	fallbacks   []*net.UDPAddr
	lookupCache map[string]*lookupEntry
	lookupLocks sync.Map
}

// entry 查询缓存
type lookupEntry struct {
	addresses []net.IP
	expiry    time.Time
}

// NewDnsClient 创建客户端
func NewDnsClient(fallbacks []*net.UDPAddr) *DnsClient {
	return &DnsClient{
		fallbacks:   fallbacks,
		lookupCache: make(map[string]*lookupEntry),
	}
}

// Resolve 多级解析: DoH与TCP备用并行查询合并, 扩大候选池防单边缘黑洞
func (c *DnsClient) Resolve(domain string, port int) []net.IP {
	seen := make(map[string]bool)
	result := make([]net.IP, 0)

	add := func(ips []net.IP) {
		for _, addr := range ips {
			if addr.IsLoopback() || seen[addr.String()] {
				continue
			}
			seen[addr.String()] = true
			result = append(result, addr)
		}
	}

	// L1 进程内 DoH
	add(c.cachedLookup("doh/"+domain,
		func() []net.IP { return c.dohQueryAll(domain) },
		dohSuccessTTL, dohEmptyTTL))

	// L2 TCP DNS 备用, 与DoH结果合并而非仅兜底
	results := make([][]net.IP, len(c.fallbacks))
	var wg sync.WaitGroup
	for i, server := range c.fallbacks {
		wg.Add(1)
		go func(idx int, server *net.UDPAddr) {
			defer wg.Done()
			key := server.String() + "/" + domain
			results[idx] = c.cachedLookup(key,
				func() []net.IP {
					ips, _ := c.lookupCore(server, domain)
					return ips
				},
				tcpSuccessTTL, tcpEmptyTTL)
		}(i, server)
	}
	wg.Wait()
	for _, ips := range results {
		add(ips)
	}
	// IPv6不可达记忆期内剔除AAAA候选, 探测与拨号不再撞无路由黑洞
	return FilterAddresses(result)
}

// ClearCache 清空查询缓存, 强制重新解析
func (c *DnsClient) ClearCache() {
	c.mu.Lock()
	c.lookupCache = make(map[string]*lookupEntry)
	c.mu.Unlock()
}

// cachedLookup 缓存+并发合并, 同key只发一次
func (c *DnsClient) cachedLookup(key string, query func() []net.IP, successTTL time.Duration, emptyTTL time.Duration) []net.IP {
	lock, _ := c.lookupLocks.LoadOrStore(key, &sync.Mutex{})
	mutex := lock.(*sync.Mutex)
	mutex.Lock()
	defer mutex.Unlock()

	c.mu.Lock()
	if cached, ok := c.lookupCache[key]; ok && time.Now().Before(cached.expiry) {
		c.mu.Unlock()
		return cached.addresses
	}
	c.mu.Unlock()

	addresses := query()
	ttl := successTTL
	if len(addresses) == 0 {
		ttl = emptyTTL
	}
	c.mu.Lock()
	c.lookupCache[key] = &lookupEntry{addresses: addresses, expiry: time.Now().Add(ttl)}
	c.mu.Unlock()
	return addresses
}

// dohQueryAll A/AAAA并行查询
func (c *DnsClient) dohQueryAll(domain string) []net.IP {
	results := make([][]net.IP, 2)
	var wg sync.WaitGroup
	for i, qtype := range []uint16{1, 28} {
		wg.Add(1)
		go func(idx int, qt uint16) {
			defer wg.Done()
			if ips, err := dohQuery(domain, qt); err == nil {
				results[idx] = ips
			}
		}(i, qtype)
	}
	wg.Wait()
	result := make([]net.IP, 0)
	for _, ips := range results {
		result = append(result, ips...)
	}
	return result
}

// lookupCore TCP交换
func (c *DnsClient) lookupCore(server *net.UDPAddr, domain string) ([]net.IP, error) {
	result := make([]net.IP, 0)
	for _, qtype := range []uint16{1, 28} {
		ips, err := c.queryOne(server, domain, qtype)
		if err != nil {
			continue
		}
		result = append(result, ips...)
	}
	return result, nil
}

// queryOne TCP 查询
func (c *DnsClient) queryOne(server *net.UDPAddr, domain string, qtype uint16) ([]net.IP, error) {
	message := new(dns.Msg)
	message.SetQuestion(dns.Fqdn(domain), qtype)
	message.RecursionDesired = true
	client := new(dns.Client)
	client.Net = "tcp"
	client.Timeout = 4 * time.Second
	reply, _, err := client.Exchange(message, server.String())
	if err != nil {
		return nil, err
	}
	return extractIPs(reply), nil
}
