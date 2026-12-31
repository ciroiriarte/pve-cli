package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const (
	threeNodeStatus = `[
		{"type":"node","id":"node/pve-03","name":"pve-03","nodeid":3,"ip":"10.0.0.3","online":0,"local":0},
		{"type":"cluster","id":"cluster","name":"lab","nodes":3,"quorate":1,"version":5},
		{"type":"node","id":"node/pve-01","name":"pve-01","nodeid":1,"ip":"10.0.0.1","online":1,"local":1},
		{"type":"node","id":"node/pve-02","name":"pve-02","nodeid":2,"online":true,"local":0}]`

	cephWarn = `{"health":{"status":"HEALTH_WARN","checks":{
			"PG_DEGRADED":{"severity":"HEALTH_WARN","summary":{"message":"Degraded data redundancy: 12/300 objects degraded"},"muted":true},
			"OSD_DOWN":{"severity":"HEALTH_WARN","summary":{"message":"1 osds down"}}}},
		"quorum_names":["pve-01","pve-02"],
		"monmap":{"mons":[{"name":"pve-01"},{"name":"pve-02"},{"name":"pve-03"}]},
		"mgrmap":{"active_name":"pve-01","standbys":[{"name":"pve-02"}]},
		"osdmap":{"num_osds":12,"num_up_osds":11,"num_in_osds":12},
		"pgmap":{"num_pgs":129,"pgs_by_state":[{"state_name":"active+undersized+degraded","count":9},{"state_name":"active+clean","count":120}],
			"bytes_used":1099511627776,"bytes_total":4398046511104,
			"read_bytes_sec":2097152,"write_bytes_sec":1024,"read_op_per_sec":20,"write_op_per_sec":3,
			"recovering_bytes_per_sec":10485760,"recovering_objects_per_sec":3,
			"degraded_objects":12,"degraded_total":300,"degraded_ratio":0.04,"misplaced_objects":30,"misplaced_total":300}}`

	nodeStorages = `[
		{"storage":"nfs","type":"nfs","content":"iso","active":0,"enabled":1,"shared":1,"used":0,"avail":0,"total":0},
		{"storage":"local","type":"dir","content":"iso,backup","active":1,"enabled":1,"shared":0,"used":1073741824,"avail":3221225472,"total":4294967296,"used_fraction":0.25}]`

	usageRows = `[
		{"id":"storage/pve-02/nfs","type":"storage","storage":"nfs","node":"pve-02","plugintype":"nfs","shared":1,"status":"available","disk":1073741824,"maxdisk":2147483648},
		{"id":"storage/pve-01/nfs","type":"storage","storage":"nfs","node":"pve-01","plugintype":"nfs","shared":1,"status":"available"},
		{"id":"storage/pve-03/nfs","type":"storage","storage":"nfs","node":"pve-03","plugintype":"nfs","shared":1,"status":"unknown"},
		{"id":"storage/pve-02/local","type":"storage","storage":"local","node":"pve-02","plugintype":"dir","shared":0,"status":"available","disk":0,"maxdisk":4294967296},
		{"id":"storage/pve-01/local","type":"storage","storage":"local","node":"pve-01","plugintype":"dir","shared":0,"status":"available","disk":1073741824,"maxdisk":4294967296}]`

	localStatus = `{"active":1,"enabled":1,"shared":0,"type":"dir","content":"iso","used":1073741824,"avail":3221225472,"total":4294967296}`
)

// payloadServer answers GETs from path → data; anything else is a 404. A
// "?type=storage" query is part of the key.
func payloadServer(t *testing.T, data map[string]string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.URL.Path, "/api2/json")
		if r.URL.RawQuery != "" {
			key += "?" + r.URL.RawQuery
		}
		body, ok := data[key]
		if !ok || r.Method != http.MethodGet {
			t.Errorf("unexpected request: %s %s", r.Method, key)
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"data":` + body + `}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func readableServer(t *testing.T) *httptest.Server {
	return payloadServer(t, map[string]string{
		"/cluster/status":                    threeNodeStatus,
		"/nodes/pve-01/ceph/status":          cephWarn,
		"/nodes/pve-01/storage":              nodeStorages,
		"/nodes/pve-01/storage/local/status": localStatus,
		"/cluster/resources?type=storage":    usageRows,
		"/cluster/resources?type=node":       `[{"node":"pve-01","status":"online"},{"node":"pve-02","status":"online"},{"node":"pve-03","status":"online"}]`,
		"/storage":                           `[{"storage":"local","type":"dir","content":"iso"}]`,
		"/storage/local":                     localStatus,
	})
}

// csvRows runs a command with -o csv and returns its lines.
func csvRows(t *testing.T, srv *httptest.Server, args ...string) []string {
	t.Helper()
	out, err := runCLI(t, withCreds(srv, append(args, "-o", "csv", "--no-headers")...)...)
	if err != nil {
		t.Fatalf("%v: %v", args, err)
	}
	return strings.Split(strings.TrimRight(out, "\n"), "\n")
}

// withoutSecretWarning drops the warning that withCreds' --token-secret causes.
func withoutSecretWarning(stderr string) string {
	if first, rest, ok := strings.Cut(stderr, "\n"); ok && strings.Contains(first, "plaintext --token-secret") {
		return rest
	}
	return stderr
}

func wantRows(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// json and yaml carry the API payload untouched, whatever the table shows.
func TestReadableTablesKeepNativePayload(t *testing.T) {
	srv := readableServer(t)
	for _, c := range []struct {
		payload string
		args    []string
	}{
		{threeNodeStatus, []string{"cluster", "status"}},
		{cephWarn, []string{"ceph", "health", "--node", "pve-01"}},
		{cephWarn, []string{"ceph", "health", "--node", "pve-01", "--activity"}},
		{nodeStorages, []string{"storage", "list", "--node", "pve-01"}},
		{usageRows, []string{"storage", "list", "--usage"}},
		{`[{"storage":"local","type":"dir","content":"iso"}]`, []string{"storage", "list"}},
		{localStatus, []string{"storage", "status", "local", "--node", "pve-01"}},
		{localStatus, []string{"storage", "show", "local"}},
	} {
		t.Run(strings.Join(c.args, " "), func(t *testing.T) {
			var want, got any
			if err := json.Unmarshal([]byte(c.payload), &want); err != nil {
				t.Fatal(err)
			}
			out, err := runCLI(t, withCreds(srv, append(c.args, "-o", "json")...)...)
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(out), &got); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("json changed:\n%s", out)
			}

			out, err = runCLI(t, withCreds(srv, append(c.args, "-o", "yaml")...)...)
			if err != nil {
				t.Fatal(err)
			}
			var y any
			if err := yaml.Unmarshal([]byte(out), &y); err != nil {
				t.Fatal(err)
			}
			b, err := json.Marshal(y) // normalizes yaml's int/float split
			if err != nil {
				t.Fatal(err)
			}
			got = nil
			if err := json.Unmarshal(b, &got); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("yaml changed:\n%s", out)
			}
		})
	}
}

func TestClusterStatus(t *testing.T) {
	srv := readableServer(t)
	wantRows(t, csvRows(t, srv, "cluster", "status"),
		"pve-01,1,10.0.0.1,yes,yes",
		"pve-02,2,,yes,",
		"pve-03,3,10.0.0.3,no,")

	const summary = "cluster: lab   quorate: yes   nodes: 2/3 online\n"
	for format, want := range map[string]string{"table": summary, "json": "", "yaml": "", "csv": "", "value": ""} {
		var out string
		var err error
		stderr := captureStderr(t, func() { out, err = runCLI(t, withCreds(srv, "cluster", "status", "-o", format)...) })
		if err != nil {
			t.Fatalf("%s: %v", format, err)
		}
		if stderr = withoutSecretWarning(stderr); stderr != want {
			t.Errorf("%s: stderr = %q, want %q", format, stderr, want)
		}
		if strings.Contains(out, "cluster: lab") {
			t.Errorf("%s: summary leaked to stdout:\n%s", format, out)
		}
	}
}

func TestClusterStatusSummaryStates(t *testing.T) {
	node := `{"type":"node","name":"pve-01","nodeid":0,"ip":"10.0.0.1","online":1,"local":1}`
	for _, c := range []struct{ name, data, want string }{
		{"standalone", `[` + node + `]`, "no cluster reported: standalone node, or a member started without corosync\n"},
		{"no quorum", `[{"type":"cluster","name":"lab","quorate":0},` + node + `]`, "cluster: lab   quorate: no   nodes: 1/1 online\n"},
		{"not reported", `[{"type":"cluster","name":"lab"},` + node + `]`, "cluster: lab   quorate: unknown   nodes: 1/1 online\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := payloadServer(t, map[string]string{"/cluster/status": c.data})
			stderr := captureStderr(t, func() {
				out, err := runCLI(t, withCreds(srv, "cluster", "status")...)
				if err != nil {
					t.Errorf("must exit 0: %v", err)
				}
				if !strings.Contains(out, "pve-01") {
					t.Errorf("node missing:\n%s", out)
				}
			})
			if stderr = withoutSecretWarning(stderr); stderr != c.want {
				t.Errorf("stderr = %q, want %q", stderr, c.want)
			}
		})
	}
}

func TestPVEOnlyViewsRefusedOnPDM(t *testing.T) {
	srv := payloadServer(t, nil)
	for _, args := range [][]string{{"cluster", "status"}, {"storage", "list", "--usage"}} {
		_, err := runCLI(t, withCreds(srv, append([]string{"--provider", "pdm"}, args...)...)...)
		if err == nil || !strings.Contains(err.Error(), "current provider: pdm") {
			t.Errorf("%v: err = %v", args, err)
		}
	}
}

func TestYesNo(t *testing.T) {
	for _, c := range []struct {
		in   any
		want string
	}{{1.0, "yes"}, {"1", "yes"}, {true, "yes"}, {0.0, "no"}, {"0", "no"}, {false, "no"}, {nil, ""}, {2.0, ""}, {"abc", ""}, {map[string]any{}, ""}} {
		if got := yesNo(c.in); got != c.want {
			t.Errorf("yesNo(%#v) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestClusterStatusHelpNotesStaleQuorum(t *testing.T) {
	out, err := runCLI(t, "cluster", "status", "--help")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"show_bug.cgi?id=8412", "pvecm status"} {
		if !strings.Contains(out, want) {
			t.Errorf("help lacks %q", want)
		}
	}
}

func TestCephHealthTable(t *testing.T) {
	summary := []string{
		"health,HEALTH_WARN",
		"check,OSD_DOWN: 1 osds down",
		"check,PG_DEGRADED: Degraded data redundancy: 12/300 objects degraded (muted)",
		`mon,"3 (quorum: pve-01, pve-02)"`,
		"mgr,pve-01 (active)",
		`osd,"12 total, 11 up, 12 in"`,
		`pgs,"129 total: 120 active+clean, 9 active+undersized+degraded"`,
		"usage,1.0TiB of 4.0TiB used (25.0%)",
	}
	srv := readableServer(t)
	wantRows(t, csvRows(t, srv, "ceph", "health", "--node", "pve-01"), summary...)
	wantRows(t, csvRows(t, srv, "ceph", "health", "--node", "pve-01", "--activity"), append(summary,
		`client,"read 2.0MiB/s (20 op/s), write 1.0KiB/s (3 op/s)"`,
		"recovery,10.0MiB/s (3 objects/s)",
		"degraded,12 of 300 objects (4.0%)",
		"misplaced,30 of 300 objects (10.0%)")...)
}

func TestCephHealthTableEdgeCases(t *testing.T) {
	for _, c := range []struct {
		name, data string
		want       []string
	}{
		{"idle cluster", `{"health":{"status":"HEALTH_OK","checks":{}},"pgmap":{"num_pgs":1,"pgs_by_state":[{"state_name":"active+clean","count":1}],"bytes_used":0,"bytes_total":1024}}`,
			[]string{"health,HEALTH_OK", "pgs,1 total: 1 active+clean", "usage,0B of 1.0KiB used (0.0%)", `client,"read 0B/s (0 op/s), write 0B/s (0 op/s)"`}},
		{"old nested osdmap, no active mgr", `{"health":{"status":"HEALTH_WARN"},"mgrmap":{"active_name":""},"osdmap":{"osdmap":{"num_osds":3,"num_up_osds":3,"num_in_osds":3}}}`,
			[]string{"health,HEALTH_WARN", "mgr,none active", `osd,"3 total, 3 up, 3 in"`}},
		{"monitor count only, partial osdmap, unfound", `{"health":{"status":"HEALTH_ERR"},"monmap":{"num_mons":3},"osdmap":{"num_osds":12},"pgmap":{"unfound_objects":2}}`,
			[]string{"health,HEALTH_ERR", "mon,3", "osd,12 total", `client,"read 0B/s (0 op/s), write 0B/s (0 op/s)"`, "unfound,2 objects"}},
		{"sections of the wrong type", `{"health":{"status":"HEALTH_OK","checks":[]},"monmap":"x","mgrmap":[],"osdmap":null,"pgmap":{"num_pgs":"x","pgs_by_state":{},"bytes_total":0},"quorum_names":7}`,
			[]string{"health,HEALTH_OK", `client,"read 0B/s (0 op/s), write 0B/s (0 op/s)"`}},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := payloadServer(t, map[string]string{"/nodes/pve-01/ceph/status": c.data})
			wantRows(t, csvRows(t, srv, "ceph", "health", "--node", "pve-01", "--activity"), c.want...)
		})
	}
}

func TestStorageTables(t *testing.T) {
	srv := readableServer(t)
	// An inactive storage reports zero sizes: shown empty, not as 0B.
	wantRows(t, csvRows(t, srv, "storage", "list", "--node", "pve-01"),
		"nfs,nfs,iso,no,,,,",
		`local,dir,"iso,backup",yes,1.0GiB,3.0GiB,4.0GiB,25.0%`)
	// nfs: one shared row (with the usage only pve-02 reported) plus the node
	// where it is unavailable.
	wantRows(t, csvRows(t, srv, "storage", "list", "--usage"),
		"local,pve-01,dir,available,1.0GiB,4.0GiB,25.0%",
		"local,pve-02,dir,available,0B,4.0GiB,0.0%",
		"nfs,(shared),nfs,available,1.0GiB,2.0GiB,50.0%",
		"nfs,pve-03,nfs,unknown,,,")
	wantRows(t, csvRows(t, srv, "storage", "status", "local", "--node", "pve-01"),
		"active,yes", "avail,3.0GiB", "content,iso", "enabled,yes", "shared,no", "total,4.0GiB", "type,dir", "used,1.0GiB", "percent,25.0%")
	// The plain list is still the configuration.
	wantRows(t, csvRows(t, srv, "storage", "list"), "local,dir,iso")
}

// PVE reports the storages of an offline node as available with old figures.
func TestStorageUsageOfflineNode(t *testing.T) {
	srv := payloadServer(t, map[string]string{
		"/cluster/resources?type=storage": `[
			{"storage":"local","node":"pve-01","plugintype":"dir","status":"available","shared":0,"disk":1073741824,"maxdisk":4294967296},
			{"storage":"local","node":"pve-02","plugintype":"dir","status":"available","shared":0,"disk":1073741824,"maxdisk":4294967296},
			{"storage":"rbd","node":"pve-01","plugintype":"rbd","status":"available","shared":1,"disk":0,"maxdisk":4294967296},
			{"storage":"rbd","node":"pve-02","plugintype":"rbd","status":"available","shared":1,"disk":2147483648,"maxdisk":4294967296}]`,
		"/cluster/resources?type=node": `[{"node":"pve-01","status":"offline"},{"node":"pve-02","status":"online"}]`,
	})
	wantRows(t, csvRows(t, srv, "storage", "list", "--usage"),
		"local,pve-01,dir,node offline,,,",
		"local,pve-02,dir,available,1.0GiB,4.0GiB,25.0%",
		"rbd,pve-01,rbd,node offline,,,",
		"rbd,(shared),rbd,available,2.0GiB,4.0GiB,50.0%")
}

// json/yaml doesn't need the node list, so it must not request it (the server
// fails the test on an unexpected request).
func TestStorageUsageJSONSkipsNodeList(t *testing.T) {
	srv := payloadServer(t, map[string]string{"/cluster/resources?type=storage": usageRows})
	for _, format := range []string{"json", "yaml"} {
		if _, err := runCLI(t, withCreds(srv, "storage", "list", "--usage", "-o", format)...); err != nil {
			t.Errorf("%s: %v", format, err)
		}
	}
}

// With every node that has it offline, a shared storage has no usable figures.
func TestStorageUsageAllNodesOffline(t *testing.T) {
	rows := []map[string]any{
		{"storage": "rbd", "node": "pve-01", "plugintype": "rbd", "status": "available", "shared": 1.0, "disk": 1.0, "maxdisk": 2.0},
		{"storage": "rbd", "node": "pve-02", "plugintype": "rbd", "status": "available", "shared": 1.0, "disk": 1.0, "maxdisk": 2.0},
	}
	nodes := []map[string]any{{"node": "pve-01", "status": "offline"}, {"node": "pve-02", "status": "offline"}}
	want := [][]string{{"rbd", "pve-01", "rbd", "node offline", "", "", ""}, {"rbd", "pve-02", "rbd", "node offline", "", "", ""}}
	if got := storageUsageTable(rows, nodes).Rows; !reflect.DeepEqual(got, want) {
		t.Errorf("rows = %q, want %q", got, want)
	}
}

// PVE reports a node without recent statistics as "unknown". Its figures may be
// old, so an online node's figures win; they are still used if no online node has any.
func TestStorageUsageUnknownNode(t *testing.T) {
	rows := []map[string]any{
		{"storage": "rbd", "node": "pve-01", "plugintype": "rbd", "status": "available", "shared": 1.0, "disk": 1073741824.0, "maxdisk": 4294967296.0},
		{"storage": "rbd", "node": "pve-02", "plugintype": "rbd", "status": "available", "shared": 1.0, "disk": 2147483648.0, "maxdisk": 4294967296.0},
	}
	for _, c := range []struct{ first, second, used, pct string }{
		{"unknown", "online", "2.0GiB", "50.0%"},
		{"online", "unknown", "1.0GiB", "25.0%"},
		{"unknown", "offline", "1.0GiB", "25.0%"},
	} {
		nodes := []map[string]any{{"node": "pve-01", "status": c.first}, {"node": "pve-02", "status": c.second}}
		want := []string{"rbd", "(shared)", "rbd", "available", c.used, "4.0GiB", c.pct}
		if got := storageUsageTable(rows, nodes).Rows[0]; !reflect.DeepEqual(got, want) {
			t.Errorf("%s/%s: row = %q, want %q", c.first, c.second, got, want)
		}
	}
}

func TestStorageUsageOnlineNodeWithoutFigures(t *testing.T) {
	empty := map[string]any{"storage": "rbd", "node": "pve-01", "plugintype": "rbd", "status": "available", "shared": 1.0}
	full := map[string]any{"storage": "rbd", "node": "pve-02", "plugintype": "rbd", "status": "available", "shared": 1.0, "disk": 2147483648.0, "maxdisk": 4294967296.0}
	nodes := []map[string]any{{"node": "pve-01", "status": "online"}, {"node": "pve-02", "status": "unknown"}}
	want := [][]string{{"rbd", "(shared)", "rbd", "available", "2.0GiB", "4.0GiB", "50.0%"}}
	if got := storageUsageTable([]map[string]any{empty, full}, nodes).Rows; !reflect.DeepEqual(got, want) {
		t.Errorf("online first: rows = %q, want %q", got, want)
	}
	empty["node"], full["node"] = "pve-02", "pve-01"
	nodes[0]["status"], nodes[1]["status"] = "unknown", "online"
	if got := storageUsageTable([]map[string]any{empty, full}, nodes).Rows; !reflect.DeepEqual(got, want) {
		t.Errorf("unknown first: rows = %q, want %q", got, want)
	}
}

func TestStorageStatusInactive(t *testing.T) {
	srv := payloadServer(t, map[string]string{"/nodes/pve-01/storage/nfs/status": `{"active":0,"used":0,"avail":0,"total":0}`})
	wantRows(t, csvRows(t, srv, "storage", "status", "nfs", "--node", "pve-01"), "active,no", "avail,", "total,", "used,")
}

func TestStorageListUsageAndNodeConflict(t *testing.T) {
	srv := payloadServer(t, nil)
	if _, err := runCLI(t, withCreds(srv, "storage", "list", "--usage", "--node", "pve-01")...); err == nil || !strings.Contains(err.Error(), "[node usage]") {
		t.Errorf("err = %v", err)
	}
}

func TestStorageStatusTableLeavesNestedValuesEmpty(t *testing.T) {
	got := storageStatusTable(map[string]any{"content": map[string]any{"foo": "bar"}, "list": []any{"a"}, "nil": nil, "type": "dir"})
	want := [][]string{{"content", ""}, {"list", ""}, {"nil", ""}, {"type", "dir"}}
	if !reflect.DeepEqual(got.Rows, want) {
		t.Fatalf("rows = %q, want %q", got.Rows, want)
	}
}
