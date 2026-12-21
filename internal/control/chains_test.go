package control

import (
	"context"
	"path/filepath"
	"testing"

	"local/loop/internal/app"
	"local/loop/internal/profile"
	"local/loop/internal/testutil"
)

func TestSaveAndDeleteChainAcrossRPCUpdatesSnapshotPolicies(t *testing.T) {
	s, core := testutil.CoreStore(t)
	nodes := profile.NodeList{Nodes: []profile.Node{
		{ID: "a", Name: "Relay-A", Outbound: map[string]any{"type": "socks", "server": "127.0.0.1", "server_port": 1080}},
		{ID: "b", Name: "Exit-B", Outbound: map[string]any{"type": "trojan", "server": "example.com", "server_port": 443, "password": "test"}},
	}}
	if err := profile.WriteJSON(filepath.Join(s.Dir, "nodes.json"), nodes); err != nil {
		t.Fatal(err)
	}
	backend := &testBackend{running: true}
	c := NewWithBackend(app.NewService(app.Options{Store: s, CorePath: core, StateDir: t.TempDir()}), backend)
	client, _ := startTestServer(t, c)

	keyA := profile.NodeKey("manual", "a")
	keyB := profile.NodeKey("manual", "b")
	env, err := client.Action(context.Background(), app.Operation{
		Action: "save_chain",
		Chain:  &profile.ProxyChain{Relay: keyA, Exit: keyB},
	})
	if err != nil || !env.Status.Running || !env.Result.Running {
		t.Fatalf("save_chain RPC failed: %+v %v", env, err)
	}

	// Snapshot.Policies must expose chain metadata on Exit-B.
	var exitMember profile.PolicyMember
	for _, st := range env.Status.Policies {
		if st.Group.Name == profile.DefaultPolicy {
			for _, m := range st.Members {
				if m.Key == keyB {
					exitMember = m
				}
			}
		}
	}
	if exitMember.ChainRelay != keyA || exitMember.ChainRelayName != "Relay-A" || exitMember.ChainBroken {
		t.Fatalf("snapshot policy member missing chain badge data: %+v", exitMember)
	}

	chains, err := s.Chains()
	if err != nil || len(chains) != 1 {
		t.Fatalf("expected 1 persisted chain, got %d %v", len(chains), err)
	}
	env, err = client.Action(context.Background(), app.Operation{Action: "delete_chain", ID: chains[0].ID})
	if err != nil || !env.Status.Running {
		t.Fatalf("delete_chain RPC failed: %+v %v", env, err)
	}
	for _, st := range env.Status.Policies {
		if st.Group.Name == profile.DefaultPolicy {
			for _, m := range st.Members {
				if m.Key == keyB && m.ChainRelay != "" {
					t.Fatalf("chain badge should be cleared after delete: %+v", m)
				}
			}
		}
	}
}
