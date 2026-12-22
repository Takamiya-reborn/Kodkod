package resolver

import (
	"net"
	"sync"
	"time"

	"github.com/miekg/dns"
)

// DnsClient DNS 客户端：优先 dnscrypt，备用TCP DNS
type DnsClient struct {
	mu           sync.Mutex
	dnscrypt     *net.UDPAddr
	fallbacks    []*net.UDPAddr
	stateCache   map[string]bool
	stateExpiry  map[string]time.Time
	lookupCache  map[string]*lookupEntry
	lookupLocks  sync.Map
}

// lookupEntry 一次 DNS 查询的缓存
type lookupEntry struct {
	addresses []net.IP
	expiry    time.Time
}

// NewDnsClient 创建 DNS 客户端
func NewDnsClient(dnscrypt *net.UDPAddr, fallbacks []*net.UDPAddr) *DnsClient {
	return &DnsClient{
		dnscrypt:    dnscrypt,
		fallbacks:   fallbacks,
		stateCache:  make(map[string]bool),
		stateExpiry: make(map[string]time.Time),
		lookupCache: make(map[string]*lookupEntry),
	}
}

// Resolve 解析域名到IP列表
// fastSort 是否按连接速度排序
func (c *DnsClient) Resolve(domain string, port int, fastSort bool) []net.IP {

	seen := make(map[string]bool)
	result := make([]net.IP, 0)
	for _, server := range c.getDnsServers() {
		addresses := c.lookup(server, domain, port, fastSort)
		for _, addr := range addresses {
			addrKey := addr.String()
			if seen[addrKey] {
				continue
			}
			seen[addrKey] = true
			result = append(result, addr)
		}
	}
	return result
}

// itoa 转字符串
func itoa(v int) string {
	s := ""
	for v > 0 {
		s = string(rune('0'+v%10)) + s
		v = v / 10
	}
	return s
}

// getDnsServers 可用的DNS服务器列表
func (c *DnsClient) getDnsServers() []*net.UDPAddr {
	result := make([]*net.UDPAddr, 0)
	if c.dnscrypt != nil {
		// 对齐原版逻辑：dnscrypt 端点重复两次
		result = append(result, c.dnscrypt, c.dnscrypt)
	}
	for _, fb := range c.fallbacks {
		if fb.Port != 53 {
			result = append(result, fb)
			continue
		}
		if c.isDnsAvailable(fb) {
			result = append(result, fb)
		}
	}
	return result
}

// isDnsAvailable DNS 服务器是否可用（TCP连接测试）
func (c *DnsClient) isDnsAvailable(server *net.UDPAddr) bool {
	key := server.String()
	c.mu.Lock()
	if cached, ok := c.stateCache[key]; ok && time.Now().Before(c.stateExpiry[key]) {
		c.mu.Unlock()
		return cached
	}
	c.mu.Unlock()
	conn, err := net.DialTimeout("tcp", server.String(), 2*time.Second)
	available := err == nil
	if conn != nil {
		conn.Close()
	}
	c.mu.Lock()
	c.stateCache[key] = available
	if available {
		c.stateExpiry[key] = time.Now().Add(5 * time.Minute)
	} else {
		c.stateExpiry[key] = time.Now().Add(30 * time.Second)
	}
	c.mu.Unlock()
	return available
}

// lookup 单个DNS服务器查询
func (c *DnsClient) lookup(server *net.UDPAddr, domain string, port int, fastSort bool) []net.IP {
	key := server.String() + "/" + domain + ":" + itoa(port)
	// 单key并发锁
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

	addresses, err := c.lookupCore(server, domain, port)
	expiry := time.Now().Add(30 * time.Second)
	if err != nil {
		addresses = nil
		if isNetworkError(err) {
			expiry = time.Now().Add(10 * time.Minute)
		}
	}
	c.mu.Lock()
	c.lookupCache[key] = &lookupEntry{addresses: addresses, expiry: expiry}
	c.mu.Unlock()
	return addresses
}

// lookupCore 向 DNS 服务器发起查询
func (c *DnsClient) lookupCore(server *net.UDPAddr, domain string, port int) ([]net.IP, error) {
	addresses := make([]net.IP, 0)
	for _, qtype := range []uint16{dns.TypeA, dns.TypeAAAA} {
		addrs, err := c.queryOne(server, domain, qtype)
		if err != nil {
			return nil, err
		}
		addresses = append(addresses, addrs...)
	}
	// 排除回环地址
	filtered := make([]net.IP, 0)
	for _, addr := range addresses {
		if !addr.IsLoopback() {
			filtered = append(filtered, addr)
		}
	}
	return filtered, nil
}

// queryOne 单条 DNS 查询
func (c *DnsClient) queryOne(server *net.UDPAddr, domain string, qtype uint16) ([]net.IP, error) {
	message := new(dns.Msg)
	message.SetQuestion(dns.Fqdn(domain), qtype)
	message.RecursionDesired = true
	client := new(dns.Client)
	client.Net = "udp"
	client.Timeout = 4 * time.Second
	reply, _, err := client.Exchange(message, server.String())
	if err != nil {
		// UDP 失败，尝试 TCP
		client.Net = "tcp"
		reply, _, err = client.Exchange(message, server.String())
		if err != nil {
			return nil, err
		}
	}
	result := make([]net.IP, 0)
	for _, rr := range reply.Answer {
		switch v := rr.(type) {
		case *dns.A:
			result = append(result, v.A)
		case *dns.AAAA:
			result = append(result, v.AAAA)
		}
	}
	return result, nil
}

// isNetworkError 判断是否为网络层错误
func isNetworkError(err error) bool {
	_, isNet := err.(net.Error)
	_, isOp := err.(*net.OpError)
	_, isAddr := err.(*net.AddrError)
	return isNet || isOp || isAddr
}
