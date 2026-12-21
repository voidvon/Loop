package desktop

import (
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"local/loop/internal/app"
	"local/loop/internal/profile"
	"local/loop/internal/testutil"
)

func TestChainsSidebarPageAndStrategyBadge(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	a.Settings().SetTheme(newClientTheme())
	w := a.NewWindow("chains")
	s := testutil.NewStore(t)
	nodes := profile.NodeList{Nodes: []profile.Node{
		{ID: "a", Name: "Relay-A", Outbound: map[string]any{"type": "http", "server": "127.0.0.1", "server_port": 8080}},
		{ID: "b", Name: "Exit-B", Outbound: map[string]any{"type": "hysteria2", "server": "example.com", "server_port": 443, "password": "pw"}},
		{ID: "c", Name: "Exit-C", Outbound: map[string]any{"type": "trojan", "server": "example.org", "server_port": 443, "password": "pw"}},
	}}
	if err := profile.WriteJSON(filepath.Join(s.Dir, "nodes.json"), nodes); err != nil {
		t.Fatal(err)
	}
	keyA := profile.NodeKey("manual", "a")
	keyB := profile.NodeKey("manual", "b")
	keyC := profile.NodeKey("manual", "c")
	if _, err := s.SaveChain(profile.ProxyChain{Relay: keyA, Exit: keyB}); err != nil {
		t.Fatal(err)
	}

	service := app.NewService(app.Options{Store: s})
	shell := newDesktopShell(w, service, nil, widget.NewLabel("未连接"), widget.NewButton("启动", nil), func() bool { return false }, func(profile.Mode) {}, func(bool) {})
	defer shell.documents.Close()
	defer shell.chainsPane.Close()
	w.SetContent(shell.root)
	w.Resize(fyne.NewSize(1120, 760))

	// Sidebar has the new Chains entry and switches to it.
	if shell.navigation[pageChains] == nil || shell.navigation[pageChains].Text != "链式代理" {
		t.Fatalf("missing sidebar entry for chains page")
	}
	shell.selectPage(pageChains)
	if shell.current != pageChains || len(shell.chainsPane.chains) != 1 || shell.chainsPane.empty.Visible() {
		t.Fatalf("chains page failed to load configured chain")
	}
	if !strings.Contains(shell.chainsPane.summary.Text, "1 条链式代理") {
		t.Fatalf("unexpected chains summary: %q", shell.chainsPane.summary.Text)
	}

	// Strategy page shows original members (no extra virtual entries) and labels Exit-B as chained.
	shell.selectPage(pagePolicy)
	state := shell.strategies.state()
	if state == nil || len(state.Members) != 3 {
		t.Fatalf("expected 3 original members in Available, got %+v", state)
	}
	var memberB profile.PolicyMember
	for _, m := range state.Members {
		if m.Key == keyB {
			memberB = m
		}
	}
	if detail := strategyMemberDetail(memberB); detail != "链式 · Relay-A" {
		t.Fatalf("expected chained detail on strategy card, got %q", detail)
	}
	if bg := strategyMemberBadgeBg(memberB); bg != colorBadgeProxy {
		t.Fatalf("expected proxy badge background for chained member, got %q", bg)
	}

	// Editor prevents duplicate exit / multi-hop and warns on UDP-over-HTTP.
	editor := newChainEditor(shell.chainsPane, nil)
	disabledRelay := editor.disabledNodes(true)
	if _, blocked := disabledRelay[keyB]; !blocked {
		t.Fatal("existing exit must be disabled as relay candidate")
	}
	disabledExit := editor.disabledNodes(false)
	if _, blocked := disabledExit[keyB]; !blocked {
		t.Fatal("already chained exit must be disabled")
	}
	if _, blocked := disabledExit[keyA]; !blocked {
		t.Fatal("existing relay must be disabled as exit candidate")
	}
	if _, blocked := disabledExit[keyC]; blocked {
		t.Fatal("unused node C should be selectable as exit")
	}

	editor.relayKey, editor.exitKey = keyA, keyB
	editor.refreshSelection()
	if !editor.warning.Visible() || !strings.Contains(editor.warning.Text, "UDP") {
		t.Fatal("expected UDP-over-HTTP compatibility warning")
	}
}
