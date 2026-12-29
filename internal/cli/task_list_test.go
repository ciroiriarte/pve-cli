package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/ciroiriarte/pve-cli/internal/domain"
	"github.com/ciroiriarte/pve-cli/internal/protocol"
)

const (
	rowRunning  = `{"upid":"UPID:pve-01:1:2:65000003:vzdump:100:root@pam:","node":"pve-01","type":"vzdump","id":"100","user":"root@pam","starttime":30,"pid":1,"status":"RUNNING"}`
	rowJustDone = `{"upid":"UPID:pve-01:1:2:65000002:qmstart:100:root@pam:","node":"pve-01","type":"qmstart","id":"100","user":"root@pam","starttime":20,"endtime":21,"pid":2,"status":"OK"}`
	rowFailed   = `{"upid":"UPID:pve-01:1:2:65000001:qmigrate:101:root@pam:","node":"pve-01","type":"qmigrate","id":"101","user":"root@pam","starttime":10,"endtime":11,"pid":3,"status":"migration aborted"}`
)

// taskServer mimics PVE's `source` handling (without it, only archived tasks) and
// its default limit of 50, with the running task behind 50 just-finished ones.
func taskServer(t *testing.T, got *url.Values) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api2/json/nodes/pve-01/tasks" {
			http.NotFound(w, r)
			return
		}
		*got = r.URL.Query()
		rows := map[string]string{
			"":       rowJustDone + "," + rowFailed,
			"active": strings.Repeat(rowJustDone+",", 50) + rowRunning,
			"all":    rowRunning + "," + rowJustDone + "," + rowFailed,
		}[got.Get("source")]
		if limit, _ := strconv.Atoi(got.Get("limit")); got.Get("source") == "active" && limit <= 50 {
			rows = strings.TrimSuffix(strings.Repeat(rowJustDone+",", 50), ",")
		}
		w.Write([]byte(`{"data":[` + rows + `]}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// #71: running tasks must be listed, with the task show status convention.
func TestTaskListIncludesRunning(t *testing.T) {
	var q url.Values
	srv := taskServer(t, &q)
	out, err := runCLI(t, withCreds(srv, "task", "list", "--node", "pve-01", "-o", "json")...)
	if err != nil {
		t.Fatal(err)
	}
	var ts []protocol.TaskStatus
	if err := json.Unmarshal([]byte(out), &ts); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	want := [][3]string{{"vzdump", "running", ""}, {"qmstart", "stopped", "OK"}, {"qmigrate", "stopped", "migration aborted"}}
	if len(ts) != len(want) {
		t.Fatalf("got %d tasks, want %d: %s", len(ts), len(want), out)
	}
	for i, w := range want {
		if g := [3]string{ts[i].Type, ts[i].Status, ts[i].ExitStatus}; g != w {
			t.Errorf("task %d = %v, want %v", i, g, w)
		}
	}
}

func TestTaskListRunningAndVMIDFilters(t *testing.T) {
	var q url.Values
	srv := taskServer(t, &q)
	out, err := runCLI(t, withCreds(srv, "task", "list", "--node", "pve-01", "--running", "--vmid", "100", "-o", "value", "-c", "type", "-c", "id", "-c", "status")...)
	if err != nil {
		t.Fatal(err)
	}
	if q.Get("source") != "active" || q.Get("vmid") != "100" {
		t.Errorf("query = %v, want source=active and vmid=100", q)
	}
	// A finished but not yet archived task must not be reported as running.
	if f := strings.Fields(out); strings.Join(f, " ") != "vzdump 100 running" {
		t.Errorf("output = %q, want only the running vzdump of guest 100", out)
	}
}

func TestTaskListRejectsBadVMID(t *testing.T) {
	var q url.Values
	srv := taskServer(t, &q)
	if _, err := runCLI(t, withCreds(srv, "task", "list", "--vmid", "0")...); err == nil || !strings.Contains(err.Error(), "--vmid") {
		t.Fatalf("want a --vmid error, got %v", err)
	}
}

// PDM can't filter for running tasks, so it must refuse rather than print a
// list that could pass for "nothing is running".
func TestTaskListRunningRefusedOnPDM(t *testing.T) {
	for _, arg := range []string{"--running", "--vmid=100"} {
		_, err := runCLI(t, "--provider", "pdm", "--server", "http://127.0.0.1:1", "--token-id", "u@pam!c", "--token-secret", "s", "task", "list", arg)
		if err == nil || !strings.Contains(err.Error(), "not available via PDM") {
			t.Errorf("%s: want a PDM refusal, got %v", arg, err)
		}
	}
}

// #72: the container termproxy endpoint accepts no `serial`.
func TestTermproxyParams(t *testing.T) {
	if p := termproxyParams(domain.KindCT, 0); len(p) != 0 {
		t.Errorf("container params = %v, want none", p)
	}
	if p := termproxyParams(domain.KindVM, 1); p.Get("serial") != "serial1" {
		t.Errorf("vm params = %v, want serial=serial1", p)
	}
}
