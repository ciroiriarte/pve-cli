package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime/multipart"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ciroiriarte/pve-cli/internal/output"
	"github.com/ciroiriarte/pve-cli/internal/protocol"
	"github.com/ciroiriarte/pve-cli/internal/provider"
)

// rawListTabular GETs a list endpoint via Raw and projects the chosen columns.
func rawListTabular(ctx context.Context, p provider.Provider, path string, q url.Values, cols []string) (output.Tabular, error) {
	rows, err := getRows(ctx, p, path, q)
	if err != nil {
		return output.Tabular{}, err
	}
	t := output.Tabular{Columns: cols, Raw: rows}
	for _, r := range rows {
		cells := make([]string, len(cols))
		for i, c := range cols {
			if v, ok := r[c]; ok && v != nil {
				cells[i] = formatCell(v)
			}
		}
		t.Rows = append(t.Rows, cells)
	}
	return t, nil
}

// formatCell renders a decoded JSON value for table display. JSON numbers
// decode to float64; integral ones are shown as plain integers (not 6.5e+09).
func formatCell(v any) string {
	if f, ok := v.(float64); ok && f == float64(int64(f)) {
		return strconv.FormatInt(int64(f), 10)
	}
	return fmt.Sprintf("%v", v)
}

// rawObjectKV GETs a single-object endpoint via Raw and renders sorted key/value rows.
func rawObjectKV(ctx context.Context, p provider.Provider, path string) (output.Tabular, error) {
	o, err := getObject(ctx, p, path)
	if err != nil {
		return output.Tabular{}, err
	}
	return kvTable(o), nil
}

// getRows GETs a list endpoint and decodes its native rows.
func getRows(ctx context.Context, p provider.Provider, path string, q url.Values) ([]map[string]any, error) {
	body, err := p.Raw(ctx, "GET", path, q)
	if err != nil {
		return nil, err
	}
	var rows []map[string]any
	err = protocol.DecodeData(body, &rows)
	return rows, err
}

// getObject GETs a single-object endpoint and decodes the native object.
func getObject(ctx context.Context, p provider.Provider, path string) (map[string]any, error) {
	body, err := p.Raw(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}
	var o map[string]any
	err = protocol.DecodeData(body, &o)
	return o, err
}

// nodeStorageTable shows one node's storages. PVE reports zero sizes for a
// storage that isn't active; those cells stay empty.
func nodeStorageTable(rows []map[string]any) output.Tabular {
	t := output.Tabular{Columns: []string{"storage", "type", "content", "active", "used", "avail", "total", "percent"}, Raw: rows}
	for _, r := range rows {
		used, avail, total := "", "", ""
		if num(r["total"]) > 0 {
			used, avail, total = bytesCell(r["used"]), bytesCell(r["avail"]), bytesCell(r["total"])
		}
		t.Rows = append(t.Rows, []string{str(r["storage"]), str(r["type"]), str(r["content"]), yesNo(r["active"]),
			used, avail, total, percentCell(r["used"], r["total"])})
	}
	return t
}

// storageUsageTable shows /cluster/resources?type=storage. A shared storage
// gets one row, plus one for each node where it isn't available. PVE keeps
// returning the last known figures of an offline node as "available", so those
// rows say "node offline" and show no usage.
func storageUsageTable(rows, nodes []map[string]any) output.Tabular {
	t := output.Tabular{Columns: []string{"storage", "node", "type", "status", "used", "total", "percent"}, Raw: rows}
	sorted := slices.Clone(rows) // Raw keeps PVE's order
	sort.SliceStable(sorted, func(i, j int) bool {
		if a, b := str(sorted[i]["storage"]), str(sorted[j]["storage"]); a != b {
			return a < b
		}
		return str(sorted[i]["node"]) < str(sorted[j]["node"])
	})
	nodeStatus := map[string]string{} // online, offline or unknown
	for _, n := range nodes {
		nodeStatus[str(n["node"])] = str(n["status"])
	}
	shared := map[string]int{}        // storage → its row
	sharedFrom := map[string]string{} // storage → node that row came from
	for _, r := range sorted {
		name, node := str(r["storage"]), str(r["node"])
		used, total := "", ""
		if num(r["maxdisk"]) > 0 {
			used, total = bytesCell(r["disk"]), bytesCell(r["maxdisk"])
		}
		row := []string{name, node, str(r["plugintype"]), str(r["status"]), used, total, percentCell(r["disk"], r["maxdisk"])}
		if nodeStatus[node] == "offline" {
			t.Rows = append(t.Rows, []string{name, node, str(r["plugintype"]), "node offline", "", "", ""})
			continue
		}
		if num(r["shared"]) == 1 && str(r["status"]) == "available" {
			row[1] = "(shared)"
			if i, seen := shared[name]; seen {
				// Prefer a row with usage, then one from a node known to be online.
				better := nodeStatus[node] == "online" && nodeStatus[sharedFrom[name]] != "online"
				if used != "" && (t.Rows[i][4] == "" || better) {
					t.Rows[i], sharedFrom[name] = row, node
				}
				continue
			}
			shared[name], sharedFrom[name] = len(t.Rows), node
		}
		t.Rows = append(t.Rows, row)
	}
	return t
}

// storageStatusTable is kvTable with readable sizes, flags and a percentage.
func storageStatusTable(st map[string]any) output.Tabular {
	t := kvTable(st)
	for _, row := range t.Rows {
		switch v := st[row[0]]; row[0] {
		case "active", "enabled", "shared":
			row[1] = yesNo(v)
		case "used", "avail", "total":
			row[1] = ""
			if num(st["total"]) > 0 {
				row[1] = bytesCell(v)
			}
		default:
			switch v.(type) {
			case nil, map[string]any, []any:
				row[1] = ""
			}
		}
	}
	if pct := percentCell(st["used"], st["total"]); pct != "" {
		t.Rows = append(t.Rows, []string{"percent", pct})
	}
	return t
}

func newStorageCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{Use: "storage", Aliases: []string{"store"}, Short: "Inspect storage"}

	var listNode string
	var listUsage bool
	list := &cobra.Command{
		Use: "list", Short: "List storage (configuration, or usage with --usage/--node)", Args: cobra.NoArgs,
		Long: "Lists the storage configuration. --usage shows how full each storage is across\n" +
			"the cluster, and --node shows one node's storages with their usage.\n\n" +
			"PVE reports a shared storage once per node. The --usage table shows it once,\n" +
			"plus a row for each node where it isn't available. json/yaml has every row as\n" +
			"PVE returns it, including old figures for offline nodes.",
		Example: "  pc storage list\n" +
			"  pc storage list --usage\n" +
			"  pc storage list --node pve-01",
		RunE: func(cmd *cobra.Command, _ []string) error {
			p, err := a.Provider()
			if err != nil {
				return err
			}
			if listUsage {
				if err := ensurePVE(p, "storage list --usage", ""); err != nil {
					return err
				}
				rows, err := getRows(cmd.Context(), p, "/cluster/resources", url.Values{"type": {"storage"}})
				if err != nil {
					return err
				}
				var nodes []map[string]any
				if !a.machineOutput() { // only the table uses them
					nodes, err = getRows(cmd.Context(), p, "/cluster/resources", url.Values{"type": {"node"}})
					if err != nil {
						return err
					}
				}
				return a.render(storageUsageTable(rows, nodes))
			}
			if listNode != "" {
				rows, err := getRows(cmd.Context(), p, fmt.Sprintf("/nodes/%s/storage", listNode), nil)
				if err != nil {
					return err
				}
				return a.render(nodeStorageTable(rows))
			}
			t, err := rawListTabular(cmd.Context(), p, "/storage", nil, []string{"storage", "type", "content"})
			if err != nil {
				return err
			}
			return a.render(t)
		},
	}
	list.Flags().StringVar(&listNode, "node", "", "show one node's storages with usage")
	list.Flags().BoolVar(&listUsage, "usage", false, "show usage across the cluster")
	list.MarkFlagsMutuallyExclusive("node", "usage")

	show := &cobra.Command{
		Use: "show <id>", Short: "Show a storage definition", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := a.Provider()
			if err != nil {
				return err
			}
			t, err := rawObjectKV(cmd.Context(), p, "/storage/"+args[0])
			if err != nil {
				return err
			}
			return a.render(t)
		},
	}

	content := &cobra.Command{Use: "content", Short: "Storage content (ISOs, templates, backups)"}
	var cNode, cType string
	contentList := &cobra.Command{
		Use: "list <storage>", Short: "List content of a storage", Args: cobra.ExactArgs(1),
		Example: "  pc storage content list local --node pve-01 --type backup",
		RunE: func(cmd *cobra.Command, args []string) error {
			if cNode == "" {
				return fmt.Errorf("--node is required (content is node-scoped)")
			}
			p, err := a.Provider()
			if err != nil {
				return err
			}
			q := url.Values{}
			if cType != "" {
				q.Set("content", cType)
			}
			t, err := rawListTabular(cmd.Context(), p, fmt.Sprintf("/nodes/%s/storage/%s/content", cNode, args[0]), q,
				[]string{"volid", "content", "format", "size", "vmid"})
			if err != nil {
				return err
			}
			return a.render(t)
		},
	}
	contentList.Flags().StringVar(&cNode, "node", "", "node (required)")
	contentList.Flags().StringVar(&cType, "type", "", "filter by content type (backup|iso|images|vztmpl|...)")

	var delNode string
	contentDelete := &cobra.Command{
		Use: "delete <storage> <volume>", Aliases: []string{"rm"}, Short: "Delete a volume (backup/ISO/image)", Args: cobra.ExactArgs(2),
		Example: "  pc storage content delete local backup/vzdump-qemu-100-...vma.zst --node pve-01",
		RunE: func(cmd *cobra.Command, args []string) error {
			if delNode == "" {
				return fmt.Errorf("--node is required (content is node-scoped)")
			}
			p, err := a.Provider()
			if err != nil {
				return err
			}
			if err := confirm(a, fmt.Sprintf("delete volume %q from %s on %s?", args[1], args[0], delNode)); err != nil {
				return err
			}
			return rawMutate(cmd.Context(), a, p, "DELETE",
				fmt.Sprintf("/nodes/%s/storage/%s/content/%s", delNode, args[0], args[1]), nil,
				"delete "+args[1], true, 0)
		},
	}
	contentDelete.Flags().StringVar(&delNode, "node", "", "node (required)")
	content.AddCommand(contentList, contentDelete, newStorageUploadCmd(a))

	var statusNode string
	status := &cobra.Command{
		Use: "status <storage>", Short: "Show storage usage/status on a node", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := a.Provider()
			if err != nil {
				return err
			}
			// Shared storage (NFS/CephFS/PBS) reports the same from any node;
			// default to an online node. Pass --node for node-local storage.
			n, err := nodeOrAuto(cmd.Context(), p, statusNode)
			if err != nil {
				return err
			}
			st, err := getObject(cmd.Context(), p, fmt.Sprintf("/nodes/%s/storage/%s/status", n, args[0]))
			if err != nil {
				return err
			}
			return a.render(storageStatusTable(st))
		},
	}
	status.Flags().StringVar(&statusNode, "node", "", "node to query (optional; defaults to an online node)")

	var pruneNode, pruneVMID string
	var pruneApply bool
	prune := &cobra.Command{
		Use: "prune-backups <storage>", Short: "List (or apply) backup retention pruning", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if pruneNode == "" {
				return fmt.Errorf("--node is required")
			}
			p, err := a.Provider()
			if err != nil {
				return err
			}
			q := url.Values{}
			if pruneVMID != "" {
				q.Set("vmid", pruneVMID)
			}
			path := fmt.Sprintf("/nodes/%s/storage/%s/prunebackups", pruneNode, args[0])
			if !pruneApply {
				return a.renderGetQuery(cmd, p, path, q, "volid", "type", "vmid", "mark")
			}
			if err := confirm(a, fmt.Sprintf("apply pruning on %s/%s (deletes old backups)?", pruneNode, args[0])); err != nil {
				return err
			}
			return rawMutate(cmd.Context(), a, p, "DELETE", path, q, "prune backups on "+args[0], true, 0)
		},
	}
	prune.Flags().StringVar(&pruneNode, "node", "", "node (required)")
	prune.Flags().StringVar(&pruneVMID, "vmid", "", "limit to a vmid")
	prune.Flags().BoolVar(&pruneApply, "apply", false, "actually delete (default: dry-run list)")

	cmd.AddCommand(list, show, content, status, prune)
	return cmd
}

// uploader is the optional provider capability for multipart file uploads
// (PVE-only). PDM has no storage-upload API, so it simply won't satisfy it.
type uploader interface {
	RawBody(ctx context.Context, method, path, contentType string, body io.Reader, contentLength int64) ([]byte, error)
}

// detectUploadContent guesses the storage content type from a filename, so the
// user rarely needs --content. Empty means "couldn't tell".
func detectUploadContent(name string) string {
	low := strings.ToLower(name)
	switch {
	case strings.HasSuffix(low, ".iso"):
		return "iso"
	case strings.HasSuffix(low, ".tar.gz"), strings.HasSuffix(low, ".tgz"),
		strings.HasSuffix(low, ".tar.xz"), strings.HasSuffix(low, ".txz"),
		strings.HasSuffix(low, ".tar.zst"), strings.HasSuffix(low, ".tar.bz2"):
		return "vztmpl"
	}
	return ""
}

func newStorageUploadCmd(a *app) *cobra.Command {
	var node, content, filename, checksum, checksumAlgo string
	var wait, noWait bool
	var timeout int
	cmd := &cobra.Command{
		Use:   "upload <storage> <file>",
		Short: "Upload an ISO, container template, or snippet to a storage",
		Long: "Streams a local file to a storage via the multipart upload API. The content\n" +
			"type is auto-detected from the extension (.iso -> iso; .tar.{gz,xz,zst} ->\n" +
			"vztmpl); override with --content. Returns a task (use --wait/--no-wait).",
		Example: "  pc storage content upload local /isos/debian-13.iso\n" +
			"  pc storage content upload local tmpl.tar.zst --content vztmpl --node pve-01",
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			storage, srcPath := args[0], args[1]
			p, err := a.Provider()
			if err != nil {
				return err
			}
			up, ok := p.(uploader)
			if !ok {
				return fmt.Errorf("upload is only available with the pve provider (not %s)", p.Name())
			}

			name := filename
			if name == "" {
				name = filepath.Base(srcPath)
			}
			ctype := content
			if ctype == "" {
				if ctype = detectUploadContent(name); ctype == "" {
					return fmt.Errorf("cannot detect content type for %q; pass --content iso|vztmpl|snippets|import", name)
				}
			}
			if checksum != "" && checksumAlgo == "" {
				return fmt.Errorf("--checksum-algorithm is required with --checksum (md5|sha1|sha256|sha512)")
			}
			if checksumAlgo != "" && checksum == "" {
				// Otherwise the algorithm is silently dropped and nothing is verified.
				return fmt.Errorf("--checksum is required with --checksum-algorithm")
			}

			f, err := os.Open(srcPath)
			if err != nil {
				return err
			}
			defer f.Close()
			fi, err := f.Stat()
			if err != nil {
				return err
			}

			// Storage content is node-scoped; shared storage (NFS/CephFS/PBS) is
			// reachable from any online node, node-local needs the right --node.
			n, err := nodeOrAuto(cmd.Context(), p, node)
			if err != nil {
				return err
			}

			// pveproxy rejects chunked transfer-encoding, so we must send a
			// Content-Length. Build the multipart prefix (fields + file header) and
			// suffix (closing boundary) into a buffer to measure them exactly, then
			// stream prefix -> file -> suffix so the file itself never buffers.
			var buf bytes.Buffer
			mw := multipart.NewWriter(&buf)
			if err := mw.WriteField("content", ctype); err != nil {
				return err
			}
			// Field order is load-bearing (#28): pveproxy's streaming parser
			// (PVE::APIServer::AnyEvent::file_upload_multipart) extracts the
			// pre-file parts in a fixed sequence — content, checksum-algorithm,
			// checksum — with a regex that spans parts when they're out of
			// order, dies on the bad Content-Disposition, and drops the
			// connection mid-upload (client sees "broken pipe").
			if checksum != "" {
				if err := mw.WriteField("checksum-algorithm", checksumAlgo); err != nil {
					return err
				}
				if err := mw.WriteField("checksum", checksum); err != nil {
					return err
				}
			}
			if _, err := mw.CreateFormFile("filename", name); err != nil {
				return err
			}
			prefixLen := buf.Len()
			if err := mw.Close(); err != nil { // appends the closing boundary
				return err
			}
			prefix := buf.Bytes()[:prefixLen]
			suffix := buf.Bytes()[prefixLen:]
			contentLength := int64(len(prefix)) + fi.Size() + int64(len(suffix))
			reader := io.MultiReader(bytes.NewReader(prefix), f, bytes.NewReader(suffix))

			path := fmt.Sprintf("/nodes/%s/storage/%s/upload", n, storage)
			body, err := up.RawBody(cmd.Context(), "POST", path, mw.FormDataContentType(), reader, contentLength)
			if err != nil {
				return err
			}
			// The upload runs as a task; reuse rawMutate's strict response
			// handling and the shared wait/print UX (#32).
			label := fmt.Sprintf("upload %s -> %s", name, storage)
			if data, err := mutationData(body, label); err == nil && (data == nil || data == "") {
				fmt.Fprintf(stderrWriter(), "uploaded %s to %s\n", name, storage)
				return nil
			}
			return handleMutationResponse(cmd.Context(), a, p, body, label, wait && !noWait, timeout)
		},
	}
	cmd.Flags().StringVar(&node, "node", "", "node to upload through (optional; defaults to an online node)")
	cmd.Flags().StringVar(&content, "content", "", "content type: iso|vztmpl|snippets|import (auto-detected from extension)")
	cmd.Flags().StringVar(&filename, "filename", "", "stored filename (defaults to the source basename)")
	cmd.Flags().StringVar(&checksum, "checksum", "", "expected checksum of the file")
	cmd.Flags().StringVar(&checksumAlgo, "checksum-algorithm", "", "checksum algorithm (md5|sha1|sha256|sha512)")
	waitFlags(cmd, &wait, &noWait, &timeout)
	return cmd
}

func newBackupCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{Use: "backup", Short: "Create and list backups"}

	var storage, mode string
	var noWait bool
	var timeout int
	create := &cobra.Command{
		Use: "create <vmid>", Short: "Back up a guest (vzdump)", Args: cobra.ExactArgs(1),
		Example: "  pc backup create 100 --storage backup-nfs --mode snapshot",
		RunE: func(cmd *cobra.Command, args []string) error {
			if storage == "" {
				return fmt.Errorf("--storage is required")
			}
			p, err := a.Provider()
			if err != nil {
				return err
			}
			// vzdump is a PVE node path; PDM doesn't proxy it.
			if err := ensurePVE(p, "backup create", "or use `pc raw` against the remote"); err != nil {
				return err
			}
			// vzdump is node-scoped; resolve the guest's node (vm or ct).
			g, err := p.ResolveGuest(cmd.Context(), atoiOr(args[0]))
			if err != nil {
				return err
			}
			params := url.Values{"vmid": {args[0]}, "storage": {storage}}
			if mode != "" {
				params.Set("mode", mode)
			}
			return rawMutate(cmd.Context(), a, p, "POST", fmt.Sprintf("/nodes/%s/vzdump", g.Node), params,
				fmt.Sprintf("backup guest %d", g.VMID), !noWait, timeout)
		},
	}
	create.Flags().StringVar(&storage, "storage", "", "target storage (required)")
	create.Flags().StringVar(&mode, "mode", "", "snapshot|suspend|stop")
	create.Flags().BoolVar(&noWait, "no-wait", false, "return immediately with the task id")
	create.Flags().IntVar(&timeout, "wait-timeout", 0, "seconds to wait (0 = no limit)")

	var lNode, lStorage string
	list := &cobra.Command{
		Use: "list", Short: "List backup volumes on a storage", Args: cobra.NoArgs,
		Example: "  pc backup list --storage backup-nfs",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if lStorage == "" {
				return fmt.Errorf("--storage is required")
			}
			p, err := a.Provider()
			if err != nil {
				return err
			}
			// Backups on shared storage are visible from any node; default to an
			// online one. Pass --node to target node-local storage.
			n, err := nodeOrAuto(cmd.Context(), p, lNode)
			if err != nil {
				return err
			}
			t, err := rawListTabular(cmd.Context(), p,
				fmt.Sprintf("/nodes/%s/storage/%s/content", n, lStorage),
				url.Values{"content": {"backup"}},
				[]string{"volid", "format", "size", "vmid", "ctime"})
			if err != nil {
				return err
			}
			return a.render(t)
		},
	}
	list.Flags().StringVar(&lNode, "node", "", "node to query (optional; defaults to an online node)")
	list.Flags().StringVar(&lStorage, "storage", "", "storage (required)")

	cmd.AddCommand(create, list, newBackupJobCmd(a))
	return cmd
}

// newBackupJobCmd manages scheduled backup jobs (cluster/backup).
func newBackupJobCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{Use: "job", Short: "Manage scheduled backup jobs"}
	cmd.AddCommand(
		anyGet(a, "list", "List backup jobs", 0, func([]string) string { return "/cluster/backup" }, "id", "schedule", "storage", "enabled", "mode"),
		anyGet(a, "show <id>", "Show a backup job", 1, func(a []string) string { return "/cluster/backup/" + a[0] }),
	)
	var set []string
	var jStorage, jSchedule, jMode, jVMID string
	var jAll, jEnabled bool
	create := &cobra.Command{
		Use: "create", Short: "Create a scheduled backup job", Args: cobra.NoArgs,
		Example: "  pc backup job create --storage backup-nfs --schedule '02:00' --all\n" +
			"  pc backup job create --storage backup-nfs --vmid 100,101 --mode snapshot",
		RunE: func(cmd *cobra.Command, _ []string) error {
			p, err := a.Provider()
			if err != nil {
				return err
			}
			base := map[string]string{
				"storage":  jStorage,
				"schedule": jSchedule,
				"mode":     jMode,
				"vmid":     jVMID,
			}
			// Booleans map to 0/1 only when the user set them, so the API keeps
			// its own defaults otherwise.
			if cmd.Flags().Changed("all") {
				base["all"] = boolParam(jAll)
			}
			if cmd.Flags().Changed("enabled") {
				base["enabled"] = boolParam(jEnabled)
			}
			params, err := mergeSet(base, set)
			if err != nil {
				return err
			}
			return rawMutate(cmd.Context(), a, p, "POST", "/cluster/backup", params, "create backup job", true, 0)
		},
	}
	create.Flags().StringVar(&jStorage, "storage", "", "target storage")
	create.Flags().StringVar(&jSchedule, "schedule", "", "schedule (e.g. '02:00' or 'mon..fri 22:00')")
	create.Flags().StringVar(&jMode, "mode", "", "snapshot|suspend|stop")
	create.Flags().StringVar(&jVMID, "vmid", "", "comma-separated guest ids to back up")
	create.Flags().BoolVar(&jAll, "all", false, "back up all guests")
	create.Flags().BoolVar(&jEnabled, "enabled", true, "whether the job is enabled")
	create.Flags().StringArrayVar(&set, "set", nil, "any other field key=value (escape hatch, repeatable)")
	del := &cobra.Command{
		Use: "delete <id>", Aliases: []string{"rm"}, Short: "Delete a backup job", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := a.Provider()
			if err != nil {
				return err
			}
			if err := confirm(a, fmt.Sprintf("delete backup job %q?", args[0])); err != nil {
				return err
			}
			return rawMutate(cmd.Context(), a, p, "DELETE", "/cluster/backup/"+args[0], nil, "delete backup job "+args[0], true, 0)
		},
	}
	cmd.AddCommand(create, del)
	return cmd
}

func atoiOr(s string) int {
	n := 0
	fmt.Sscanf(s, "%d", &n)
	return n
}
