package dns

import (
	"testing"

	"github.com/miekg/dns"
)

func TestDohQueryA(t *testing.T) {
	ips, err := dohQuery("github.com", 1)
	if err != nil {
		t.Fatalf("doh failed: %v", err)
	}
	if len(ips) == 0 {
		// 调试原始响应
		message := new(dns.Msg)
		message.SetQuestion(dns.Fqdn("github.com"), 1)
		message.RecursionDesired = true
		wire, _ := message.Pack()
		for _, ep := range dohEndpoints {
			reply, e := dohExchange(ep, wire, 1)
			t.Logf("ep=%s reply=%v err=%v", ep, reply != nil, e)
		}
		t.Fatal("no ips")
	}
	t.Logf("github.com: %v", ips)
}

// TestDohQuerySteamStore 验证多端点并行合并:同一域名应从多个解析商拿到多个CDN边缘候选
func TestDohQuerySteamStore(t *testing.T) {
	ips, err := dohQuery("store.steampowered.com", 1)
	if err != nil {
		t.Fatalf("doh failed: %v", err)
	}
	if len(ips) < 2 {
		t.Fatalf("expected merged candidates from multiple endpoints, got %d: %v", len(ips), ips)
	}
	t.Logf("store.steampowered.com merged: %v", ips)
}
