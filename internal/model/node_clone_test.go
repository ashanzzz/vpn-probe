package model

import (
	"testing"
	"time"
)

func TestNodeProbeResultCloneIsDeepCopy(t *testing.T) {
	now := time.Now()
	orig := &NodeProbeResult{
		ID:          "n1",
		NodeID:      "n1",
		Name:        "node-1",
		OriginalURL: "vless://u@1.1.1.1:443#node-1",
		Online:      true,
		LatencyMs:   50,
		TestedAt:    now,
		Segments: []ChainSegmentResult{
			{Name: "seg-1", Role: "transit", Online: true, LatencyMs: 20},
		},
		Diagnostic: &DiagnosticInfo{
			FaultType:       FaultResidentialDirectBlocked,
			AbroadReachable: true,
			TargetIP:        "1.1.1.1",
			TargetPort:      443,
		},
		Split: &SplitInfo{
			ChatGPT: "ok",
			Details: map[string]SplitTargetResult{
				"chatgpt": {Target: "chatgpt", Status: "ok", LatencyMs: 42},
			},
		},
		Speed: &SpeedResult{
			Method:    "vps_30m",
			SpeedMbps: 120.5,
			Score:     95,
		},
		TopologyTrace: []*TopologyHopTrace{
			{HopIndex: 1, Title: "hop-1", LatencyMs: 12, Online: true},
		},
	}

	cloned := orig.Clone()
	if cloned == orig {
		t.Fatal("cloned result must have a distinct top-level pointer")
	}

	// Mutate every nested mutable field on the clone and verify orig is untouched.
	cloned.Diagnostic.FaultType = FaultMachineDown
	cloned.Diagnostic.AbroadReachable = false
	cloned.Split.ChatGPT = "blocked"
	cloned.Split.Details["chatgpt"] = SplitTargetResult{Target: "chatgpt", Status: "blocked"}
	cloned.Speed.SpeedMbps = 0
	cloned.Segments[0].LatencyMs = 999
	cloned.TopologyTrace[0].Online = false

	if orig.Diagnostic.FaultType != FaultResidentialDirectBlocked || !orig.Diagnostic.AbroadReachable {
		t.Fatalf("Diagnostic mutated through clone: %+v", orig.Diagnostic)
	}
	if orig.Split.ChatGPT != "ok" || orig.Split.Details["chatgpt"].Status != "ok" {
		t.Fatalf("Split mutated through clone: %+v", orig.Split)
	}
	if orig.Speed.SpeedMbps != 120.5 {
		t.Fatalf("Speed mutated through clone: %+v", orig.Speed)
	}
	if orig.Segments[0].LatencyMs != 20 {
		t.Fatalf("Segments mutated through clone: %+v", orig.Segments)
	}
	if !orig.TopologyTrace[0].Online {
		t.Fatalf("TopologyTrace mutated through clone: %+v", orig.TopologyTrace[0])
	}

	var nilRes *NodeProbeResult
	if nilRes.Clone() != nil {
		t.Fatal("cloning nil NodeProbeResult must return nil")
	}
}
