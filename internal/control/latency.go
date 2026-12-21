package control

import (
	"context"
	"errors"
	"slices"

	"local/loop/internal/app"
	"local/loop/internal/proxy"
)

func (c *Controller) measureLatencies(ctx context.Context, request app.Operation) (values []app.LatencyValue, err error) {
	targets := request.Targets
	if request.Group != "" {
		if c.Service.ConfigPath != "" {
			return nil, errors.New("完整配置模式不支持策略测速")
		}
		// Resolve the saved group under the operation lock, just as the strategy
		// pane does. The native menu sends no outbound configuration or secrets.
		targets, err = c.Service.StrategyProbeTargets(request.Group)
		if err != nil {
			return nil, err
		}
	}
	pending := make([]string, 0, len(targets))
	for _, target := range targets {
		pending = append(pending, target.Key)
	}
	c.mu.Lock()
	progress := &app.LatencyProgress{Group: request.Group, Pending: pending}
	if c.state.Latency != nil {
		for _, value := range c.state.Latency.Results {
			if !slices.Contains(pending, value.Key) {
				progress.Results = append(progress.Results, value)
			}
		}
	}
	c.state.Latency = progress
	c.changedLocked()
	c.mu.Unlock()
	err = c.Service.MeasureLatencies(ctx, targets, func(key string, result proxy.LatencyResult) {
		value := latencyValue(key, result)
		c.mu.Lock()
		defer c.mu.Unlock()
		values = append(values, value)
		c.publishLatencyLocked(value)
	})
	// A startup failure or cancellation can leave nodes without a callback.
	// Finish those entries too, so no menu is left showing an endless probe.
	c.mu.Lock()
	defer c.mu.Unlock()
	unfinishedErr := err
	if unfinishedErr == nil {
		unfinishedErr = errors.New("测速未完成")
	}
	for _, key := range c.state.Latency.Pending {
		c.publishLatencyLocked(latencyValue(key, proxy.LatencyResult{Err: unfinishedErr}))
	}
	return values, err
}

func latencyValue(key string, result proxy.LatencyResult) app.LatencyValue {
	value := app.LatencyValue{Key: key, Duration: result.Duration, Timeout: errors.Is(result.Err, context.DeadlineExceeded), Cancelled: errors.Is(result.Err, context.Canceled)}
	if result.Err != nil {
		value.Error = result.Err.Error()
	}
	return value
}

func (c *Controller) publishLatencyLocked(value app.LatencyValue) {
	previous := c.state.Latency
	progress := &app.LatencyProgress{Group: previous.Group, Results: append(slices.Clone(previous.Results), value)}
	for _, key := range previous.Pending {
		if key != value.Key {
			progress.Pending = append(progress.Pending, key)
		}
	}
	c.state.Latency = progress
	c.changedLocked()
}
