package dns

import "github.com/Takamiya-reborn/kodkod/internal/log"

import (
	"net"
	"os"
	"sync"
)

// DomainResolver 域名解析器（缓存 + 持久化）
type DomainResolver struct {
	mu        sync.Mutex
	endpoints map[string][]net.IP
	service   *IPAddressService
	path      string
}

// NewDomainResolver 创建域名解析器
func NewDomainResolver(service *IPAddressService, path string) *DomainResolver {
	return &DomainResolver{
		endpoints: make(map[string][]net.IP),
		service:   service,
		path:      path,
	}
}

// Load 从磁盘读取持久化的端点
func (r *DomainResolver) Load() {
	r.mu.Lock()
	defer r.mu.Unlock()
	data, err := os.ReadFile(r.path)
	if err != nil {
		return
	}
	stored, parseErr := decodeStored(data)
	if parseErr != nil {
		return
	}
	for host, port := range stored {
		key := host + ":" + itoa(port)
		if _, ok := r.endpoints[key]; !ok {
			r.endpoints[key] = nil
		}
	}
}

// Resolve 解析域名: 探测过滤后按延迟排序返回可用IP
// 不把测速结果固定进本层缓存: 固定的列表过时后会让传输层长时间拿到死IP
func (r *DomainResolver) Resolve(domain string, port int) []net.IP {
	key := domain + ":" + itoa(port)
	r.mu.Lock()
	_, existed := r.endpoints[key]
	if !existed {
		r.endpoints[key] = nil
	}
	r.mu.Unlock()
	if !existed {
		r.persist()
	}
	return r.service.GetAddresses(domain, port)
}

// Invalidate 清空测速缓存(传输层候选全部失败时调用, 下次解析重新探测)
func (r *DomainResolver) Invalidate() {
	r.service.Invalidate()
}

// persist 保存端点到磁盘
func (r *DomainResolver) persist() {
	r.mu.Lock()
	stored := make(map[string]int)
	for key := range r.endpoints {
		host, portNum := splitKey(key)
		if portNum > 0 {
			stored[host] = portNum
		}
	}
	r.mu.Unlock()
	data, err := encodeStored(stored)
	if err != nil {
		return
	}
	os.WriteFile(r.path, data, 0644)
}

// splitKey 按 "host:port" 分割
func splitKey(key string) (string, int) {
	lastColon := -1
	for i := len(key) - 1; i >= 0; i-- {
		if key[i] == ':' {
			lastColon = i
			break
		}
	}
	if lastColon < 0 {
		return "", 0
	}
	port := 0
	for _, c := range key[lastColon+1:] {
		if c >= '0' && c <= '9' {
			port = port*10 + int(c-'0')
		}
	}
	return key[:lastColon], port
}

// TestSpeed 对所有已记录的端点重新测速
func (r *DomainResolver) TestSpeed() {
	r.mu.Lock()
	keys := make([]string, 0)
	for key := range r.endpoints {
		keys = append(keys, key)
	}
	r.mu.Unlock()
	for _, key := range keys {
		host, port := splitKey(key)
		if port <= 0 {
			continue
		}
		newAddrs := r.service.GetAddresses(host, port)
		r.mu.Lock()
		old := r.endpoints[key]
		r.endpoints[key] = newAddrs
		r.mu.Unlock()
		if changed(old, newAddrs) {
			log.Info("speed test updated %s:%d", host, port)
		}
	}
}

// changed 判断IP列表是否变化
func changed(old []net.IP, new []net.IP) bool {
	if len(old) != len(new) {
		return true
	}
	for i := range old {
		if !old[i].Equal(new[i]) {
			return true
		}
	}
	return false
}
