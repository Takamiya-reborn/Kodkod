package probe

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// cand 是一个带来源的候选 IP。
type cand struct {
	ip  string
	src string
}

// dohURLs 是 DoH JSON API 端点，并发查询取并集（查不到的自动忽略）。
var dohURLs = []struct {
	url  string
	name string
}{
	{"https://223.5.5.5/resolve?name=%s&type=A", "阿里DoH"},
	{"https://dns.alidns.com/resolve?name=%s&type=A", "阿里DoH"},
	{"https://120.53.53.53/resolve?name=%s&type=A", "DNSPod"},
	{"https://doh.pub/dns-query?name=%s&type=A", "DNSPod"},
	{"https://1.1.1.1/dns-query?name=%s&type=A", "Cloudflare"},
	{"https://cloudflare-dns.com/dns-query?name=%s&type=A", "Cloudflare"},
	{"https://8.8.8.8/resolve?name=%s&type=A", "Google"},
	{"https://dns.google/resolve?name=%s&type=A", "Google"},
}

// candidates 汇总三类候选 IP：DoH 结果、系统 DNS 结果、内置 IP 段采样。
// 本地 DNS 对部分域名有污染，DoH 是获取真实 IP 的主要途径。
func (t *Table) candidates(host string) []cand {
	var cands []cand
	seen := map[string]bool{}
	add := func(cs []cand) {
		for _, c := range cs {
			if c.ip != "" && !seen[c.ip] && len(cands) < maxCandidatesPerHost {
				seen[c.ip] = true
				cands = append(cands, c)
			}
		}
	}
	add(t.dohCandidates(host))
	add(systemDnsCandidates(host))
	add(githubCandidates(host))
	return cands
}

type dohAnswer struct {
	Type int    `json:"type"`
	Data string `json:"data"`
}
type dohResp struct {
	Answer []dohAnswer `json:"Answer"`
}

// dohCandidates 并发查询多个 DoH 服务器，取并集并记录来源。
func (t *Table) dohCandidates(host string) []cand {
	var (
		wg  sync.WaitGroup
		mu  sync.Mutex
		out []cand
	)
	for _, d := range dohURLs {
		wg.Add(1)
		go func(d struct {
			url  string
			name string
		}) {
			defer wg.Done()
			req, err := http.NewRequest("GET",
				fmt.Sprintf(d.url, url.QueryEscape(host)), nil)
			if err != nil {
				return
			}
			req.Header.Set("accept", "application/dns-json")
			resp, err := t.doh.Do(req)
			if err != nil {
				return
			}
			defer resp.Body.Close()
			var r dohResp
			body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
			if err != nil || json.Unmarshal(body, &r) != nil {
				return
			}
			mu.Lock()
			for _, a := range r.Answer {
				if a.Type == 1 {
					if ip := net.ParseIP(a.Data); ip != nil && ip.To4() != nil {
						out = append(out, cand{ip: ip.String(), src: d.name})
					}
				}
			}
			mu.Unlock()
		}(d)
	}
	wg.Wait()
	return out
}

func systemDnsCandidates(host string) []cand {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil
	}
	out := make([]cand, 0, len(addrs))
	for _, a := range addrs {
		if ip4 := a.IP.To4(); ip4 != nil {
			out = append(out, cand{ip: ip4.String(), src: "系统DNS"})
		}
	}
	return out
}

// GitHub 官方发布的 IP 段（api.github.com/meta 的 IPv4 快照）。
// DNS/DoH 全挂时兜底；本地 DNS 对这些域名常被污染。
var githubCoreCIDRs = []string{
	"140.82.112.0/20",
	"143.55.64.0/20",
	"192.30.252.0/22",
}

var githubCoreExtra = []string{
	"20.205.243.166", "20.27.177.113", "20.200.245.247",
	"20.201.28.151", "20.26.156.215", "20.29.33.253",
	"4.160.170.106", "4.208.26.194",
}

// GitHub 静态资源由 Fastly 提供，这几个是长期稳定的 anycast IP。
var githubFastlyIPs = []string{
	"185.199.108.133", "185.199.109.133",
	"185.199.110.133", "185.199.111.133",
}

func isGithubStaticHost(host string) bool {
	// 带点后缀匹配，避免 "evilgithubusercontent.com" 这类拼接域名误入
	return host == "github.io" || strings.HasSuffix(host, ".github.io") ||
		strings.HasSuffix(host, ".githubusercontent.com") ||
		strings.HasSuffix(host, ".githubassets.com")
}

func githubCandidates(host string) []cand {
	if isGithubStaticHost(host) {
		out := make([]cand, 0, len(githubFastlyIPs))
		for _, ip := range githubFastlyIPs {
			out = append(out, cand{ip: ip, src: "内置IP段"})
		}
		return out
	}
	if host == "github.com" || strings.HasSuffix(host, ".github.com") {
		var out []cand
		for _, c := range githubCoreCIDRs {
			for _, ip := range sampleCIDR(c, 5) {
				out = append(out, cand{ip: ip, src: "内置IP段"})
			}
		}
		for _, ip := range githubCoreExtra {
			out = append(out, cand{ip: ip, src: "内置IP段"})
		}
		return out
	}
	return nil
}

// sampleCIDR 在网段内均匀取 n 个 IP 作为探测候选。
func sampleCIDR(cidr string, n int) []string {
	ip, ipnet, err := net.ParseCIDR(cidr)
	if err != nil || n <= 0 {
		return nil
	}
	ip4 := ip.To4()
	if ip4 == nil {
		return nil
	}
	ones, bits := ipnet.Mask.Size()
	hostBits := bits - ones
	if hostBits <= 0 || hostBits > 16 {
		return nil
	}
	total := uint32(1) << uint(hostBits)
	if n > int(total)-2 {
		n = int(total) - 2
	}
	if n <= 0 {
		return nil
	}
	step := (total - 2) / uint32(n)
	base := binary.BigEndian.Uint32(ip4)
	out := make([]string, 0, n)
	for i := 0; i < n; i++ {
		v := base + 2 + uint32(i)*step
		ip := net.IP{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}
		out = append(out, ip.String())
	}
	return out
}
