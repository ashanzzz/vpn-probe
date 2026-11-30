package probe

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestShouldRetryProbe(t *testing.T) {
	const port = 34567

	tests := []struct {
		name string
		err  error
		port int
		want bool
	}{
		{"nil error", nil, port, false},
		{"context canceled", context.Canceled, port, false},
		{"context deadline", context.DeadlineExceeded, port, false},
		{
			"local sandbox port refused",
			errors.New("dial tcp 127.0.0.1:34567: connect: connection refused"),
			port,
			true,
		},
		{
			"other port refused is not local sandbox",
			errors.New("dial tcp 127.0.0.1:9999: connect: connection refused"),
			port,
			false,
		},
		{
			"i/o timeout from residential tunnel",
			errors.New("proxyconnect tcp: dial tcp 1.2.3.4:443: i/o timeout"),
			port,
			true,
		},
		{
			"http client timeout",
			errors.New("Get \"https://www.gstatic.com/generate_204\": context deadline exceeded (Client.Timeout exceeded while awaiting headers)"),
			port,
			true,
		},
		{
			"connection reset",
			errors.New("read tcp 127.0.0.1:1234->1.2.3.4:443: connection reset by peer"),
			port,
			true,
		},
		{"unexpected eof", errors.New("unexpected EOF"), port, true},
		{"no route to host", errors.New("dial tcp: no route to host"), port, true},
		{
			"unexpected status code is not retryable",
			errors.New("unexpected status code: 502"),
			port,
			false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := shouldRetryProbe(tt.err, tt.port); got != tt.want {
				t.Fatalf("shouldRetryProbe() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestIsLocalPortRefused(t *testing.T) {
	tests := []struct {
		name string
		err  error
		port int
		want bool
	}{
		{"nil", nil, 1000, false},
		{"match", errors.New("dial tcp 127.0.0.1:1000: connect: connection refused"), 1000, true},
		{"wrong port", errors.New("dial tcp 127.0.0.1:2000: connect: connection refused"), 1000, false},
		{
			"unknown error is excluded",
			errors.New("dial tcp 127.0.0.1:1000: connect: connection refused: unknown error"),
			1000,
			false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isLocalPortRefused(tt.err, tt.port); got != tt.want {
				t.Fatalf("isLocalPortRefused() = %v, want %v", got, tt.want)
			}
		})
	}
}

// CheckOnline 在上下文已取消时不应发起重试，应立即返回。
func TestCheckOnlineStopsOnCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	start := time.Now()
	online, latency, err := CheckOnline(ctx, 1, "https://www.gstatic.com/generate_204", time.Second)
	elapsed := time.Since(start)

	if online {
		t.Fatal("expected offline result for canceled context")
	}
	if latency != 0 {
		t.Fatalf("expected zero latency, got %d", latency)
	}
	if err == nil {
		t.Fatal("expected error for canceled context")
	}
	if elapsed > 200*time.Millisecond {
		t.Fatalf("canceled context should return immediately, took %v", elapsed)
	}
}

func TestEffectiveProbeTimeout(t *testing.T) {
	base := 8 * time.Second

	if got := effectiveProbeTimeout(base, false); got != base {
		t.Fatalf("transit timeout = %v, want %v", got, base)
	}

	wantResi := base + residentialProbeExtraBudget
	if got := effectiveProbeTimeout(base, true); got != wantResi {
		t.Fatalf("residential timeout = %v, want %v", got, wantResi)
	}
}
