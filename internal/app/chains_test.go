package app

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"local/loop/internal/profile"
	"local/loop/internal/testutil"
)

type chainFakeBackend struct {
	failStart bool
	starts    int
	stops     int
}

func (b *chainFakeBackend) Start(context.Context) error {
	b.starts++
	if b.failStart && b.starts == 1 {
		return errors.New("boom")
	}
	return nil
}

func (b *chainFakeBackend) Stop() error {
	b.stops++
	return nil
}

func TestSaveAndDeleteChainLiveReloadAndRollback(t *testing.T) {
	s, core := testutil.CoreStore(t)
	nodes := profile.NodeList{Nodes: []profile.Node{
		{ID: "a", Name: "Relay-A", Outbound: map[string]any{"type": "socks", "server": "127.0.0.1", "server_port": 1080}},
		{ID: "b", Name: "Exit-B", Outbound: map[string]any{"type": "trojan", "server": "example.com", "server_port": 443, "password": "test"}},
	}}
	if err := profile.WriteJSON(filepath.Join(s.Dir, "nodes.json"), nodes); err != nil {
		t.Fatal(err)
	}
	keyA := profile.NodeKey("manual", "a")
	keyB := profile.NodeKey("manual", "b")
	service := NewService(Options{Store: s, CorePath: core})

	// Rollback on start failure keeps running and restores empty chains.
	backend := &chainFakeBackend{failStart: true}
	running, err := service.SaveChain(context.Background(), backend, profile.ProxyChain{Relay: keyA, Exit: keyB}, true)
	if err == nil || !running {
		t.Fatalf("expected rollback error with running=true, got running=%v err=%v", running, err)
	}
	chains, err := s.Chains()
	if err != nil || len(chains) != 0 {
		t.Fatalf("chains.json was not rolled back: %+v %v", chains, err)
	}

	// Successful save while running restarts backend and attaches relay to probe targets.
	backend = &chainFakeBackend{}
	running, err = service.SaveChain(context.Background(), backend, profile.ProxyChain{Relay: keyA, Exit: keyB}, true)
	if err != nil || !running || backend.stops != 1 || backend.starts != 1 {
		t.Fatalf("expected live apply, got running=%v stops=%d starts=%d err=%v", running, backend.stops, backend.starts, err)
	}
	targets, err := service.StrategyProbeTargets(profile.DefaultPolicy)
	if err != nil {
		t.Fatal(err)
	}
	foundRelay := false
	for _, target := range targets {
		if target.Key == keyB {
			if target.RelayKey != keyA || target.RelayOutbound == nil {
				t.Fatalf("expected probe target for Exit-B to carry Relay-A, got %+v", target)
			}
			foundRelay = true
		}
	}
	if !foundRelay {
		t.Fatal("Exit-B missing from StrategyProbeTargets")
	}

	// DeleteChain removes rule and restarts live backend.
	chains, _ = s.Chains()
	if len(chains) != 1 {
		t.Fatalf("expected 1 chain, got %d", len(chains))
	}
	running, err = service.DeleteChain(context.Background(), backend, chains[0].ID, true)
	if err != nil || !running || backend.stops != 2 || backend.starts != 2 {
		t.Fatalf("delete chain failed: running=%v err=%v", running, err)
	}
	chains, _ = s.Chains()
	if len(chains) != 0 {
		t.Fatalf("expected 0 chains after delete, got %d", len(chains))
	}
}
