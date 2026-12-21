package probe

import "testing"

func TestSampleCIDR(t *testing.T) {
	ips := sampleCIDR("140.82.112.0/20", 5)
	if len(ips) != 5 {
		t.Fatalf("want 5 ips, got %d: %v", len(ips), ips)
	}
	seen := map[string]bool{}
	for _, ip := range ips {
		if seen[ip] {
			t.Errorf("duplicate ip %s", ip)
		}
		seen[ip] = true
	}
	if ips := sampleCIDR("192.30.252.0/22", 4); len(ips) != 4 {
		t.Errorf("want 4 ips, got %v", ips)
	}
	if ips := sampleCIDR("not-a-cidr", 4); ips != nil {
		t.Errorf("invalid cidr should return nil, got %v", ips)
	}
	if ips := sampleCIDR("10.0.0.5/32", 4); ips != nil {
		t.Errorf("/32 should return nil, got %v", ips)
	}
}
