package cli

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// #74: a locked guest is visible in the lists; the lock column appears only
// when a listed guest is locked.
func TestGuestListsShowLock(t *testing.T) {
	const (
		vm     = `{"type":"qemu","vmid":100,"name":"web","node":"pve-01","status":"running"}`
		vmLock = `{"type":"qemu","vmid":101,"name":"db","node":"pve-01","status":"stopped","lock":"backup"}`
		ct     = `{"type":"lxc","vmid":200,"name":"ct1","node":"pve-01","status":"stopped"}`
		ctLock = `{"type":"lxc","vmid":201,"name":"ct2","node":"pve-01","status":"stopped","lock":"snapshot"}`
	)
	cases := []struct {
		name, kind, rows string
		want             map[int]string // vmid → lock
	}{
		{"mixed", "guest", vm + "," + vmLock + "," + ct + "," + ctLock, map[int]string{100: "", 101: "backup", 200: "", 201: "snapshot"}},
		{"unlocked", "guest", vm + "," + ct, map[int]string{100: "", 200: ""}},
		{"vm all locked", "vm", vmLock, map[int]string{101: "backup"}},
		// The locked VM is filtered out, so the ct table needs no lock column.
		{"lock on another kind", "ct", vmLock + "," + ct, map[int]string{200: ""}},
		{"ct locked", "ct", ctLock + "," + ct, map[int]string{200: "", 201: "snapshot"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Write([]byte(`{"data":[` + c.rows + `]}`))
			}))
			defer srv.Close()

			out, err := runCLI(t, withCreds(srv, c.kind, "list", "-o", "json")...)
			if err != nil {
				t.Fatal(err)
			}
			var got []map[string]any
			if err := json.Unmarshal([]byte(out), &got); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if len(got) != len(c.want) {
				t.Fatalf("got %d guests, want %d:\n%s", len(got), len(c.want), out)
			}
			anyLocked := false
			for _, g := range got {
				want := c.want[int(g["vmid"].(float64))]
				lock, present := g["lock"]
				if present != (want != "") || (present && lock != want) {
					t.Errorf("guest %v: lock = %v (present %v), want %q", g["vmid"], lock, present, want)
				}
				anyLocked = anyLocked || want != ""
			}

			table, err := runCLI(t, withCreds(srv, c.kind, "list")...)
			if err != nil {
				t.Fatal(err)
			}
			header, _, _ := strings.Cut(table, "\n")
			if strings.Contains(header, "LOCK") != anyLocked {
				t.Errorf("lock column shown = %v, want %v:\n%s", !anyLocked, anyLocked, table)
			}
			if !anyLocked {
				return
			}
			value, err := runCLI(t, withCreds(srv, c.kind, "list", "-o", "value", "-c", "vmid", "-c", "lock")...)
			if err != nil {
				t.Fatal(err)
			}
			for id, lock := range c.want {
				row := strings.TrimSpace(fmt.Sprintf("%d %s", id, lock))
				if !slices.ContainsFunc(strings.Split(value, "\n"), func(l string) bool { return strings.TrimSpace(l) == row }) {
					t.Errorf("no row %q in:\n%s", row, value)
				}
			}
		})
	}
}
