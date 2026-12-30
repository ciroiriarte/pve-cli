package cli

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"
)

type unlockServer struct {
	*httptest.Server
	lock     string            // current lock of VM 100 on pve-01
	tasks    map[string]string // node → active task rows
	taskFail string            // node whose task list answers 500
	putError string            // error text PVE answers to the PUT
	keepLock bool              // the PUT succeeds without clearing the lock
	puts     []string
	requests int
}

func newUnlockServer(t *testing.T, user string) *unlockServer {
	t.Helper()
	keyring.MockInit()
	s := &unlockServer{lock: "backup", tasks: map[string]string{}}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.requests++
		path := strings.TrimPrefix(r.URL.Path, "/api2/json")
		switch {
		case path == "/access/ticket":
			fmt.Fprintf(w, `{"data":{"username":%q,"ticket":"PVE:x","CSRFPreventionToken":"c"}}`, user)
		case path == "/cluster/resources", path == "/nodes":
			w.Write([]byte(`{"data":[
				{"type":"node","node":"pve-01","status":"online"},
				{"type":"node","node":"pve-02","status":"online"},
				{"type":"node","node":"pve-03","status":"offline"},
				{"type":"qemu","vmid":100,"name":"web","node":"pve-01","status":"stopped"},
				{"type":"lxc","vmid":200,"name":"ct1","node":"pve-02","status":"stopped"}]}`))
		case path == "/nodes/pve-01/qemu/100/config" && r.Method == http.MethodGet:
			if r.URL.Query().Get("current") != "1" {
				t.Errorf("config read without current=1: %s", r.URL)
			}
			if s.lock == "" {
				w.Write([]byte(`{"data":{"digest":"d2"}}`))
				return
			}
			fmt.Fprintf(w, `{"data":{"lock":%q,"digest":"d1"}}`, s.lock)
		case path == "/nodes/pve-01/qemu/100/config" && r.Method == http.MethodPut:
			_ = r.ParseForm()
			s.puts = append(s.puts, r.Form.Encode())
			if s.putError != "" {
				w.WriteHeader(http.StatusInternalServerError)
				fmt.Fprintf(w, `{"data":null,"message":%q}`, s.putError)
				return
			}
			if !s.keepLock {
				s.lock = ""
			}
			w.Write([]byte(`{"data":null}`))
		case strings.HasSuffix(path, "/tasks"):
			node := strings.Split(path, "/")[2]
			if node == "pve-03" {
				t.Error("asked the offline node for its tasks")
			}
			if r.URL.Query().Get("source") != "active" || r.URL.Query().Has("vmid") {
				t.Errorf("want all active tasks, got %s", r.URL)
			}
			if node == s.taskFail {
				http.Error(w, `{"data":null}`, http.StatusInternalServerError)
				return
			}
			fmt.Fprintf(w, `{"data":[%s]}`, s.tasks[node])
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(s.Close)
	writeConfig(t, "current_context: c\ncontexts:\n  c: {profile: p}\nprofiles:\n  p:\n    server: "+s.URL+
		"\n    auth: {type: ticket, user: \""+user+"\", secret: pw}\n")
	return s
}

func (s *unlockServer) run(t *testing.T, args ...string) (stderr string, err error) {
	t.Helper()
	stderr = captureStderr(t, func() { _, err = runCLI(t, append([]string{"vm", "unlock"}, args...)...) })
	return stderr, err
}

func runningTask(node, typ, id string) string {
	return fmt.Sprintf(`{"upid":"UPID:%s:0001ABCD:0F1E2D3C:65000000:%s:%s:root@pam:","node":%q,"type":%q,"id":%q,"user":"root@pam","status":"RUNNING"}`,
		node, typ, id, node, typ, id)
}

func TestVMUnlock(t *testing.T) {
	for _, arg := range []string{"100", "web"} {
		s := newUnlockServer(t, "root@pam")
		stderr, err := s.run(t, arg, "--yes")
		if err != nil {
			t.Fatal(err)
		}
		if len(s.puts) != 1 || s.puts[0] != "delete=lock&digest=d1&skiplock=1" {
			t.Errorf("PUTs = %q", s.puts)
		}
		if !strings.Contains(stderr, `cleared the "backup" lock on VM 100 (web) on pve-01`) || !strings.Contains(stderr, "pve-03 is offline") {
			t.Errorf("stderr = %q", stderr)
		}
	}
}

// Every refusal happens before the PUT.
func TestVMUnlockRefusals(t *testing.T) {
	cases := []struct {
		name  string
		setup func(*unlockServer)
		args  []string
		want  string
		exit  int
	}{
		{"needs confirmation", nil, []string{"100"}, `clear the "backup" lock on VM 100 (web) on pve-01?`, ExitGeneric},
		{"container", nil, []string{"200", "--yes"}, "pct unlock 200` on node pve-02", ExitGeneric},
		{"hibernated", func(s *unlockServer) { s.lock = "suspended" }, []string{"100", "--yes"}, "pc vm start 100", ExitAPIServer},
		{"task on its node", func(s *unlockServer) { s.tasks["pve-01"] = runningTask("pve-01", "vzdump", "100") },
			[]string{"100", "--yes"}, "running vzdump task on node pve-01", ExitAPIServer},
		{"task on another node", func(s *unlockServer) { s.tasks["pve-02"] = runningTask("pve-02", "qmigrate", "100") },
			[]string{"100", "--yes"}, "running qmigrate task on node pve-02", ExitAPIServer},
		{"backup of several guests", func(s *unlockServer) { s.tasks["pve-01"] = runningTask("pve-01", "vzdump", "") },
			[]string{"100", "--yes"}, "running vzdump task", ExitAPIServer},
		{"clone target", func(s *unlockServer) {
			s.lock = "clone"
			s.tasks["pve-02"] = runningTask("pve-02", "qmclone", "300")
		}, []string{"100", "--yes"}, "running qmclone task", ExitAPIServer},
		{"unreadable tasks", func(s *unlockServer) { s.taskFail = "pve-02" }, []string{"100", "--yes"}, "reading tasks on node pve-02", ExitAPIServer},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := newUnlockServer(t, "root@pam")
			if c.setup != nil {
				c.setup(s)
			}
			_, err := s.run(t, c.args...)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want %q", err, c.want)
			}
			if got := ExitCodeFor(err); got != c.exit {
				t.Errorf("exit = %d, want %d", got, c.exit)
			}
			if len(s.puts) != 0 {
				t.Errorf("sent %q", s.puts)
			}
		})
	}
}

func TestVMUnlockIgnoresUnrelatedTasks(t *testing.T) {
	s := newUnlockServer(t, "root@pam")
	s.tasks["pve-01"] = strings.Join([]string{
		runningTask("pve-01", "vncproxy", "100"), // an open console
		runningTask("pve-01", "vzdump", "101"),
		runningTask("pve-01", "qmclone", "300"), // the lock isn't "clone"
	}, ",")
	s.tasks["pve-02"] = runningTask("pve-02", "vzdump", "") // backs up pve-02's guests only
	if _, err := s.run(t, "100", "--yes"); err != nil || len(s.puts) != 1 {
		t.Errorf("err = %v, PUTs = %q", err, s.puts)
	}
}

func TestVMUnlockNotLocked(t *testing.T) {
	s := newUnlockServer(t, "root@pam")
	s.lock = ""
	stderr, err := s.run(t, "100")
	if err != nil || !strings.Contains(stderr, "is not locked") || len(s.puts) != 0 {
		t.Errorf("err = %v, stderr = %q, PUTs = %q", err, stderr, s.puts)
	}
}

func TestVMUnlockNeedsRootTicket(t *testing.T) {
	const want = "root@pam password login"
	s := newUnlockServer(t, "admin@pve")
	if _, err := s.run(t, "100", "--yes"); err == nil || !strings.Contains(err.Error(), want) || ExitCodeFor(err) != ExitAuthConfig {
		t.Errorf("other user: err = %v", err)
	}
	if _, err := runCLI(t, "--server", s.URL, "--token-id", "root@pam!c", "--token-secret", "x", "vm", "unlock", "100", "--yes"); err == nil ||
		!strings.Contains(err.Error(), want) || ExitCodeFor(err) != ExitAuthConfig {
		t.Errorf("token: err = %v", err)
	}
	if s.requests != 0 {
		t.Errorf("sent %d requests", s.requests)
	}
	if _, err := runCLI(t, "--provider", "pdm", "--server", s.URL, "--token-id", "root@pam!c", "--token-secret", "x", "vm", "unlock", "100"); err == nil ||
		!strings.Contains(err.Error(), "current provider: pdm") {
		t.Errorf("pdm: err = %v", err)
	}
}

func TestVMUnlockFailures(t *testing.T) {
	s := newUnlockServer(t, "root@pam")
	s.putError = "checksum mismatch (file change by other user?)"
	if _, err := s.run(t, "100", "--yes"); err == nil || !strings.Contains(err.Error(), "changed after its lock was read") || ExitCodeFor(err) != ExitAPIServer {
		t.Errorf("digest mismatch: err = %v", err)
	}
	s.putError, s.keepLock = "", true
	if _, err := s.run(t, "100", "--yes"); err == nil || !strings.Contains(err.Error(), "still has") {
		t.Errorf("lock kept: err = %v", err)
	}
}
