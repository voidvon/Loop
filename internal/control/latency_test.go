package control

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"local/loop/internal/app"
	"local/loop/internal/profile"
	"local/loop/internal/proxy"
)

type latencyRemoteFunc func(context.Context, app.Operation) (app.OperationResult, error)

func (f latencyRemoteFunc) Execute(ctx context.Context, operation app.Operation) (app.OperationResult, error) {
	return f(ctx, operation)
}

func TestGroupLatencyProgressAndSavedSelection(t *testing.T) {
	for _, running := range []bool{false, true} {
		t.Run(map[bool]string{false: "disconnected", true: "connected"}[running], func(t *testing.T) {
			backend := &testBackend{running: running}
			c := newTestController(t, backend)
			t.Cleanup(c.cancel)
			key := profile.NodeKey("manual", "a")
			before, err := os.ReadFile(filepath.Join(c.Service.Store.Dir, "selection.json"))
			if err != nil {
				t.Fatal(err)
			}
			c.state.Latency = &app.LatencyProgress{Results: []app.LatencyValue{{Key: "other", Duration: time.Second}, {Key: key, Duration: time.Second}}}
			entered, release := make(chan app.Operation, 1), make(chan struct{})
			defer close(release)
			c.Service.Remote = latencyRemoteFunc(func(ctx context.Context, request app.Operation) (app.OperationResult, error) {
				entered <- request
				select {
				case <-release:
				case <-ctx.Done():
					return app.OperationResult{}, ctx.Err()
				}
				return app.OperationResult{Latencies: []app.LatencyValue{{Key: key, Duration: 68 * time.Millisecond}}}, nil
			})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				// A group request resolves the actual saved nodes, ignoring any
				// supplied outbound configuration.
				_, err := c.Execute(ctx, app.Operation{Action: "measure_latencies", Group: "YouTube", Targets: []proxy.ProbeTarget{{Key: "injected"}}})
				done <- err
			}()
			select {
			case request := <-entered:
				if len(request.Targets) != 1 || request.Targets[0].Key != key || request.Targets[0].Outbound["password"] != "test" {
					t.Fatal("group failed to resolve and deduplicate saved leaves", request)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("probe did not start")
			}
			pending := c.Snapshot()
			if !pending.Busy || pending.Latency.Group != "YouTube" || !slices.Equal(pending.Latency.Pending, []string{key}) || len(pending.Latency.Results) != 1 || pending.Latency.Results[0].Key != "other" {
				t.Fatal("missing pending nodes or stale result retained", pending.Latency)
			}
			encoded, err := json.Marshal(pending)
			if err != nil || bytes.Contains(encoded, []byte("password")) || bytes.Contains(encoded, []byte("example.com")) {
				t.Fatal("latency status exposed outbound credentials", err)
			}
			if _, err := c.Execute(context.Background(), app.Operation{Action: "select_policy", Group: "Available", Key: key}); !errors.Is(err, ErrBusy) {
				t.Fatal("probe did not serialize mutations", err)
			}
			release <- struct{}{}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			finished := c.Snapshot()
			if finished.Busy || finished.Running != running || len(finished.Latency.Pending) != 0 || len(finished.Latency.Results) != 2 || finished.Latency.Results[1].Duration != 68*time.Millisecond {
				t.Fatal("missing final results or changed connection", finished)
			}
			if len(pending.Latency.Pending) != 1 || len(pending.Latency.Results) != 1 {
				t.Fatal("published snapshot was mutated")
			}
			after, err := os.ReadFile(filepath.Join(c.Service.Store.Dir, "selection.json"))
			if err != nil || !bytes.Equal(before, after) {
				t.Fatal("probe changed saved node choice", err)
			}
			if starts, stops := backend.counts(); starts != 0 || stops != 0 {
				t.Fatal("probe restarted the proxy", starts, stops)
			}
		})
	}
}

func TestLatencyFailureClearsPendingAndPreservesCoreExit(t *testing.T) {
	for _, probeErr := range []error{context.Canceled, context.DeadlineExceeded, errors.New("startup failed")} {
		t.Run(probeErr.Error(), func(t *testing.T) {
			c := newTestController(t, &testBackend{running: true})
			t.Cleanup(c.cancel)
			c.Service.Remote = latencyRemoteFunc(func(context.Context, app.Operation) (app.OperationResult, error) {
				// Simulate the active proxy exiting while the isolated probe runs.
				c.mu.Lock()
				c.state.Running, c.state.Error = false, "active core exited"
				c.mu.Unlock()
				return app.OperationResult{}, probeErr
			})
			_, err := c.Execute(context.Background(), app.Operation{Action: "measure_latencies", Group: "Available"})
			if !errors.Is(err, probeErr) {
				t.Fatal("lost probe failure", err)
			}
			state := c.Snapshot()
			if state.Busy || state.Running || state.Error != "active core exited" || len(state.Latency.Pending) != 0 || len(state.Latency.Results) != 1 {
				t.Fatal("probe lost runtime status or left pending nodes", state)
			}
			value := state.Latency.Results[0]
			if value.Error != probeErr.Error() || value.Cancelled != errors.Is(probeErr, context.Canceled) || value.Timeout != errors.Is(probeErr, context.DeadlineExceeded) {
				t.Fatal("unfinished node lost failure status", value)
			}
		})
	}
}

func TestLatencyRejectsUnavailableGroupsAndCustomConfiguration(t *testing.T) {
	c := newTestController(t, &testBackend{})
	t.Cleanup(c.cancel)
	for _, group := range []string{"missing", "JP"} {
		if _, err := c.Execute(context.Background(), app.Operation{Action: "measure_latencies", Group: group}); err == nil || c.Snapshot().Busy {
			t.Fatal("invalid group accepted or operation lock retained", group, err)
		}
	}
	c.Service.ConfigPath = "/unused/custom.json"
	if _, err := c.Execute(context.Background(), app.Operation{Action: "measure_latencies", Group: "Available"}); err == nil {
		t.Fatal("custom configuration accepted group-based probing")
	}
}
