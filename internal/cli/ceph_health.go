package cli

import (
	"fmt"
	"sort"
	"strings"

	"github.com/ciroiriarte/pve-cli/internal/output"
)

// cephHealthTable summarizes /nodes/{node}/ceph/status like the top of
// `ceph -s`. Sections Ceph didn't report are left out. Raw stays the native
// object, which already carries the activity figures.
func cephHealthTable(st map[string]any, activity bool) output.Tabular {
	t := output.Tabular{Columns: []string{"key", "value"}, Raw: st}
	add := func(key, value string) {
		if value != "" {
			t.Rows = append(t.Rows, []string{key, value})
		}
	}

	health := obj(st["health"])
	add("health", str(health["status"]))
	checks := obj(health["checks"])
	codes := make([]string, 0, len(checks))
	for code := range checks {
		codes = append(codes, code)
	}
	sort.Strings(codes)
	for _, code := range codes {
		c := obj(checks[code])
		line := code
		if msg := str(obj(c["summary"])["message"]); msg != "" {
			line += ": " + msg
		}
		if num(c["muted"]) == 1 {
			line += " (muted)"
		}
		add("check", line)
	}

	add("mon", cephMonSummary(st))
	if mgr := obj(st["mgrmap"]); mgr != nil {
		if name, ok := mgr["active_name"].(string); ok && name != "" {
			add("mgr", name+" (active)")
		} else if ok {
			add("mgr", "none active")
		}
	}

	osd := obj(st["osdmap"])
	if nested := obj(osd["osdmap"]); nested != nil { // Ceph before Octopus
		osd = nested
	}
	var osds []string
	for _, c := range [][2]string{{"num_osds", "total"}, {"num_up_osds", "up"}, {"num_in_osds", "in"}} {
		if n, ok := metric(osd[c[0]]); ok {
			osds = append(osds, fmt.Sprintf("%.0f %s", n, c[1]))
		}
	}
	add("osd", strings.Join(osds, ", "))

	pg := obj(st["pgmap"])
	add("pgs", cephPGSummary(pg))
	if used, total := bytesCell(pg["bytes_used"]), bytesCell(pg["bytes_total"]); used != "" && num(pg["bytes_total"]) > 0 {
		add("usage", fmt.Sprintf("%s of %s used (%s)", used, total, percentCell(pg["bytes_used"], pg["bytes_total"])))
	}
	if activity && pg != nil {
		addCephActivity(add, pg)
	}
	return t
}

func cephMonSummary(st map[string]any) string {
	monmap := obj(st["monmap"])
	count, ok := metric(monmap["num_mons"])
	if mons, isList := monmap["mons"].([]any); isList {
		count, ok = float64(len(mons)), true
	}
	if !ok {
		return ""
	}
	var quorum []string
	names, _ := st["quorum_names"].([]any)
	for _, n := range names {
		quorum = append(quorum, str(n))
	}
	if len(quorum) == 0 {
		return fmt.Sprintf("%.0f", count)
	}
	return fmt.Sprintf("%.0f (quorum: %s)", count, strings.Join(quorum, ", "))
}

// cephPGSummary lists the PG states, most common first.
func cephPGSummary(pg map[string]any) string {
	total, ok := metric(pg["num_pgs"])
	if !ok {
		return ""
	}
	var states []map[string]any
	list, _ := pg["pgs_by_state"].([]any)
	for _, s := range list {
		states = append(states, obj(s))
	}
	sort.SliceStable(states, func(i, j int) bool { return num(states[i]["count"]) > num(states[j]["count"]) })
	out := fmt.Sprintf("%.0f total", total)
	for i, s := range states {
		sep := ", "
		if i == 0 {
			sep = ": "
		}
		out += fmt.Sprintf("%s%.0f %s", sep, num(s["count"]), str(s["state_name"]))
	}
	return out
}

// addCephActivity adds client I/O and, while Ceph reports any, recovery and
// unhealthy objects. Ceph omits the rates of an idle cluster, so they're 0.
func addCephActivity(add func(key, value string), pg map[string]any) {
	rate := func(key string) string { return humanBytes(int64(num(pg[key]))) + "/s" }
	add("client", fmt.Sprintf("read %s (%.0f op/s), write %s (%.0f op/s)",
		rate("read_bytes_sec"), num(pg["read_op_per_sec"]), rate("write_bytes_sec"), num(pg["write_op_per_sec"])))
	if num(pg["recovering_bytes_per_sec"]) > 0 || num(pg["recovering_objects_per_sec"]) > 0 {
		add("recovery", fmt.Sprintf("%s (%.0f objects/s)", rate("recovering_bytes_per_sec"), num(pg["recovering_objects_per_sec"])))
	}
	for _, kind := range []string{"degraded", "misplaced", "unfound"} {
		objects, total := pg[kind+"_objects"], pg[kind+"_total"]
		if num(objects) <= 0 {
			continue
		}
		line := fmt.Sprintf("%.0f objects", num(objects))
		if pct := percentCell(objects, total); pct != "" {
			line = fmt.Sprintf("%.0f of %.0f objects (%s)", num(objects), num(total), pct)
		}
		add(kind, line)
	}
}
