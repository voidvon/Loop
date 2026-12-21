package proxy

import (
	"context"
	"os/exec"
	"testing"
)

func TestProbeConfigWiresChainedRelayDetour(t *testing.T) {
	relay := map[string]any{"type": "socks", "server": "127.0.0.1", "server_port": 1080}
	targets := []ProbeTarget{
		{
			Key:           "node-exit-1",
			Outbound:      map[string]any{"type": "trojan", "server": "example.com", "server_port": 443, "password": "pw1", "bind_interface": "en0"},
			RelayKey:      "node-relay-a",
			RelayOutbound: relay,
		},
		{
			Key:           "node-exit-2",
			Outbound:      map[string]any{"type": "trojan", "server": "example.org", "server_port": 443, "password": "pw2"},
			RelayKey:      "node-relay-a",
			RelayOutbound: relay,
		},
	}
	cfg, err := probeConfig(targets, 23456, "secret")
	if err != nil {
		t.Fatal(err)
	}
	outbounds := cfg["outbounds"].([]any)
	// Shared relay should be deduplicated: 1 relay + 2 exits = 3 outbounds.
	if len(outbounds) != 3 {
		t.Fatalf("expected 3 outbounds (1 shared relay + 2 exits), got %d", len(outbounds))
	}
	byTag := map[string]map[string]any{}
	for _, item := range outbounds {
		out := item.(map[string]any)
		byTag[out["tag"].(string)] = out
	}
	if byTag["probe-0"]["detour"] != "probe-relay-0" || byTag["probe-1"]["detour"] != "probe-relay-0" {
		t.Fatalf("exits must detour through deduplicated probe-relay-0: %+v", byTag)
	}
	if _, exists := byTag["probe-0"]["bind_interface"]; exists {
		t.Fatal("conflicting dial field bind_interface must be stripped when detour is set")
	}
	if core, err := exec.LookPath("sing-box"); err == nil {
		if err := CheckConfiguration(context.Background(), core, cfg); err != nil {
			t.Fatalf("sing-box check failed for chained probeConfig: %v", err)
		}
	}
}
