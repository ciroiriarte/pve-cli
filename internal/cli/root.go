// Package cli builds the cobra command tree — the curated, stable UX surface.
package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/ciroiriarte/pve-cli/internal/config"
	"github.com/ciroiriarte/pve-cli/internal/output"
	"github.com/ciroiriarte/pve-cli/internal/provider"
	"github.com/ciroiriarte/pve-cli/internal/version"

	// Register backend providers.
	_ "github.com/ciroiriarte/pve-cli/internal/provider/pbs"
	_ "github.com/ciroiriarte/pve-cli/internal/provider/pdm"
	_ "github.com/ciroiriarte/pve-cli/internal/provider/pve"
)

// providersAnnotation lists the backends a top-level command works on
// (comma-separated). Commands without it are PVE/PDM commands: the PVE API
// surface, optionally proxied by PDM — neither of which exists on PBS.
const providersAnnotation = "pc.providers"

// defaultProviders is the backend set of an unannotated command.
const defaultProviders = "pve,pdm"

// allProviders marks backend-agnostic commands (tasks, raw/api, config, auth…).
const allProviders = "pve,pdm,pbs"

// knownProviders are the provider names the gate understands.
var knownProviders = map[string]bool{"pve": true, "pdm": true, "pbs": true}

func forProviders(c *cobra.Command, providers string) *cobra.Command {
	if c.Annotations == nil {
		c.Annotations = map[string]string{}
	}
	c.Annotations[providersAnnotation] = providers
	return c
}

// CommandSupports reports whether the top-level command named top runs on
// provider (per its forProviders annotation; unannotated = pve,pdm). found is
// false when root has no such command. Used by cmd/coverage so each provider's
// coverage only counts commands the gate allows on it.
func CommandSupports(root *cobra.Command, top, provider string) (supported, found bool) {
	for _, c := range root.Commands() {
		if c.Name() != top {
			continue
		}
		for _, p := range strings.Split(orElse(c.Annotations[providersAnnotation], defaultProviders), ",") {
			if p == provider {
				return true, true
			}
		}
		return false, true
	}
	return false, false
}

// topLevel returns c's ancestor directly below the root (or c itself).
func topLevel(c *cobra.Command) *cobra.Command {
	for c.HasParent() && c.Parent().HasParent() {
		c = c.Parent()
	}
	return c
}

// providerGate refuses a command on a backend it doesn't support, naming the
// current provider (design decision #9). PBS shares almost none of the PVE
// API, so without this a `pc vm list` against a PBS server would surface as an
// opaque 404 rather than a clear "not on PBS". Cobra's own help/completion
// commands and the backend-agnostic ones (allProviders: config, context, auth,
// version, task, raw, …) always pass, so a broken config can still be
// repaired. An unknown provider name also passes: provider.New then reports
// "unknown provider" for commands that actually need a backend.
func providerGate(c *cobra.Command, current string) error {
	top := topLevel(c)
	if !top.HasParent() {
		return nil // the root itself
	}
	switch top.Name() {
	case "help", "completion", cobra.ShellCompRequestCmd, cobra.ShellCompNoDescRequestCmd:
		return nil
	}
	if !knownProviders[current] {
		return nil
	}
	supported := orElse(top.Annotations[providersAnnotation], defaultProviders)
	for _, p := range strings.Split(supported, ",") {
		if p == current {
			return nil
		}
	}
	switch {
	case top.Name() == "pbs" && current == "pbs":
		return fmt.Errorf("`pc pbs` inspects PBS remotes through PDM (current provider: pbs); against a PBS server use `pc datastore …`")
	case current == "pbs":
		return fmt.Errorf("`pc %s` is not available on Proxmox Backup Server (current provider: pbs); PBS commands: `pc datastore`, `pc task`, `pc raw`/`pc api`, or set provider: pve|pdm", top.Name())
	default:
		return fmt.Errorf("`pc %s` requires provider: %s (current provider: %s)", top.Name(), strings.ReplaceAll(supported, ",", "|"), current)
	}
}

// app is the shared runtime carried across commands via cobra's context.
type app struct {
	// global flags
	profile     string
	context     string
	server      string
	provider    string
	tokenID     string
	secret      string
	secretRef   string
	headers     []string
	format      string
	columns     []string
	noHeaders   bool
	sortBy      string
	insecure    bool
	fingerprint string
	debug       bool
	assumeYes   bool
	insecureSet func() bool // --insecure given explicitly (so =false overrides profile/env)

	settings *config.Settings
	prov     provider.Provider
}

// Provider lazily builds and caches the backend from resolved settings.
func (a *app) Provider() (provider.Provider, error) {
	if a.prov != nil {
		return a.prov, nil
	}
	f, err := config.Load(config.DefaultPath())
	if err != nil {
		return nil, err
	}
	s, err := config.Resolve(f, a.overrides())
	if err != nil {
		return nil, err
	}
	if s.AuthType == "ticket" {
		s.OTPPrompt = otpPrompter(s.User)
	}
	a.settings = s
	if a.format == "" {
		a.format = s.Output
	}
	p, err := provider.New(s, a.debug)
	if err != nil {
		return nil, err
	}
	// The context's pinned remote (PDM) is the default for single-guest
	// resolution; providers without remotes (PVE) ignore it.
	if d, ok := p.(interface{ SetDefaultRemote(string) }); ok && s.Remote != "" {
		d.SetDefaultRemote(s.Remote)
	}
	a.prov = p
	return p, nil
}

// overrides builds the config Overrides from the parsed global flags.
func (a *app) overrides() config.Overrides {
	ov := config.Overrides{
		Profile:     a.profile,
		Context:     a.context,
		Server:      a.server,
		Provider:    a.provider,
		TokenID:     a.tokenID,
		Secret:      a.secret,
		SecretRef:   a.secretRef,
		Headers:     a.headers,
		Output:      a.format,
		Fingerprint: a.fingerprint,
	}
	if a.insecure || (a.insecureSet != nil && a.insecureSet()) {
		ov.Insecure = &a.insecure
	}
	return ov
}

// tabularAnnotation marks commands that render a table, so the table-only global
// flags (--column/--sort/--no-headers) are shown in their help but hidden on
// non-tabular commands (mutators, console, raw/api) where they're meaningless.
const tabularAnnotation = "pc.tabular"

// tabularVerbs are command names that produce row/columnar output. Used by a
// one-time tree walk so we don't have to annotate every read command by hand.
var tabularVerbs = map[string]bool{
	"list": true, "show": true, "status": true, "current": true, "view": true,
	"rules": true, "tree": true, "summary": true, "health": true, "options": true,
	"permissions": true, "roles": true, "flags": true, "datastore": true,
	"remotes": true, "clusters": true, "groups": true, "aliases": true,
}

func markTabular(c *cobra.Command) *cobra.Command {
	if c.Annotations == nil {
		c.Annotations = map[string]string{}
	}
	c.Annotations[tabularAnnotation] = "1"
	return c
}

func isTabular(c *cobra.Command) bool {
	return c != nil && c.Annotations[tabularAnnotation] == "1"
}

// annotateTabularReads walks the command tree once, marking read commands by
// name (in addition to the explicit markTabular in shared builders).
func annotateTabularReads(c *cobra.Command) {
	if tabularVerbs[c.Name()] {
		markTabular(c)
	}
	for _, sub := range c.Commands() {
		annotateTabularReads(sub)
	}
}

// setTableFlagsHidden toggles the table-only global flags' visibility in help.
// They stay functional regardless — this only affects what `--help` lists.
func setTableFlagsHidden(root *cobra.Command, hidden bool) {
	for _, n := range []string{"column", "sort", "no-headers"} {
		if f := root.PersistentFlags().Lookup(n); f != nil {
			f.Hidden = hidden
		}
	}
}

// resolvedSettings resolves the effective settings (config + env + flags) without
// building a client — used to surface the active provider/context.
func (a *app) resolvedSettings() (*config.Settings, error) {
	f, err := config.Load(config.DefaultPath())
	if err != nil {
		return nil, err
	}
	return config.Resolve(f, a.overrides())
}

// providerName resolves the configured backend ("pve"|"pdm") without building a
// client or requiring credentials — used to pick the schema for `pc raw`.
func (a *app) providerName() string {
	f, err := config.Load(config.DefaultPath())
	if err != nil {
		return "pve"
	}
	s, err := config.Resolve(f, a.overrides())
	if err != nil || s.Provider == "" {
		return "pve"
	}
	return s.Provider
}

// gateProvider is providerName without secret resolution (see
// config.ResolveProvider), for the per-invocation provider gate.
// It returns "" (the gate then steps aside) when the config can't be loaded or
// the selected profile doesn't exist, so the real error surfaces from the
// command instead of a misleading provider mismatch.
func (a *app) gateProvider() string {
	f, err := config.Load(config.DefaultPath())
	if err != nil {
		return ""
	}
	p, err := config.ResolveProvider(f, a.overrides())
	if err != nil {
		return ""
	}
	return p
}

// outputOptions builds render options from the resolved global flags.
func (a *app) outputOptions() (output.Options, error) {
	fmtStr := a.format
	if fmtStr == "" {
		fmtStr = "table"
	}
	f, err := output.ParseFormat(fmtStr)
	if err != nil {
		return output.Options{}, err
	}
	return output.Options{
		Format:    f,
		Columns:   a.columns,
		NoHeaders: a.noHeaders,
		SortBy:    a.sortBy,
	}, nil
}

// NewRootCmd assembles the full command tree.
func NewRootCmd() *cobra.Command {
	a := &app{}

	root := &cobra.Command{
		Use:   "pc",
		Short: "Remote CLI for Proxmox VE clusters (and Proxmox Datacenter Manager / Backup Server)",
		Long: "pc is a remote-first, OpenStack-Client-inspired CLI for managing Proxmox VE\n" +
			"clusters entirely over their REST API.\n\n" + version.Disclaimer,
		Version:       version.String(),
		SilenceUsage:  true,
		SilenceErrors: true,
		// Validate global flags early so bad input fails before any network I/O.
		// NOTE: cobra runs only the nearest PersistentPreRun(E) (hooks aren't
		// chained by default), so a subcommand defining its own would shadow
		// this one — silently dropping the --format check and the plaintext
		// --token-secret warning. Call this hook from it, or don't define one.
		PersistentPreRunE: func(c *cobra.Command, _ []string) error {
			if a.format != "" {
				if _, err := output.ParseFormat(a.format); err != nil {
					return err
				}
			}
			// Shell completion (__complete) passes the gate anyway; skip it
			// before gateProvider reads the config, which could block a <TAB>
			// (e.g. a FIFO config). Completion does its own bounded read.
			switch topLevel(c).Name() {
			case cobra.ShellCompRequestCmd, cobra.ShellCompNoDescRequestCmd:
			default:
				if err := providerGate(c, a.gateProvider()); err != nil {
					return err
				}
			}
			// Runs once per invocation for every command, so provider-free
			// paths (e.g. `config test-auth --offline`) warn too. Same wording
			// as resolveSecretInput's warning; the global flag has no `-`
			// (stdin) form, so point at the ref flag / env var instead.
			if a.secret != "" {
				fmt.Fprintln(stderrWriter(), "[pc] warning: plaintext --token-secret leaks to shell history and the process table; prefer --token-secret-ref (env:…/keyring://…) or PVE_CLI_TOKEN_SECRET")
			}
			return nil
		},
	}
	root.SetVersionTemplate("{{.Version}}\n")

	pf := root.PersistentFlags()
	pf.StringVar(&a.profile, "profile", "", "config profile to use")
	pf.StringVar(&a.context, "context", "", "config context to use")
	pf.StringVar(&a.server, "server", "", "Proxmox API base URL (e.g. https://host:8006)")
	pf.StringVar(&a.provider, "provider", "", "backend provider: pve|pdm|pbs (overrides profile)")
	pf.StringVar(&a.tokenID, "token-id", "", "API token id (user@realm!name)")
	pf.StringVar(&a.secret, "token-secret", "", "API token secret (plaintext on argv — prefer --token-secret-ref or PVE_CLI_TOKEN_SECRET)")
	pf.StringVar(&a.secretRef, "token-secret-ref", "", "resolve the API token secret from env:NAME or keyring://service/key")
	pf.StringArrayVar(&a.headers, "header", nil, "add a custom HTTP header (repeatable; Name: value)")
	root.MarkFlagsMutuallyExclusive("token-secret", "token-secret-ref")
	pf.StringVarP(&a.format, "format", "o", "", "output format: table|json|yaml|csv|value")
	pf.StringArrayVarP(&a.columns, "column", "c", nil, "select/order output columns (repeatable)")
	pf.BoolVar(&a.noHeaders, "no-headers", false, "omit table/csv headers")
	pf.StringVar(&a.sortBy, "sort", "", "sort by column (NAME[:asc|desc])")
	pf.BoolVar(&a.insecure, "insecure", false, "skip TLS verification (footgun)")
	a.insecureSet = func() bool { return pf.Changed("insecure") }
	pf.StringVar(&a.fingerprint, "tls-fingerprint", "", "pin the server cert SHA-256 fingerprint")
	pf.BoolVar(&a.debug, "debug", false, "log request/response metadata to stderr")
	pf.BoolVarP(&a.assumeYes, "yes", "y", false, "assume yes for destructive confirmations")

	root.AddCommand(
		newNodeCmd(a),
		newGuestCmd(a, vmKind),
		newGuestCmd(a, ctKind),
		newGuestTopCmd(a),
		newStorageCmd(a),
		newBackupCmd(a),
		newSnapshotCmd(a),
		newTagCmd(a),
		newPoolCmd(a),
		newHACmd(a),
		newClusterCmd(a),
		newFirewallCmd(a),
		newRemoteCmd(a),
		newCephCmd(a),
		newResourcesCmd(a),
		newSDNCmd(a),
		newAccessCmd(a),
		newPBSCmd(a),
		newSubscriptionCmd(a),
		newServerCmd(a),
		newAutoInstallCmd(a),
		forProviders(newDatastoreCmd(a), "pbs"),
		forProviders(newPluginCmd(a), allProviders),
		forProviders(newTaskCmd(a), allProviders),
		forProviders(newRawCmd(a), allProviders),
		forProviders(newAPICmd(a), allProviders),
		forProviders(newConfigCmd(a), allProviders),
		forProviders(newContextCmd(a), allProviders),
		forProviders(newAuthCmd(a), allProviders),
		forProviders(newVersionCmd(a), allProviders),
	)

	// Mark read commands so the table-only global flags only clutter their help.
	annotateTabularReads(root)
	// Live-API completion for guest/node/remote/storage args and flags (#23).
	wireLiveCompletion(a, root)

	// Custom help: (a) hide --column/--sort/--no-headers on non-tabular
	// subcommands (they stay functional, just off that command's help); and
	// (b) append a footer with the resolved backend so the pve/pdm split isn't
	// invisible. The root keeps the table flags (they're discoverable there).
	defaultHelp := root.HelpFunc()
	root.SetHelpFunc(func(c *cobra.Command, args []string) {
		hide := c != c.Root() && !isTabular(c)
		if hide {
			setTableFlagsHidden(c.Root(), true)
		}
		defaultHelp(c, args)
		if hide {
			setTableFlagsHidden(c.Root(), false)
		}
		if s, err := a.resolvedSettings(); err == nil && s.Provider != "" {
			ctx := s.ContextName
			if ctx == "" {
				ctx = "(none)"
			}
			fmt.Fprintf(c.OutOrStdout(), "\nActive backend: %s  (context: %s, server: %s)\n", s.Provider, ctx, orElse(s.Server, "(unset)"))
		}
	})
	return root
}

// Execute runs the root command and maps errors to exit codes. Before handing
// off to cobra, it checks whether the invocation targets an external plugin
// (pc-<name>) and, if so, dispatches to it. Built-in commands take precedence.
func Execute() int {
	root := NewRootCmd()
	if handled, code := dispatchPlugin(root, os.Args[1:]); handled {
		return code
	}
	if err := root.Execute(); err != nil {
		// A health verdict (cluster check) is already reported on stdout.
		var chk *checkExit
		if !errors.As(err, &chk) {
			fmt.Fprintln(os.Stderr, "Error:", err)
		}
		return ExitCodeFor(err)
	}
	return 0
}
