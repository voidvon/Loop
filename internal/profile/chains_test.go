package profile

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func seedChainNodes(t *testing.T, s Store) (keyA, keyB, keyC string) {
	t.Helper()
	nodes := NodeList{Nodes: []Node{
		{ID: "a", Name: "Relay-A", Outbound: map[string]any{"type": "socks", "server": "127.0.0.1", "server_port": 1080}},
		{ID: "b", Name: "Exit-B", Outbound: map[string]any{"type": "trojan", "server": "example.com", "server_port": 443, "password": "secret", "bind_interface": "en0"}},
		{ID: "c", Name: "Exit-C", Outbound: map[string]any{"type": "http", "server": "127.0.0.1", "server_port": 8080}},
	}}
	if err := WriteJSON(filepath.Join(s.Dir, "nodes.json"), nodes); err != nil {
		t.Fatal(err)
	}
	if err := WriteJSON(filepath.Join(s.Dir, "subscriptions.json"), Subscriptions{}); err != nil {
		t.Fatal(err)
	}
	if err := WriteJSON(filepath.Join(s.Dir, "selection.json"), Selection{Source: "manual", Node: "b"}); err != nil {
		t.Fatal(err)
	}
	if err := WriteJSON(filepath.Join(s.Dir, MainConfigName), map[string]any{
		"proxy_ports": map[string]any{"default": 2080, "global": 2081, "global_enabled": false},
		"route":       map[string]any{"final": "proxy"},
	}); err != nil {
		t.Fatal(err)
	}
	return NodeKey("manual", "a"), NodeKey("manual", "b"), NodeKey("manual", "c")
}

func TestChainSaveValidationAndCompilation(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	keyA, keyB, keyC := seedChainNodes(t, s)

	// Self-loop rejected.
	if _, err := s.SaveChain(ProxyChain{Relay: keyA, Exit: keyA}); err == nil {
		t.Fatal("self-loop must fail")
	}

	// Save A -> B.
	saved, err := s.SaveChain(ProxyChain{Relay: keyA, Exit: keyB})
	if err != nil || saved.ID == "" {
		t.Fatalf("save A->B failed: %v", err)
	}

	// Same relay can serve another exit A -> C.
	savedAC, err := s.SaveChain(ProxyChain{Relay: keyA, Exit: keyC})
	if err != nil || savedAC.ID == "" {
		t.Fatalf("fan-out A->C failed: %v", err)
	}

	// Duplicate exit B rejected.
	if _, err := s.SaveChain(ProxyChain{Relay: keyC, Exit: keyB}); err == nil {
		t.Fatal("duplicate exit must fail")
	}

	// Multi-hop (B -> C or C -> A) rejected.
	if err := s.DeleteChain(savedAC.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveChain(ProxyChain{Relay: keyB, Exit: keyC}); err == nil {
		t.Fatal("multi-hop using exit as relay must fail")
	}
	if _, err := s.SaveChain(ProxyChain{Relay: keyC, Exit: keyA}); err == nil {
		t.Fatal("multi-hop using relay as exit must fail")
	}

	// PolicyStates keeps original node count (no extra virtual entries) and marks Exit-B with chain metadata.
	states, err := s.PolicyStates()
	if err != nil {
		t.Fatal(err)
	}
	var available PolicyState
	for _, st := range states {
		if st.Group.Name == DefaultPolicy {
			available = st
		}
	}
	if len(available.Members) != 3 {
		t.Fatalf("expected 3 original members without extra chain entries, got %d", len(available.Members))
	}
	foundB := false
	for _, m := range available.Members {
		if m.Key == keyB {
			foundB = true
			if m.ChainRelay != keyA || m.ChainRelayName != "Relay-A" || m.ChainBroken {
				t.Fatalf("missing chain metadata on Exit-B: %+v", m)
			}
		} else if m.ChainRelay != "" {
			t.Fatalf("unexpected chain metadata on %s: %+v", m.Name, m)
		}
	}
	if !foundB {
		t.Fatal("Exit-B missing from Available")
	}

	// Compiled config wires detour on Exit-B and strips conflicting dial fields.
	compiled, err := s.Compile()
	if err != nil {
		t.Fatal(err)
	}
	outs, _ := compiled["outbounds"].([]any)
	var exitOut map[string]any
	for _, item := range outs {
		out, _ := item.(map[string]any)
		if out["tag"] == keyB {
			exitOut = out
		}
	}
	if exitOut == nil {
		t.Fatal("Exit-B outbound missing")
	}
	if exitOut["detour"] != keyA {
		t.Fatalf("expected detour=%s, got %v", keyA, exitOut["detour"])
	}
	if _, exists := exitOut["bind_interface"]; exists {
		t.Fatal("bind_interface must be removed when detour is set")
	}

	// Verify with sing-box check if installed.
	if core, err := exec.LookPath("sing-box"); err == nil {
		runtimePath := filepath.Join(t.TempDir(), "runtime.json")
		if err := WriteJSON(runtimePath, compiled); err != nil {
			t.Fatal(err)
		}
		if output, err := exec.Command(core, "check", "-c", runtimePath).CombinedOutput(); err != nil {
			t.Fatalf("sing-box check failed: %v\n%s", err, string(output))
		}
	}
}

func TestBrokenChainNeverSilentlyBypassesRelay(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	keyA, keyB, _ := seedChainNodes(t, s)
	if _, err := s.SaveChain(ProxyChain{Relay: keyA, Exit: keyB}); err != nil {
		t.Fatal(err)
	}
	// Delete Relay-A while Exit-B is selected in Available.
	if err := s.DeleteManual("a"); err != nil {
		t.Fatal(err)
	}
	states, err := s.PolicyStates()
	if err != nil {
		t.Fatal(err)
	}
	var available PolicyState
	for _, st := range states {
		if st.Group.Name == DefaultPolicy {
			available = st
		}
	}
	if !strings.Contains(available.Error, "中转节点已失效") {
		t.Fatalf("expected broken chain error on Available, got %q", available.Error)
	}
	if err := s.SelectStrategy(DefaultPolicy, keyB); err == nil {
		t.Fatal("selecting node with broken chain must fail")
	}
	if _, err := s.Compile(); err == nil {
		t.Fatal("compiling when selected node has broken relay must fail instead of bypassing relay")
	}
	// Switching to Exit-C allows compilation while omitting broken Exit-B from outbounds.
	keyC := NodeKey("manual", "c")
	if err := s.SelectStrategy(DefaultPolicy, keyC); err != nil {
		t.Fatalf("selecting healthy Exit-C should succeed: %v", err)
	}
	compiled, err := s.Compile()
	if err != nil {
		t.Fatalf("compile with healthy Exit-C selected should succeed: %v", err)
	}
	for _, item := range compiled["outbounds"].([]any) {
		out, _ := item.(map[string]any)
		if out["tag"] == keyB {
			t.Fatal("broken Exit-B must not be emitted without its relay")
		}
	}
}

func TestSubscriptionUpdateProtectsSelectedChainRelay(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	_, keyB, _ := seedChainNodes(t, s)
	sub := Subscription{
		ID:   "sub1",
		Name: "SubOne",
		Nodes: []Node{
			{ID: "relay1", Name: "Sub-Relay", Outbound: map[string]any{"type": "socks", "server": "127.0.0.1", "server_port": 1081}},
			{ID: "other", Name: "Sub-Other", Outbound: map[string]any{"type": "socks", "server": "127.0.0.1", "server_port": 1082}},
		},
	}
	if err := s.SaveSubscription(sub); err != nil {
		t.Fatal(err)
	}
	relayKey := NodeKey("sub1", "relay1")
	if _, err := s.SaveChain(ProxyChain{Relay: relayKey, Exit: keyB}); err != nil {
		t.Fatal(err)
	}
	// Updating subscription without relay1 must fail while Exit-B is selected.
	sub.Nodes = []Node{sub.Nodes[1]}
	err := s.SaveSubscription(sub)
	if err == nil || !strings.Contains(err.Error(), "中转节点") {
		t.Fatalf("expected relay protection error, got %v", err)
	}
}
