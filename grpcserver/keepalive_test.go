package grpcserver

import (
	"testing"
	"time"
)

func TestMinPingInterval(t *testing.T) {
	if got := minPingInterval(5 * time.Minute); got != 20*time.Second {
		t.Fatalf("default server period: %v", got)
	}
	if got := minPingInterval(10 * time.Second); got != 5*time.Second {
		t.Fatalf("short period: %v", got)
	}
}
