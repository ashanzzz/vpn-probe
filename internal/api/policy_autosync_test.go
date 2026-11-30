package api

import "testing"

func TestFingerprintMembersStableUnderOrder(t *testing.T) {
	a := map[string][]string{
		"q/自建-线路机": {"HK-HKG3-NAT", "US-ACCK-4837"},
		"q/自建-送中":  {},
	}
	b := map[string][]string{
		"q/自建-送中":  {},
		"q/自建-线路机": {"US-ACCK-4837", "HK-HKG3-NAT"},
	}
	if fingerprintMembers(a) != fingerprintMembers(b) {
		t.Fatalf("fingerprint must not depend on member order: %s vs %s", fingerprintMembers(a), fingerprintMembers(b))
	}
}

func TestFingerprintMembersChangesWhenNodeAdded(t *testing.T) {
	before := map[string][]string{
		"q/自建-线路机": {"HK-HKG3-NAT", "US-ACCK-4837", "JP-AKILE-IIJ", "JP-ACCK-SB"},
	}
	after := map[string][]string{
		"q/自建-线路机": {"HK-HKG3-NAT", "HK-HKG3-NAT-919", "US-ACCK-4837", "JP-AKILE-IIJ", "JP-ACCK-SB"},
	}
	if fingerprintMembers(before) == fingerprintMembers(after) {
		t.Fatal("adding a node to a group must change the fingerprint, otherwise drift is never detected")
	}
}

func TestFingerprintMembersDistinguishesGroupsAndProfiles(t *testing.T) {
	base := map[string][]string{"q/自建-线路机": {"A"}}
	moved := map[string][]string{"q/自建-不送中": {"A"}}
	if fingerprintMembers(base) == fingerprintMembers(moved) {
		t.Fatal("same members under a different group name must not collide")
	}
	otherProfile := map[string][]string{"ashan/自建-线路机": {"A"}}
	if fingerprintMembers(base) == fingerprintMembers(otherProfile) {
		t.Fatal("same members under a different profile must not collide")
	}
}

func TestFingerprintEmpty(t *testing.T) {
	if fingerprintMembers(nil) != fingerprintMembers(map[string][]string{}) {
		t.Fatal("nil and empty maps must produce the same fingerprint")
	}
}

func TestPolicyStateRoundTrip(t *testing.T) {
	t.Setenv("VPN_PROBE_POLICY_STATE", t.TempDir()+"/state.json")
	s := &APIServer{}
	if got := s.loadPolicyState(); got.Published != "" || got.Requested != "" {
		t.Fatalf("expected empty state for missing file, got %+v", got)
	}
	s.savePolicyState(policySyncState{Published: "abc", Requested: "def"})
	got := s.loadPolicyState()
	if got.Published != "abc" || got.Requested != "def" || got.UpdatedAt == "" {
		t.Fatalf("state did not round-trip: %+v", got)
	}
}

func TestFingerprintIgnoresChainKind(t *testing.T) {
	// 链式原子逐轮抖动，不能进指纹；这里只验证指纹函数本身对「同名不同 kind」不敏感的前提假设：
	// collectPolicyMembers 已过滤 chain，故两个集合只由 transit/residential 构成。
	a := map[string][]string{"q/自建-线路机": {"HK-HKG3-NAT", "HK-HKG3-NAT-919"}}
	b := map[string][]string{"q/自建-线路机": {"HK-HKG3-NAT-919", "HK-HKG3-NAT"}}
	if fingerprintMembers(a) != fingerprintMembers(b) {
		t.Fatal("transit set is order-insensitive; chain flapping must not change this")
	}
}
