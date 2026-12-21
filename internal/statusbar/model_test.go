package statusbar

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"local/loop/internal/app"
	"local/loop/internal/profile"
)

func TestNativeMenuPoliciesAndOperationState(t *testing.T) {
	state := State{Mode: profile.ModeRule, Preferences: app.DefaultTrayPreferences(), Policies: []profile.PolicyState{
		{Group: profile.PolicyGroup{Name: "Available"}, Selected: "node-a", Members: []profile.PolicyMember{{Key: "node-a", Name: "A"}, {Key: "node-b", Name: "B"}}},
		{Group: profile.PolicyGroup{Name: "YouTube"}, Selected: "Available", Members: []profile.PolicyMember{{Key: "Available", Name: "Available", IsGroup: true}, {Key: "US", Name: "US", IsGroup: true}}},
		{Group: profile.PolicyGroup{Name: "US"}, Error: "empty"},
	}}
	items := Model(state)
	if items[0].Action.Enabled == nil || !*items[0].Action.Enabled || items[0].Checked {
		t.Fatal("disconnected toggle action")
	}
	if len(items) != 8 || len(items[2].Children) != 4 || !items[2].Children[2].Checked {
		t.Fatal("policy list missing selections", items)
	}
	if !items[3].Children[2].Enabled || items[3].Children[3].Enabled {
		t.Fatal("invalid group reference can be selected")
	}
	if action := items[2].Children[3].Action; action.Group != "Available" || action.Key != "node-b" {
		t.Fatal("node identity lost")
	}
	state.Running = true
	state.Busy = true
	items = Model(state)
	if items[0].Enabled || *items[0].Action.Enabled || !items[0].Checked || items[2].Children[0].Enabled {
		t.Fatal("busy state failed to lock mutations")
	}
	state.Preferences.ShowPolicies = false
	items = Model(state)
	if len(items) != 4 || items[2].Action.Action != "show_ui" || items[3].Action.Action != "shutdown" {
		t.Fatal("preferences removed core actions")
	}
	data := encode(state)
	var model map[string]any
	if err := json.Unmarshal(data, &model); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "node-a") {
		t.Fatal("hidden policies remain in native model")
	}
}

func TestPolicyMenuLatencyActionAndResults(t *testing.T) {
	state := State{Preferences: app.DefaultTrayPreferences(), Policies: []profile.PolicyState{
		{Group: profile.PolicyGroup{Name: "Nodes"}, Selected: "node-a", Members: []profile.PolicyMember{
			{Key: "node-a", Name: "A", Detail: "本地节点"}, {Key: "node-b", Name: "B"}, profile.BuiltinMember("direct"),
		}},
		{Group: profile.PolicyGroup{Name: "Nested"}, Selected: "Nodes", Members: []profile.PolicyMember{{Key: "Nodes", Name: "Nodes", IsGroup: true}}},
		{Group: profile.PolicyGroup{Name: "Empty"}, Error: "empty"},
		{Group: profile.PolicyGroup{Name: "Builtin"}, Selected: "direct", Members: []profile.PolicyMember{profile.BuiltinMember("direct"), profile.BuiltinMember("reject")}},
		{Group: profile.PolicyGroup{Name: "Builtin ref"}, Selected: "Builtin", Members: []profile.PolicyMember{{Key: "Builtin", Name: "Builtin", IsGroup: true}}},
	}}
	items := Model(state)
	children := items[2].Children
	if speed := children[0]; speed.Label != "测速" || !speed.Enabled || speed.Action.Action != "measure_latencies" || speed.Action.Group != "Nodes" || len(speed.Action.Targets) != 0 || !children[1].Separator {
		t.Fatal("missing group-scoped measurement at top of submenu", children)
	}
	for _, index := range []int{4, 5, 6} {
		if items[index].Children[0].Enabled {
			t.Fatal("empty or built-in-only group allowed a probe", items[index])
		}
	}
	if items[4].Children[2].Label != "暂无可用节点" {
		t.Fatal("empty group lost its placeholder")
	}
	for _, tc := range []struct {
		value app.LatencyValue
		label string
	}{
		{app.LatencyValue{Duration: 68 * time.Millisecond}, "68 ms"},
		{app.LatencyValue{Duration: time.Microsecond}, "1 ms"},
		{app.LatencyValue{Error: "deadline", Timeout: true}, "超时"},
		{app.LatencyValue{Error: "cancelled", Cancelled: true}, "已取消"},
		{app.LatencyValue{Error: "failure"}, "失败"},
	} {
		tc.value.Key = "node-a"
		state.Latency = &app.LatencyProgress{Results: []app.LatencyValue{tc.value}}
		items = Model(state)
		if items[2].Children[2].Label != "A · 本地节点 · "+tc.label || !items[2].Children[2].Checked || items[3].Children[2].Label != "策略 · Nodes · "+tc.label {
			t.Fatal("node or selected group leaf lost its measurement", items)
		}
		if items[2].Children[4].Label != "DIRECT · 直连" {
			t.Fatal("built-in received a measurement")
		}
	}
	state.Busy = true
	state.Latency.Group, state.Latency.Pending = "Nodes", []string{"node-a", "node-b"}
	items = Model(state)
	if !items[2].Enabled || items[2].Children[0].Enabled || items[2].Children[0].Label != "测速中…" || items[2].Children[2].Enabled || !strings.HasSuffix(items[2].Children[2].Label, " · 测速中…") {
		t.Fatal("probe progress is unreadable or actions remain enabled", items[2])
	}
	state.Closing = true
	if Model(state)[2].Enabled {
		t.Fatal("closing menu allowed interaction")
	}
}

func TestPolicyMenuShowsChainBadgeAndDisablesBrokenChain(t *testing.T) {
	state := State{Preferences: app.DefaultTrayPreferences(), Policies: []profile.PolicyState{
		{Group: profile.PolicyGroup{Name: "Available"}, Selected: "node-b", Members: []profile.PolicyMember{
			{Key: "node-a", Name: "Relay-A", Detail: "本地节点"},
			{Key: "node-b", Name: "Exit-B", Detail: "本地节点", ChainRelay: "node-a", ChainRelayName: "Relay-A"},
			{Key: "node-c", Name: "Exit-C", Detail: "本地节点", ChainRelay: "node-missing", ChainBroken: true},
		}},
	}}
	items := Model(state)
	group := items[2]
	if !strings.Contains(group.Label, "Exit-B（链式）") {
		t.Fatalf("expected group header to indicate chained selection, got %q", group.Label)
	}
	if !strings.Contains(group.Children[3].Label, "链式(Relay-A)") || !group.Children[3].Enabled {
		t.Fatalf("expected chained exit label and enabled state, got %+v", group.Children[3])
	}
	if !strings.Contains(group.Children[4].Label, "链式失效") || group.Children[4].Enabled {
		t.Fatalf("expected broken chain to be disabled and labeled, got %+v", group.Children[4])
	}
}
