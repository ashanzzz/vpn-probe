package monitor

import (
	"testing"

	"vpn-probe/internal/model"
)

func TestDedupTwoHKInstances(t *testing.T) {
	u1 := "vless://11111111-1111-1111-1111-111111111111@216.236.60.76:25562?encryption=none&security=reality&sni=aws.amazon.com&fp=chrome&pbk=AAAA&sid=01&type=tcp#HK-HKG3-NAT"
	u2 := "vless://22222222-2222-2222-2222-222222222222@216.236.60.76:58640?encryption=none&security=reality&sni=aws.amazon.com&fp=chrome&pbk=BBBB&sid=02&type=tcp#HK-HKG3-NAT-919"
	a := &model.NodeProbeResult{Name: "HK-HKG3-NAT", OriginalURL: u1}
	b := &model.NodeProbeResult{Name: "HK-HKG3-NAT-919", OriginalURL: u2}
	out := deduplicateNodeResults([]*model.NodeProbeResult{a, b})
	if len(out) != 2 {
		t.Fatalf("two different ports on one host must both survive dedupe, got %d", len(out))
	}
	h1, p1, s1 := parseEndpoint(u1)
	h2, p2, s2 := parseEndpoint(u2)
	t.Logf("ep1=%s:%d:%s ep2=%s:%d:%s", h1, p1, s1, h2, p2, s2)
}
