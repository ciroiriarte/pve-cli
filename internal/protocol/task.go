package protocol

import (
	"fmt"
	"strings"
)

// TaskHandle identifies a long-running Proxmox operation. Proxmox encodes all
// the routing information inside the UPID string itself.
//
// It is also the json/yaml payload a task-producing mutation prints when it
// doesn't wait (--no-wait, or -o json/yaml), so its tags are part of the
// scripting contract: keys match TaskStatus (`upid`, `node`), and `.upid` can be
// passed to `pc task wait` (for PDM it is the full `pve:<remote>!UPID:…` id).
type TaskHandle struct {
	Backend string `json:"backend" yaml:"backend"` // "pve" | "pdm" | "pbs"
	Node    string `json:"node" yaml:"node"`
	UPID    string `json:"upid" yaml:"upid"`
	Remote  string `json:"remote,omitempty" yaml:"remote,omitempty"`   // PDM only
	Display string `json:"display,omitempty" yaml:"display,omitempty"` // human label, e.g. "start VM 100"
}

// TaskStatus is the polled state of a task.
type TaskStatus struct {
	UPID       string `json:"upid" yaml:"upid"`
	Node       string `json:"node" yaml:"node"`
	Type       string `json:"type" yaml:"type"`
	ID         string `json:"id" yaml:"id"`
	User       string `json:"user" yaml:"user"`
	Status     string `json:"status" yaml:"status"`         // "running" | "stopped"
	ExitStatus string `json:"exitstatus" yaml:"exitstatus"` // "OK" or an error string when stopped
	StartTime  int64  `json:"starttime" yaml:"starttime"`
	PID        int    `json:"pid" yaml:"pid"`
}

// TaskListRow is a row of the PVE (and PDM-proxied) task list. Unlike the
// single-task status endpoint, the list puts the exit result in `status` ("OK"
// or an error) and marks a running task with "RUNNING". A row without a status is
// an archived task whose result was never recorded, not a running one.
type TaskListRow struct{ TaskStatus }

// Normalize converts the row to the TaskStatus convention: "running", or
// "stopped" with the result in ExitStatus ("unknown" if PVE has none).
func (r TaskListRow) Normalize() TaskStatus {
	st := r.TaskStatus
	switch {
	case strings.EqualFold(st.Status, "running"):
		st.Status, st.ExitStatus = "running", ""
	case st.Status == "":
		st.Status, st.ExitStatus = "stopped", "unknown"
	default:
		st.Status, st.ExitStatus = "stopped", r.Status
	}
	return st
}

// LogLine is one line of a task's log output.
type LogLine struct {
	N    int    `json:"n"` // 1-based line number
	Text string `json:"t"`
}

// Done reports whether the task has finished running.
func (t TaskStatus) Done() bool { return t.Status == "stopped" }

// OK reports whether a finished task succeeded.
func (t TaskStatus) OK() bool { return t.Done() && t.ExitStatus == "OK" }

// IsUPID reports whether s looks like a Proxmox UPID string.
func IsUPID(s string) bool {
	return strings.HasPrefix(s, "UPID:")
}

// ParseUPID extracts routing fields from a UPID. Two formats exist:
//
//	PVE:      UPID:<node>:<pid>:<pstart>:<starttime>:<type>:<id>:<user>:
//	PBS/PDM:  UPID:<node>:<pid>:<pstart>:<task_id>:<starttime>:<type>:<id>:<authid>:
//
// The PBS form (proxmox-rest-server, also used by PDM's own tasks) carries an
// extra hex task counter, so its type sits one field later. It is recognised by
// its field count plus the fixed-width hex starttime in the sixth field (where
// PVE has the alphabetic task type); colons inside PBS worker ids are escaped,
// so the count is reliable.
func ParseUPID(upid string) (TaskHandle, error) {
	if !IsUPID(upid) {
		return TaskHandle{}, fmt.Errorf("not a UPID: %q", upid)
	}
	parts := strings.Split(upid, ":")
	// UPID has 8 colon-separated fields plus the trailing empty segment.
	if len(parts) < 8 {
		return TaskHandle{}, fmt.Errorf("malformed UPID: %q", upid)
	}
	// Guard against structurally-empty UPIDs (e.g. "UPID:::::::"): the routing
	// fields must actually be present, or polling would hit an empty node/type.
	if parts[1] == "" || parts[5] == "" {
		return TaskHandle{}, fmt.Errorf("malformed UPID (empty node or type): %q", upid)
	}
	h := TaskHandle{
		Backend: "pve",
		Node:    parts[1],
		UPID:    upid,
	}
	typ, id := parts[5], parts[6]
	// PBS: task_id is 8–16 hex digits, starttime exactly 8.
	if len(parts) == 10 && isHex(parts[4], 8, 16) && isHex(parts[5], 8, 8) {
		typ, id = parts[6], parts[7]
		if typ == "" {
			return TaskHandle{}, fmt.Errorf("malformed UPID (empty type): %q", upid)
		}
	}
	h.Display = strings.TrimSpace(typ + " " + id)
	return h, nil
}

// isHex reports whether s is a hex field of min..max digits.
func isHex(s string, minLen, maxLen int) bool {
	if len(s) < minLen || len(s) > maxLen {
		return false
	}
	for _, c := range s {
		if !strings.ContainsRune("0123456789abcdefABCDEF", c) {
			return false
		}
	}
	return true
}
