package cli

import (
	"fmt"
	"sort"

	"github.com/spf13/cobra"

	"github.com/ciroiriarte/pve-cli/internal/output"
)

// noClusterDetail describes a /cluster/status reply without a "cluster" entry.
// PVE sends the same reply for a standalone node and for a cluster member whose
// pmxcfs started while corosync was down, so it must not claim either.
const noClusterDetail = "no cluster reported: standalone node, or a member started without corosync"

func newClusterStatusCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show quorum and node membership",
		Long: "Shows whether the cluster is quorate and lists its nodes. The table output\n" +
			"prints the cluster summary on stderr, so stdout holds only the node table;\n" +
			"json/yaml is PVE's native list (the cluster entry plus the nodes).\n\n" +
			"This command only reports: it exits 0 even without quorum. Use\n" +
			"`pc cluster check` for a verdict with exit codes.\n\n" +
			"PVE's API can intermittently still say \"quorate\" after quorum was lost\n" +
			"(reported for a two-node cluster with a QDevice on PVE 9.3.1,\n" +
			"https://bugzilla.proxmox.com/show_bug.cgi?id=8412); confirm with\n" +
			"`pvecm status` on a node. The API does not expose vote counts.",
		Example: "  pc cluster status\n" +
			"  pc cluster status -o json | jq '.[] | select(.type == \"cluster\") | .quorate'",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			p, err := a.Provider()
			if err != nil {
				return err
			}
			if err := ensurePVE(p, "cluster status", "or inspect a remote with `pc remote cluster status <remote>`"); err != nil {
				return err
			}
			rows, err := getRows(cmd.Context(), p, "/cluster/status", nil)
			if err != nil {
				return err
			}
			opts, err := a.outputOptions()
			if err != nil {
				return err
			}
			t, summary := clusterStatusTable(rows)
			if opts.Format == output.Table {
				fmt.Fprintln(stderrWriter(), summary)
			}
			return a.render(t)
		},
	}
}

// clusterStatusTable projects /cluster/status onto a node table and a one-line
// summary.
func clusterStatusTable(rows []map[string]any) (output.Tabular, string) {
	t := output.Tabular{Columns: []string{"node", "id", "ip", "online", "local"}, Raw: rows}
	var cluster map[string]any
	online := 0
	for _, r := range rows {
		switch str(r["type"]) {
		case "cluster":
			cluster = r
		case "node":
			if num(r["online"]) == 1 {
				online++
			}
			local := ""
			if num(r["local"]) == 1 {
				local = "yes"
			}
			t.Rows = append(t.Rows, []string{str(r["name"]), cell(r["nodeid"]), str(r["ip"]), yesNo(r["online"]), local})
		}
	}
	sort.Slice(t.Rows, func(i, j int) bool { return t.Rows[i][0] < t.Rows[j][0] })
	if cluster == nil {
		return t, noClusterDetail
	}
	quorate := yesNo(cluster["quorate"])
	if quorate == "" {
		quorate = "unknown"
	}
	return t, fmt.Sprintf("cluster: %s   quorate: %s   nodes: %d/%d online", str(cluster["name"]), quorate, online, len(t.Rows))
}
