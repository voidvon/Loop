package statusbar

import (
	"fmt"

	"local/loop/internal/app"
	"local/loop/internal/profile"
)

func latencyLabels(progress *app.LatencyProgress) map[string]string {
	labels := map[string]string{}
	if progress == nil {
		return labels
	}
	for _, value := range progress.Results {
		label := fmt.Sprintf("%d ms", max(1, value.Duration.Milliseconds()))
		switch {
		case value.Timeout:
			label = "超时"
		case value.Cancelled:
			label = "已取消"
		case value.Error != "":
			label = "失败"
		}
		labels[value.Key] = label
	}
	for _, key := range progress.Pending {
		labels[key] = "测速中…"
	}
	return labels
}

// A group member displays the measurement of its currently selected leaf node.
// Bound traversal also keeps malformed or cyclic snapshots safe to render.
func latencyKey(key string, policies []profile.PolicyState) string {
	for range len(policies) + 1 {
		if key == "" || key == "direct" || key == "reject" {
			return ""
		}
		child := false
		for _, policy := range policies {
			if policy.Group.Name == key {
				if policy.Error != "" {
					return ""
				}
				key, child = policy.Selected, true
				break
			}
		}
		if !child {
			return key
		}
	}
	return ""
}
