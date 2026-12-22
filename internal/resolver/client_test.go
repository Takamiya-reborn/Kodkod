package resolver

import (
	"net"
	"testing"
	"time"
)

func TestResolveByDNSCrypt(t *testing.T) {
	if _, err := net.DialTimeout("udp", "127.0.0.1:5533", 2*time.Second); err != nil {
		t.Skipf("dnscrypt not running: %v", err)
	}
	client := NewDnsClient(&net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 5533}, nil)
	addresses := client.Resolve("api.github.com", 443, false)
	if len(addresses) == 0 {
		t.Fatal("resolve failed to return any address")
	}
	t.Logf("resolved: %v", addresses)
}
