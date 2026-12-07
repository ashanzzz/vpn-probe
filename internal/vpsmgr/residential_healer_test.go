package vpsmgr

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"vpn-probe/internal/model"
)

func makeResidentialProbeResults(hostIP string, port int, directBlockedCount, onlineCount, tunnelOfflineCount int) []*model.NodeProbeResult {
	var out []*model.NodeProbeResult
	idx := 0
	for i := 0; i < directBlockedCount; i++ {
		idx++
		out = append(out, &model.NodeProbeResult{
			Name:        fmt.Sprintf("US-Resi-%d", idx),
			OriginalURL: fmt.Sprintf("vless://00000000-0000-0000-0000-0000000000%02d@%s:%d?security=reality#US-%d", idx, hostIP, port, idx),
			NodeType:    "residential",
			Online:      false,
			Diagnostic: &model.DiagnosticInfo{
				FaultType:         model.FaultResidentialDirectBlocked,
				DomesticPing:      true,
				DomesticReachable: false,
				AbroadReachable:   true,
			},
		})
	}
	for i := 0; i < onlineCount; i++ {
		idx++
		out = append(out, &model.NodeProbeResult{
			Name:        fmt.Sprintf("JP-Resi-%d", idx),
			OriginalURL: fmt.Sprintf("vless://00000000-0000-0000-0000-0000000000%02d@%s:%d?security=reality#JP-%d", idx, hostIP, port, idx),
			NodeType:    "residential",
			Online:      true,
		})
	}
	for i := 0; i < tunnelOfflineCount; i++ {
		idx++
		out = append(out, &model.NodeProbeResult{
			Name:        fmt.Sprintf("HK-Resi-%d", idx),
			OriginalURL: fmt.Sprintf("vless://00000000-0000-0000-0000-0000000000%02d@%s:%d?security=reality#HK-%d", idx, hostIP, port, idx),
			NodeType:    "residential",
			Online:      false,
			Diagnostic: &model.DiagnosticInfo{
				FaultType:         model.FaultResidentialTunnelOffline,
				DomesticPing:      false,
				DomesticReachable: false,
				AbroadReachable:   false,
			},
		})
	}
	return out
}

func TestEvaluateResidentialGatewayHeal_RepublishesAndCoolsDown(t *testing.T) {
	var republishCalls atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/auth/login":
			_ = json.NewEncoder(w).Encode(map[string]any{"token": "test-tok"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/lazycat/ports":
			_ = json.NewEncoder(w).Encode(HubPortsResponse{
				HostPublicIP: "167.104.167.151",
				PortLimit:    10,
				Ports: []HubPortMapping{
					{ID: 54107, Protocol: "tcp", PrivatePort: 10020, PublicPort: 32394, Remark: "lazycat-multi-egress"},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/lazycat/ports/republish":
			republishCalls.Add(1)
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if int(body["private_port"].(float64)) != 10020 || int(body["old_public_port"].(float64)) != 32394 {
				t.Errorf("unexpected republish payload: %+v", body)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"new_public_port": 38888,
				"new_mapping_id":  55001,
			})
		default:
			http.Error(w, "not found "+r.URL.Path, http.StatusNotFound)
		}
	}))
	defer ts.Close()

	det := NewDetector(nil)
	det.SetHubClient(NewHubClient(ts.URL, "admin", "pass"))
	det.SetHubExecutor(func(ctx context.Context, instanceID, cmd string, timeout time.Duration) (string, error) {
		return "SVC:lazycat-multi-egress: * status: started \nLISTEN:1\n", nil
	})

	mgr := &Manager{detector: det}
	healedCalled := 0
	probedURL := ""

	// 1. 0 healthy transits must NEVER heal
	if mgr.EvaluateResidentialGatewayHeal(context.Background(), ResidentialGatewayHealInput{
		InstanceID:          "11433",
		HealthyTransitCount: 0,
		Results:             makeResidentialProbeResults("167.104.167.151", 32394, 12, 0, 0),
	}, nil, nil) {
		t.Fatal("must not heal when HealthyTransitCount == 0")
	}

	// 2. Only 9/12 FaultResidentialDirectBlocked must NOT trigger (< 10/12)
	if mgr.EvaluateResidentialGatewayHeal(context.Background(), ResidentialGatewayHealInput{
		InstanceID:          "11433",
		HealthyTransitCount: 2,
		Results:             makeResidentialProbeResults("167.104.167.151", 32394, 9, 0, 3),
	}, nil, nil) {
		t.Fatal("must not heal when only 9/12 nodes are FaultResidentialDirectBlocked")
	}

	// 3. 11/12 FaultResidentialDirectBlocked + 1 tunnel offline + HealthyTransitCount >= 1 + LISTEN:1 -> republish & verify
	ok := mgr.EvaluateResidentialGatewayHeal(context.Background(), ResidentialGatewayHealInput{
		InstanceID:          "11433",
		HealthyTransitCount: 3,
		Results:             makeResidentialProbeResults("167.104.167.151", 32394, 11, 0, 1),
	}, func(ctx context.Context, link string) *model.NodeProbeResult {
		probedURL = link
		return &model.NodeProbeResult{Online: true}
	}, func(ctx context.Context) {
		healedCalled++
	})
	if !ok {
		t.Fatalf("expected residential gateway heal to succeed, status=%+v", mgr.GetResidentialHealStatus())
	}
	if republishCalls.Load() != 1 || healedCalled != 1 {
		t.Fatalf("expected 1 republish + 1 onHealed callback, got republish=%d healed=%d", republishCalls.Load(), healedCalled)
	}
	if probedURL == "" || !containsPort(probedURL, "38888") {
		t.Fatalf("expected ProbeOne to verify new public port 38888, got %q", probedURL)
	}

	// 4. Second evaluation within 15m cooldown must be skipped without hitting republish
	ok2 := mgr.EvaluateResidentialGatewayHeal(context.Background(), ResidentialGatewayHealInput{
		InstanceID:          "11433",
		HealthyTransitCount: 3,
		Results:             makeResidentialProbeResults("167.104.167.151", 38888, 12, 0, 0),
	}, nil, nil)
	if ok2 || republishCalls.Load() != 1 {
		t.Fatalf("expected cooldown to skip second heal (republishCalls=%d)", republishCalls.Load())
	}
	if st := mgr.GetResidentialHealStatus(); st.LastAction != "cooldown_skipped" {
		t.Fatalf("expected LastAction=cooldown_skipped, got %+v", st)
	}
}

func TestEvaluateResidentialGatewayHeal_AbortsNATRepublishWhenNotListening(t *testing.T) {
	var republishCalls atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/auth/login":
			_ = json.NewEncoder(w).Encode(map[string]any{"token": "test-tok"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/lazycat/ports":
			_ = json.NewEncoder(w).Encode(HubPortsResponse{
				HostPublicIP: "167.104.167.151",
				Ports: []HubPortMapping{
					{ID: 54107, Protocol: "tcp", PrivatePort: 10020, PublicPort: 32394, Remark: "lazycat-multi-egress"},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/lazycat/ports/republish":
			republishCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"new_public_port": 38888})
		}
	}))
	defer ts.Close()

	det := NewDetector(nil)
	det.SetHubClient(NewHubClient(ts.URL, "admin", "pass"))
	execCalls := 0
	det.SetHubExecutor(func(ctx context.Context, instanceID, cmd string, timeout time.Duration) (string, error) {
		execCalls++
		if execCalls == 1 {
			return "SVC:lazycat-multi-egress: * status: stopped\nLISTEN:0\n", nil
		}
		return "1\n", nil // service restart succeeded
	})

	mgr := &Manager{detector: det}
	onHealed := 0
	ok := mgr.EvaluateResidentialGatewayHeal(context.Background(), ResidentialGatewayHealInput{
		InstanceID:          "11433",
		HealthyTransitCount: 2,
		Results:             makeResidentialProbeResults("167.104.167.151", 32394, 12, 0, 0),
	}, nil, func(ctx context.Context) {
		onHealed++
	})
	if ok || republishCalls.Load() != 0 {
		t.Fatalf("must NOT republish NAT port when LISTEN=0 (republishCalls=%d)", republishCalls.Load())
	}
	if onHealed != 1 || mgr.GetResidentialHealStatus().LastAction != "service_restarted" {
		t.Fatalf("expected service_restarted + refresh trigger, status=%+v", mgr.GetResidentialHealStatus())
	}
}

func containsPort(rawURL, port string) bool {
	return len(rawURL) > 0 && (func() bool { return stringContains(rawURL, ":"+port) })()
}

func stringContains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
