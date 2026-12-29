package cli

import (
	"fmt"
	"time"
)

// humanBytes renders a byte count as a compact human string.
func humanBytes(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%dB", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f%ciB", float64(b)/float64(div), "KMGTPE"[exp])
}

// humanUptime renders seconds as a compact duration (e.g. "3d4h").
func humanUptime(secs int64) string {
	if secs <= 0 {
		return "-"
	}
	d := time.Duration(secs) * time.Second
	days := int(d.Hours()) / 24
	hours := int(d.Hours()) % 24
	mins := int(d.Minutes()) % 60
	switch {
	case days > 0:
		return fmt.Sprintf("%dd%dh", days, hours)
	case hours > 0:
		return fmt.Sprintf("%dh%dm", hours, mins)
	default:
		return fmt.Sprintf("%dm", mins)
	}
}

// The cell helpers below render decoded JSON values, leaving a missing or
// unusable value empty instead of showing a misleading zero.

// cell renders a scalar as is.
func cell(v any) string {
	if v == nil {
		return ""
	}
	return formatCell(v)
}

// yesNo renders a PVE boolean, which arrives as 0/1, "0"/"1" or true/false.
func yesNo(v any) string {
	if b, ok := v.(bool); ok {
		v = num(b)
	}
	switch f, ok := metric(v); {
	case ok && f == 1:
		return "yes"
	case ok && f == 0:
		return "no"
	default:
		return ""
	}
}

// bytesCell renders a byte count.
func bytesCell(v any) string {
	f, ok := metric(v)
	if !ok {
		return ""
	}
	return humanBytes(int64(f))
}

// percentCell renders used/total, or nothing when total isn't positive.
func percentCell(used, total any) string {
	u, uok := metric(used)
	t, tok := metric(total)
	if !uok || !tok || t <= 0 {
		return ""
	}
	return pct1(u / t * 100)
}

// obj returns a nested JSON object, or nil (safe to read) for anything else.
func obj(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}
