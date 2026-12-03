package probe

import (
	"sync"
	"testing"
)

func TestDetectNATRegion_HKG3(t *testing.T) {
	origFn := natGeoLookupFn
	defer func() {
		natGeoLookupMu.Lock()
		natGeoLookupFn = origFn
		natGeoLookupMu.Unlock()
	}()

	var callsMu sync.Mutex
	calls := make([]string, 0, 3)
	natGeoLookupMu.Lock()
	natGeoLookupFn = func(host string) string {
		callsMu.Lock()
		calls = append(calls, host)
		callsMu.Unlock()
		switch host {
		case "203.0.113.76":
			return "HK"
		case "203.0.113.151":
			return "JP"
		case "203.0.113.72":
			return "US"
		default:
			return ""
		}
	}
	natGeoLookupMu.Unlock()

	if got := DetectNATRegion("203.0.113.76", ""); got != "HK" {
		t.Fatalf("DetectNATRegion(203.0.113.76) = %q, want HK", got)
	}
	if got := DetectNATRegion("203.0.113.151", ""); got != "JP" {
		t.Fatalf("DetectNATRegion(203.0.113.151) = %q, want JP", got)
	}
	if got := DetectNATRegion("203.0.113.72", ""); got != "US" {
		t.Fatalf("DetectNATRegion(203.0.113.72) = %q, want US", got)
	}
	// 无标签且 GeoIP 未命中时必须返回 OTHER，不得回退为硬编码地区
	if got := DetectNATRegion("192.0.2.99", ""); got != "OTHER" {
		t.Fatalf("DetectNATRegion unknown host = %q, want OTHER", got)
	}
	// 标签显式携带地区词元时直接命中标签，不再发起 GeoIP 查询
	callsBefore := len(calls)
	if got := DetectNATRegion("192.0.2.99", "HK-HKG3-NAT"); got != "HK" {
		t.Fatalf("DetectNATRegion with HK-HKG3-NAT tag = %q, want HK", got)
	}
	if len(calls) != callsBefore {
		t.Fatalf("expected tag hit to skip GeoIP lookup, got %d extra calls", len(calls)-callsBefore)
	}
}

func TestDetectRegionFromName_HKG3(t *testing.T) {
	if got := DetectRegionFromName("HK-HKG3-NAT", ""); got != "HK" {
		t.Fatalf("DetectRegionFromName(HK-HKG3-NAT) = %q, want HK", got)
	}
}
