package dns

import (
	"net"

	"github.com/miekg/dns"
	"sync"
	"time"
)

// DnsClient 多级解析:DoH+TCP备用
// L1 进程内 DoH（IP 字面量端点，零依赖）
// L2 TCP DNS 备用（TCP 不受 UDP 污染影响）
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

// Resolve 多级解析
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
	dohOK := true
	for _, qtype := range []uint16{1, 28} {
		ips, err := dohQuery(domain, qtype)
		if err != nil {
			dohOK = false
			break
		}
		add(ips)
	}
	if dohOK {
		return result
	}

	// L2 TCP DNS 备用
	for _, server := range c.fallbacks {
		ips := c.lookup(server, domain)
		add(ips)
	}
	return result
}

// lookup TCP备用查询
func (c *DnsClient) lookup(server *net.UDPAddr, domain string) []net.IP {

	key := server.String() + "/" + domain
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

	addresses, err := c.lookupCore(server, domain)
	if err != nil {
		addresses = nil
	}
	c.mu.Lock()
	c.lookupCache[key] = &lookupEntry{addresses: addresses, expiry: time.Now().Add(time.Minute)}
	c.mu.Unlock()
	return addresses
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
