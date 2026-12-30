package cli

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ciroiriarte/pve-cli/internal/domain"
	"github.com/ciroiriarte/pve-cli/internal/protocol"
	"github.com/ciroiriarte/pve-cli/internal/provider"
)

// newVMUnlockCmd is `qm unlock` over the API. PVE honours skiplock only for the
// user root@pam itself, and only on the VM config endpoint: containers have no
// equivalent (Proxmox bug 4478).
func newVMUnlockCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "unlock <vmid>",
		Short: "Clear a stale lock on a VM",
		Long: "Clears the lock that an interrupted backup, migration, snapshot or clone left on a\n" +
			"VM, like `qm unlock`. PVE only, and only with a root@pam password login:\n" +
			"Proxmox refuses API tokens here, root's included.\n\n" +
			"Refused while a task that may hold the lock is running, and for a hibernated VM\n" +
			"(lock \"suspended\"), which `pc vm start` resumes. Tasks on offline nodes, and work\n" +
			"started on a node outside PVE's task system, can't be seen: check those first.\n\n" +
			"Unlike `qm unlock`, this is a config update, so PVE also applies the other pending\n" +
			"changes of a stopped VM, as it would at the next start.\n\n" +
			"Containers can't be unlocked through the API; run `pct unlock <vmid>` on the node.",
		Example: "  pc vm unlock 100",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			p, err := a.Provider()
			if err != nil {
				return err
			}
			if err := ensurePVE(p, "vm unlock", ""); err != nil {
				return err
			}
			if a.settings.AuthType != "ticket" || a.settings.User != "root@pam" {
				return &protocol.APIError{Kind: protocol.KindAuth,
					Message: "vm unlock needs a root@pam password login: Proxmox refuses API tokens and other users here; use `pc auth login --user root@pam`, or run `qm unlock` on the node"}
			}
			// Any kind, so a container gets the pointer below.
			g, err := resolveGuest(ctx, p, guestKind, args[0], "")
			if err != nil {
				return err
			}
			if g.Kind == domain.KindCT {
				return fmt.Errorf("%d is a container, and Proxmox's API can't unlock containers; run `pct unlock %d` on node %s", g.VMID, g.VMID, g.Node)
			}
			base, err := guestBase(p, g)
			if err != nil {
				return err
			}
			// Read the config before the tasks: if a task finishes in between and
			// drops its lock, the digest no longer matches and PVE rejects the update.
			conf, err := readVMLock(ctx, p, base)
			if err != nil {
				return err
			}
			vm := fmt.Sprintf("VM %d (%s) on %s", g.VMID, g.Name, g.Node)
			switch conf.Lock {
			case "":
				fmt.Fprintf(stderrWriter(), "%s is not locked\n", vm)
				return nil
			case "suspended":
				return &protocol.APIError{Kind: protocol.KindConflict,
					Message: fmt.Sprintf("%s is hibernated, not stuck: `pc vm start %d` resumes it from the saved state", vm, g.VMID)}
			}
			if conf.Digest == "" {
				return fmt.Errorf("PVE returned no config digest for %s, so a concurrent change couldn't be detected; not unlocking", vm)
			}
			if err := ensureNoLockTask(ctx, p, g, conf.Lock, true); err != nil {
				return err
			}
			if conf.VMState != "" {
				fmt.Fprintf(stderrWriter(), "warning: %s still has saved memory (%s), usually from an interrupted hibernation, and its next start would load it. "+
					"If the VM has run since, that can corrupt its disks: after unlocking, run `pc vm config %d --set delete=vmstate` before starting it\n", vm, conf.VMState, g.VMID)
			}
			if err := confirm(a, fmt.Sprintf("clear the %q lock on %s?", conf.Lock, vm)); err != nil {
				return err
			}
			// A task may have started during the prompt. The digest doesn't show that:
			// it hashes the config text, which is the same if the same lock is set again.
			if !a.assumeYes {
				if err := ensureNoLockTask(ctx, p, g, conf.Lock, false); err != nil {
					return err
				}
			}
			_, err = p.Raw(ctx, "PUT", base+"/config", url.Values{
				"delete": {"lock"}, "skiplock": {"1"}, "digest": {conf.Digest},
			})
			if err != nil {
				if strings.Contains(err.Error(), "checksum mismatch") {
					return fmt.Errorf("%s changed after its lock was read, so nothing was unlocked; check `pc task list --running` and retry: %w", vm, err)
				}
				// PVE saves the config before it reports a pending change that failed.
				if after, rerr := readVMLock(ctx, p, base); rerr == nil && after.Lock == "" {
					return fmt.Errorf("%s is unlocked, but PVE reported an error while updating its config: %w", vm, err)
				}
				return err
			}
			after, err := readVMLock(ctx, p, base)
			if err != nil {
				return fmt.Errorf("unlock was sent, but reading %s back failed: %w", vm, err)
			}
			if after.Lock != "" {
				return fmt.Errorf("%s still has a %q lock after the unlock", vm, after.Lock)
			}
			fmt.Fprintf(stderrWriter(), "cleared the %q lock on %s\n", conf.Lock, vm)
			return nil
		},
	}
}

type vmLock struct {
	Lock    string `json:"lock"`
	Digest  string `json:"digest"`
	VMState string `json:"vmstate"` // saved memory of a hibernated VM
}

func readVMLock(ctx context.Context, p provider.Provider, base string) (vmLock, error) {
	var c vmLock
	body, err := p.Raw(ctx, "GET", base+"/config", url.Values{"current": {"1"}})
	if err != nil {
		return c, err
	}
	return c, protocol.DecodeData(body, &c)
}

// ensureNoLockTask refuses when a running task may hold the VM's lock. All
// online nodes are checked, because a migration runs on the source node; warn
// reports the offline ones.
func ensureNoLockTask(ctx context.Context, p provider.Provider, g domain.Guest, lock string, warn bool) error {
	nodes, err := p.ListNodes(ctx)
	if err != nil {
		return err
	}
	for _, n := range nodes {
		if n.Status == "offline" {
			if warn {
				fmt.Fprintf(stderrWriter(), "warning: node %s is offline; its tasks can't be checked\n", n.Name)
			}
			continue
		}
		tasks, err := p.ListTasks(ctx, provider.TaskFilter{Node: n.Name, Running: true})
		if err != nil {
			return fmt.Errorf("can't tell whether a task is still using VM %d: reading tasks on node %s: %w", g.VMID, n.Name, err)
		}
		for _, t := range tasks {
			if mayHoldLock(t, g, lock) {
				return &protocol.APIError{Kind: protocol.KindConflict,
					Message: fmt.Sprintf("VM %d may still be in use by a running %s task on node %s (%s); wait for it or stop it first", g.VMID, t.Type, t.Node, t.UPID)}
			}
		}
	}
	return nil
}

func mayHoldLock(t protocol.TaskStatus, g domain.Guest, lock string) bool {
	switch {
	case t.Type == "vncproxy" || t.Type == "spiceproxy": // an open console
		return false
	case t.ID == strconv.Itoa(g.VMID):
		return true
	case t.Type == "vzdump": // a backup of several guests has no id
		return t.ID == "" && t.Node == g.Node
	case t.Type == "qmclone": // locks the new VM, but is logged under the source
		return lock == "clone"
	}
	return false
}
