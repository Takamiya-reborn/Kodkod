package dns

import (
	"bytes"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/miekg/dns"
)

// DoH端点(IP字面量免引导)
// 多端点并行查询合并结果:同一域名在不同解析商处返回不同CDN边缘,
// 单一来源拿到"黑洞边缘"(TCP可连但请求挂死)时无候选可用,合并后由上层逐个重试
var dohEndpoints = []string{
	"https://223.5.5.5/dns-query",
	"https://1.12.12.12/dns-query",
	"https://120.53.53.53/dns-query",
	"https://1.1.1.1/dns-query",
	"https://8.8.8.8/dns-query",
}

// dohQuery DoH查询(并行所有端点,合并去重)
func dohQuery(domain string, qtype uint16) ([]net.IP, error) {
	// 构造 DNS wireformat 请求
	message := new(dns.Msg)
	message.SetQuestion(dns.Fqdn(domain), qtype)
	message.RecursionDesired = true
	wire, packErr := message.Pack()
	if packErr != nil {
		return nil, packErr
	}

	results := make([][]net.IP, len(dohEndpoints))
	var wg sync.WaitGroup
	for i, endpoint := range dohEndpoints {
		wg.Add(1)
		go func(idx int, ep string) {
			defer wg.Done()
			if ips, err := dohExchange(ep, wire, qtype); err == nil {
				results[idx] = ips
			}
		}(i, endpoint)
	}
	wg.Wait()

	merged := make([]net.IP, 0, len(dohEndpoints)*2)
	seen := make(map[string]bool)
	for _, ips := range results {
		for _, ip := range ips {
			if ip == nil || seen[ip.String()] {
				continue
			}
			seen[ip.String()] = true
			merged = append(merged, ip)
		}
	}
	if len(merged) == 0 {
		return nil, errors.New("all doh endpoints failed")
	}
	return merged, nil
}

// exchange 单端点
func dohExchange(endpoint string, wire []byte, qtype uint16) ([]net.IP, error) {
	httpClient := &http.Client{Timeout: 4 * time.Second}
	request, reqErr := http.NewRequest("POST", endpoint, bytes.NewReader(wire))
	if reqErr != nil {
		return nil, reqErr
	}
	request.Header.Set("Content-Type", "application/dns-message")
	request.Header.Set("Accept", "application/dns-message")

	response, err := httpClient.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return nil, &httpError{Code: response.StatusCode}
	}
	body, ioErr := io.ReadAll(response.Body)
	if ioErr != nil {
		return nil, ioErr
	}

	// 解析响应
	reply := new(dns.Msg)
	if unErr := reply.Unpack(body); unErr != nil {
		return nil, unErr
	}
	return extractIPs(reply), nil
}

// extractIPs 从 DNS 响应提取 IP
func extractIPs(reply *dns.Msg) []net.IP {
	result := make([]net.IP, 0)
	for _, rr := range reply.Answer {
		switch v := rr.(type) {
		case *dns.A:
			result = append(result, v.A)
		case *dns.AAAA:
			result = append(result, v.AAAA)
		}
	}
	return result
}

// httpError 非 200 响应
type httpError struct {
	Code int
}

// Error 实现 error 接口
func (h *httpError) Error() string {
	return "doh status " + strconv.Itoa(h.Code)
}

// itoa 数字转字符串
func itoa(v int) string {
	s := ""
	negative := v < 0
	if negative {
		v = -v
	}
	for v > 0 {
		s = string(rune('0'+v%10)) + s
		v /= 10
	}

	if negative {
		return "-" + s

	}
	return s
}
