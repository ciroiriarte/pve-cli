package cli

import (
	"bufio"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/zalando/go-keyring"
	"golang.org/x/term"
	"gopkg.in/yaml.v3"

	"github.com/ciroiriarte/pve-cli/internal/auth"
	"github.com/ciroiriarte/pve-cli/internal/config"
	"github.com/ciroiriarte/pve-cli/internal/output"
	"github.com/ciroiriarte/pve-cli/internal/protocol"
	"github.com/ciroiriarte/pve-cli/internal/provider"
	"github.com/ciroiriarte/pve-cli/internal/transport"
)

const keyringService = provider.KeyringService

// saveConfigFile is config.Save, overridable in tests so a persistence
// failure can be simulated after a keyring update has been staged.
var saveConfigFile = config.Save

// otpPrompter returns the interactive two-factor prompt for user, or nil when
// stdin is not a terminal (a TFA challenge then fails with a clear error).
// A variable so tests can stand in for the terminal.
// It checks for a real terminal (not just a character device, which
// /dev/null also is), because a prompt here also triggers a network login.
var otpPrompter = func(user string) func() (string, error) {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return nil
	}
	return func() (string, error) {
		return promptSecret(fmt.Sprintf("Two-factor (TOTP) code for %s: ", user))
	}
}

func newConfigCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{Use: "config", Short: "Manage pve-cli configuration"}
	cmd.AddCommand(
		newConfigViewCmd(),
		newConfigPathCmd(),
		newConfigGetCmd(),
		newConfigSetCmd(),
		newConfigHeaderCmd(a),
		newConfigInitCmd(),
		newConfigTestAuthCmd(a),
	)
	return cmd
}

func newConfigPathCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "path",
		Short: "Print the config file path",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			fmt.Fprintln(os.Stdout, config.DefaultPath())
			return nil
		},
	}
}

func newConfigViewCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "view",
		Short: "Print the config with secrets redacted",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			f, err := config.Load(config.DefaultPath())
			if err != nil {
				return err
			}
			for name, p := range f.Profiles {
				if p.Auth.Secret != "" {
					p.Auth.Secret = "***redacted***"
				}
				if len(p.Headers) > 0 {
					redacted := make(config.Headers, len(p.Headers))
					for headerName := range p.Headers {
						redacted[headerName] = "***redacted***"
					}
					p.Headers = redacted
				}
				f.Profiles[name] = p
			}
			b, err := yaml.Marshal(f)
			if err != nil {
				return err
			}
			os.Stdout.Write(b)
			return nil
		},
	}
}

func newConfigHeaderCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{Use: "header", Short: "Manage custom HTTP headers on the selected profile"}
	cmd.AddCommand(
		newConfigHeaderListCmd(a),
		newConfigHeaderSetCmd(a),
		newConfigHeaderDeleteCmd(a),
	)
	return cmd
}

// configHeaderEntry is one persisted header in config header list output.
// Value holds a literal value and Ref holds a header_refs reference; both are
// omitted unless --show-values is passed.
type configHeaderEntry struct {
	Name  string `json:"name" yaml:"name"`
	Value string `json:"value,omitempty" yaml:"value,omitempty"`
	Ref   string `json:"ref,omitempty" yaml:"ref,omitempty"`
	raw   string
}

func newConfigHeaderListCmd(a *app) *cobra.Command {
	var showValues bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List header names on the selected profile",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			_, _, profile, err := selectedHeaderProfile(a)
			if err != nil {
				return err
			}
			entries := make([]configHeaderEntry, 0, len(profile.Headers)+len(profile.HeaderRefs))
			for raw, value := range profile.Headers {
				entries = append(entries, configHeaderEntry{
					Name: displayHeaderName(raw, value, false), Value: value, raw: raw,
				})
			}
			for raw, ref := range profile.HeaderRefs {
				entries = append(entries, configHeaderEntry{
					Name: displayHeaderName(raw, "", true), Ref: ref, raw: raw,
				})
			}
			sort.Slice(entries, func(i, j int) bool {
				if entries[i].Name != entries[j].Name {
					return entries[i].Name < entries[j].Name
				}
				if entries[i].raw != entries[j].raw {
					return entries[i].raw < entries[j].raw
				}
				return entries[i].Ref+entries[i].Value < entries[j].Ref+entries[j].Value
			})
			opts, err := a.outputOptions()
			if err != nil {
				return err
			}
			switch opts.Format {
			case output.Table:
				for _, entry := range entries {
					if !showValues {
						fmt.Fprintln(os.Stdout, entry.Name)
						continue
					}
					if entry.Ref != "" {
						fmt.Fprintf(os.Stdout, "%s (ref): %s\n", entry.Name, entry.Ref)
					} else {
						fmt.Fprintf(os.Stdout, "%s: %s\n", entry.Name, entry.Value)
					}
				}
				return nil
			case output.JSON, output.YAML:
				if !showValues {
					for i := range entries {
						entries[i].Value = ""
						entries[i].Ref = ""
					}
				}
				return output.Render(os.Stdout, output.Tabular{Raw: entries}, opts)
			default:
				return fmt.Errorf("config header list supports table, json, or yaml output, not %q", string(opts.Format))
			}
		},
	}
	cmd.Flags().BoolVar(&showValues, "show-values", false, "include persisted header values or references in the output")
	return cmd
}

// displayHeaderName returns the canonical spelling for a valid header name and
// the raw spelling for malformed/reserved legacy entries, which list tolerates.
func displayHeaderName(raw, value string, isRef bool) string {
	if isRef {
		if _, _, err := config.ValidateHeader(raw, "", ""); err != nil {
			return raw
		}
	} else if _, _, err := config.ValidateHeader(raw, value, ""); err != nil {
		return raw
	}
	canonical, err := config.CanonicalHeaderName(raw, "")
	if err != nil {
		return raw
	}
	return canonical
}

func newConfigHeaderSetCmd(a *app) *cobra.Command {
	var ref string
	cmd := &cobra.Command{
		Use:   "set <name> [value]",
		Short: "Set a custom header on the selected profile",
		Long: "Set a literal header with `set 'Name: value'` (or `set <name> <value>`), or save\n" +
			"a reference in profile header_refs with `--ref env:NAME|keyring://service/key`.\n\n" +
			"Omit the value for a bare header name to read the value from stdin (or prompt\n" +
			"without echo on a terminal) and store it in the OS keyring; only the keyring\n" +
			"reference is written to the config file.\n\n" +
			"Literal values are stored in the config file in plaintext; sensitive-looking\n" +
			"names warn on stderr.",
		Example: "  pc config header set 'X-Proxy-Project: operations'\n" +
			"  pc config header set CF-Access-Client-Id --ref env:CF_ACCESS_CLIENT_ID\n" +
			"  pc config header set CF-Access-Client-Secret --ref keyring://pve-cli/cf-access-secret\n" +
			"  pc config header set CF-Access-Client-Secret   # prompt/stdin -> OS keyring\n" +
			"  printf '%s\\n' \"$SECRET\" | pc config header set CF-Access-Client-Secret\n" +
			"  printf '%s\\n' \"$SECRET\" | pc config header set CF-Access-Client-Secret -",
		Args: cobra.RangeArgs(1, 2),
		RunE: func(_ *cobra.Command, args []string) error {
			f, profileName, profile, err := selectedHeaderProfile(a)
			if err != nil {
				return err
			}
			headers, refs, err := config.NormalizeHeaderSources(profile.Headers, profile.HeaderRefs, profileName)
			if err != nil {
				return err
			}
			if ref != "" {
				if len(args) != 1 {
					return fmt.Errorf("--ref takes only a header name; pass either --ref or a literal value, not both")
				}
				name, err := config.ValidateHeaderReference(args[0], ref, "pc config header set")
				if err != nil {
					return err
				}
				oldRef := refs[name]
				delete(headers, name)
				refs[name] = ref
				if err := saveProfileHeaderMaps(f, profileName, profile, headers, refs); err != nil {
					return err
				}
				warnRetainedKeyringRef(profileName, name, oldRef, ref)
				return nil
			}
			// A value from stdin is stored in the OS keyring instead of the
			// file: either `set <name>` (prompt on a terminal, read stdin on a
			// pipe) or `set <name> -` explicitly.
			readSecret := len(args) == 1 && !strings.Contains(args[0], ":") || len(args) == 2 && args[1] == "-"
			if !readSecret {
				var name, value string
				if len(args) == 2 {
					name, value = args[0], args[1]
				} else {
					name, value, err = config.ParseHeaderLine(args[0], "pc config header set")
					if err != nil {
						return err
					}
				}
				canonical, validated, err := config.ValidateHeader(name, value, "pc config header set")
				if err != nil {
					return err
				}
				oldRef := refs[canonical]
				delete(refs, canonical)
				headers[canonical] = validated
				if config.SensitiveHeaderName(canonical) {
					fmt.Fprintf(stderrWriter(), "[pc] warning: plaintext sensitive header %q is stored in the config file and was passed on the command line (visible in shell history and the process table); use `pc config header set %s --ref env:NAME|keyring://service/key` or omit the value to store it in the OS keyring\n", canonical, canonical)
				}
				if err := saveProfileHeaderMaps(f, profileName, profile, headers, refs); err != nil {
					return err
				}
				warnRetainedKeyringRef(profileName, canonical, oldRef, "")
				return nil
			}
			canonical, _, err := config.ValidateHeader(args[0], "", "pc config header set")
			if err != nil {
				return err
			}
			value, err := promptSecret(fmt.Sprintf("Header value for %s: ", canonical))
			if errors.Is(err, io.EOF) {
				return config.Errorf("header %q: no value on stdin; pass a literal value, use --ref env:NAME|keyring://service/key, or omit the value on a terminal to prompt", canonical)
			}
			if err != nil {
				return fmt.Errorf("read header %q value from stdin: %w", canonical, err)
			}
			if value == "" {
				return config.Errorf("header %q value is empty; pass a literal value, use --ref, or provide a non-empty secret", canonical)
			}
			_, validated, err := config.ValidateHeader(canonical, value, "pc config header set")
			if err != nil {
				return err
			}
			key := headerKeyringKey(profileName, canonical)
			if err := keyring.Set(keyringService, key, validated); err != nil {
				return fmt.Errorf("store header %q in the OS keyring: %w", canonical, err)
			}
			oldRef := refs[canonical]
			delete(headers, canonical)
			newRef := fmt.Sprintf("keyring://%s/%s", keyringService, key)
			refs[canonical] = newRef
			if err := saveProfileHeaderMaps(f, profileName, profile, headers, refs); err != nil {
				if delErr := keyring.Delete(keyringService, key); delErr != nil {
					return fmt.Errorf("%w (failed to remove unused keyring entry %q: %v)", err, key, delErr)
				}
				return err
			}
			warnRetainedKeyringRef(profileName, canonical, oldRef, newRef)
			return nil
		},
	}
	cmd.Flags().StringVar(&ref, "ref", "", "save a reference instead of a literal value: env:NAME or keyring://service/key")
	return cmd
}

func newConfigHeaderDeleteCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:     "delete <name>",
		Aliases: []string{"remove"},
		Short:   "Delete a custom header (prompts; idempotent if absent)",
		Args:    cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			f, profileName, profile, err := selectedHeaderProfile(a)
			if err != nil {
				return err
			}
			headerKeys := matchingHeaderKeys(profile.Headers, args[0], profileName)
			refKeys := matchingHeaderKeys(profile.HeaderRefs, args[0], profileName)
			if len(headerKeys) == 0 && len(refKeys) == 0 {
				return nil
			}
			if err := confirm(a, fmt.Sprintf("delete header %q from profile %q?", args[0], profileName)); err != nil {
				return err
			}
			oldKeyringRef := ""
			for _, key := range refKeys {
				if strings.HasPrefix(profile.HeaderRefs[key], "keyring://") {
					oldKeyringRef = profile.HeaderRefs[key]
				}
				delete(profile.HeaderRefs, key)
			}
			for _, key := range headerKeys {
				delete(profile.Headers, key)
			}
			if len(profile.Headers) == 0 {
				profile.Headers = nil
			}
			if len(profile.HeaderRefs) == 0 {
				profile.HeaderRefs = nil
			}
			f.Profiles[profileName] = profile
			if err := saveConfigFile(config.DefaultPath(), f); err != nil {
				return err
			}
			warnRetainedKeyringRef(profileName, args[0], oldKeyringRef, "")
			return nil
		},
	}
}

func matchingHeaderKeys[V any](headers map[string]V, removeName, profileName string) []string {
	canonical, canonicalErr := config.CanonicalHeaderName(removeName, "pc config header delete")
	var keys []string
	for existing := range headers {
		if strings.EqualFold(existing, removeName) {
			keys = append(keys, existing)
			continue
		}
		if canonicalErr != nil {
			continue
		}
		existingCanonical, err := config.CanonicalHeaderName(existing, fmt.Sprintf("profile %q headers", profileName))
		if err == nil && existingCanonical == canonical {
			keys = append(keys, existing)
		}
	}
	return keys
}

func saveProfileHeaderMaps(f *config.File, profileName string, profile config.Profile, headers config.Headers, refs config.HeaderRefs) error {
	if len(headers) == 0 {
		headers = nil
	}
	if len(refs) == 0 {
		refs = nil
	}
	profile.Headers = headers
	profile.HeaderRefs = refs
	f.Profiles[profileName] = profile
	return saveConfigFile(config.DefaultPath(), f)
}

// headerKeyringKey returns a fresh key for every generated keyring entry.
// The random suffix isolates entries across PVE_CLI_CONFIG files and endpoint
// changes, so updating one configuration never overwrites a secret still
// referenced by another.
func headerKeyringKey(profile, canonicalHeader string) string {
	return fmt.Sprintf("header:%s:%s:%s", profile, canonicalHeader, rand.Text())
}

// warnRetainedKeyringRef notes that replacing or deleting a keyring-backed
// header does not remove its old OS keyring entry: another config or a manual
// reference could still use it.
func warnRetainedKeyringRef(profileName, headerName, oldRef, newRef string) {
	if !strings.HasPrefix(oldRef, "keyring://") || oldRef == newRef {
		return
	}
	fmt.Fprintf(stderrWriter(), "[pc] note: the previous OS keyring entry for header %q in profile %q was not deleted; remove it manually if it is no longer needed\n", headerName, profileName)
}

func selectedHeaderProfile(a *app) (*config.File, string, config.Profile, error) {
	path := config.DefaultPath()
	f, err := config.Load(path)
	if err != nil {
		return nil, "", config.Profile{}, err
	}
	name, err := config.SelectedProfileName(f, a.overrides())
	if err != nil {
		return nil, "", config.Profile{}, err
	}
	if name == "" {
		return nil, "", config.Profile{}, fmt.Errorf("no profile selected; use --profile/--context or set PVE_CLI_PROFILE/PVE_CLI_CONTEXT/current_context")
	}
	profile, ok := f.Profiles[name]
	if !ok {
		return nil, "", config.Profile{}, fmt.Errorf("profile %q not found in config", name)
	}
	return f, name, profile, nil
}

func newConfigGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "get <dotted.key>",
		Short:   "Get a config value (e.g. current_context)",
		Example: "  pc config get current_context\n  pc config get profiles.home.server",
		Args:    cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			v, err := config.GetValue(config.DefaultPath(), args[0])
			if err != nil {
				return err
			}
			fmt.Fprintln(os.Stdout, v)
			return nil
		},
	}
}

func newConfigSetCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "set <dotted.key> <value>",
		Short:   "Set a config value",
		Example: "  pc config set current_context home\n  pc config set profiles.home.server https://pve1:8006",
		Args:    cobra.ExactArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			clearedHeaders, err := config.SetValue(config.DefaultPath(), args[0], args[1])
			if err != nil {
				return err
			}
			if clearedHeaders {
				profileName := strings.Split(args[0], ".")[1]
				fmt.Fprintf(stderrWriter(), "[pc] warning: profile %q endpoint changed (server or provider); saved custom headers were cleared because they were bound to the previous endpoint; re-run pc config header set to bind headers to the new endpoint\n", profileName)
			}
			return nil
		},
	}
}

func newConfigInitCmd() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Write a starter config file",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			path := config.DefaultPath()
			if _, err := os.Stat(path); err == nil && !force {
				return fmt.Errorf("config already exists at %s (use --force to overwrite)", path)
			}
			f := &config.File{
				CurrentContext: "default",
				Contexts:       map[string]config.Context{"default": {Profile: "default"}},
				Profiles: map[string]config.Profile{"default": {
					Provider: "pve",
					Server:   "https://CHANGE-ME:8006",
					Auth:     config.AuthConfig{Type: "token", TokenID: "user@pam!name", SecretRef: "keyring://pve-cli/default"},
				}},
			}
			if err := config.Save(path, f); err != nil {
				return err
			}
			fmt.Fprintf(os.Stdout, "wrote %s — edit it or use `pc auth login`\n", path)
			return nil
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "overwrite an existing config")
	return cmd
}

func newContextCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{Use: "context", Short: "Select which configured cluster to talk to"}
	cmd.AddCommand(
		&cobra.Command{
			Use: "list", Short: "List contexts", Args: cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error {
				f, err := config.Load(config.DefaultPath())
				if err != nil {
					return err
				}
				for name, c := range f.Contexts {
					marker := "  "
					if name == f.CurrentContext {
						marker = "* "
					}
					fmt.Fprintf(os.Stdout, "%s%s -> profile %s\n", marker, name, c.Profile)
				}
				return nil
			},
		},
		&cobra.Command{
			Use: "current", Short: "Print the current context", Args: cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error {
				f, err := config.Load(config.DefaultPath())
				if err != nil {
					return err
				}
				fmt.Fprintln(os.Stdout, f.CurrentContext)
				return nil
			},
		},
		&cobra.Command{
			Use: "use <name>", Short: "Set the current context", Args: cobra.ExactArgs(1),
			RunE: func(_ *cobra.Command, args []string) error {
				f, err := config.Load(config.DefaultPath())
				if err != nil {
					return err
				}
				if _, ok := f.Contexts[args[0]]; !ok {
					return fmt.Errorf("context %q not found", args[0])
				}
				_, err = config.SetValue(config.DefaultPath(), "current_context", args[0])
				return err
			},
		},
	)
	return cmd
}

// newConfigTestAuthCmd diagnoses why auth/connection might be failing: it shows
// the resolved profile/context, whether the secret dereferenced (keyring/env),
// and (unless --offline) makes one authenticated request to confirm the
// credentials work. Helpful on headless hosts where a locked OS keyring yields
// an opaque error.
func newConfigTestAuthCmd(a *app) *cobra.Command {
	var offline bool
	cmd := &cobra.Command{
		Use:   "test-auth",
		Short: "Diagnose credential resolution, keyring, and connectivity",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := cmd.OutOrStdout()
			if _, err := config.Load(config.DefaultPath()); err != nil {
				return fmt.Errorf("config: cannot load %s: %w", config.DefaultPath(), err)
			}
			// Resolving settings dereferences the secret (keyring/env); a failure
			// here is usually the real problem (e.g. a locked/absent keyring).
			s, err := a.resolvedSettings()
			if err != nil {
				fmt.Fprintf(out, "credential resolution: FAILED\n  %v\n", err)
				return err
			}

			// The winning source (flag > flag ref > env > profile), as decided
			// by config.Resolve — not just whatever the profile declares.
			secretSrc := orElse(s.SecretSource, "(none)")
			id := s.TokenID
			if s.AuthType == "ticket" {
				id = s.User
			}
			fmt.Fprintf(out, "context:    %s\n", orElse(s.ContextName, "(none)"))
			fmt.Fprintf(out, "profile:    %s\n", orElse(s.ProfileName, "(none)"))
			fmt.Fprintf(out, "provider:   %s\n", s.Provider)
			fmt.Fprintf(out, "server:     %s\n", orElse(s.Server, "(unset)"))
			fmt.Fprintf(out, "auth type:  %s\n", orElse(s.AuthType, "token"))
			fmt.Fprintf(out, "identity:   %s\n", orElse(id, "(unset)"))
			fmt.Fprintf(out, "secret:     %s  (resolved: %t)\n", secretSrc, s.Secret != "")
			if s.AuthType == "ticket" && s.Server != "" && s.User != "" {
				fmt.Fprintf(out, "tfa:        %s\n", tfaState(s))
			}

			if s.Secret == "" {
				return fmt.Errorf("no credential resolved; check the profile's secret_ref/keyring, env vars, or pass --token-secret")
			}
			if s.Server == "" {
				return fmt.Errorf("no server configured; set --server or the profile's server")
			}
			if offline {
				fmt.Fprintln(out, "probe:      SKIPPED (--offline)")
				return nil
			}

			p, err := a.Provider()
			if err != nil {
				fmt.Fprintf(out, "client:     FAILED\n  %v\n", err)
				return err
			}
			if _, err := p.Raw(cmd.Context(), "GET", "/version", nil); err != nil {
				fmt.Fprintf(out, "probe:      FAILED (GET /version)\n  %v\n", err)
				return err
			}
			fmt.Fprintln(out, "probe:      OK — authenticated request to /version succeeded")
			return nil
		},
	}
	cmd.Flags().BoolVar(&offline, "offline", false, "skip the live authenticated request")
	return cmd
}

// tfaState describes the persisted two-factor ticket for a ticket profile.
func tfaState(s *config.Settings) string {
	c, ok := auth.NewKeyringTicketCache(keyringService, s.Provider, s.Server, s.User).Load()
	otp := ""
	if s.OTP != "" {
		otp = "; PVE_CLI_OTP is set"
	}
	if !ok || c.User != s.User {
		return "no cached two-factor ticket (a TFA-enabled user needs `pc auth login --otp`, PVE_CLI_OTP, or a terminal prompt)" + otp
	}
	age := time.Since(c.Issued).Round(time.Minute)
	if age >= 110*time.Minute {
		return fmt.Sprintf("cached two-factor ticket expired (issued %s ago); re-run `pc auth login --otp`%s", age, otp)
	}
	return fmt.Sprintf("cached two-factor ticket, issued %s ago (renewed automatically while in use; lapses after ~2h idle)%s", age, otp)
}

func newAuthCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{Use: "auth", Short: "Authenticate and store credentials"}
	cmd.AddCommand(newAuthLoginCmd(a))
	return cmd
}

func newAuthLoginCmd(a *app) *cobra.Command {
	var tokenID, secret, secretRef, user, password, passwordRef, otp, otpRef, profile, fingerprint, provider string
	var insecure bool
	cmd := &cobra.Command{
		Use:   "login <server-url>",
		Short: "Store a credential (API token or user/password) as a profile",
		Long: "Writes a profile + context, storing the credential in the OS keyring\n" +
			"(falling back to the config file if no keyring is available).\n\n" +
			"Choose one auth method:\n" +
			"  --token-id <user@realm!name>   API token (recommended; non-interactive)\n" +
			"  --user <user@realm>            ticket auth (prompts for the password)\n\n" +
			"The secret/password is prompted if not passed. To keep it off the command\n" +
			"line (shell history, the process table) in scripts, use\n" +
			"--token-secret-ref/--password-ref env:NAME|keyring://service/key, or pass\n" +
			"`-` to read it from stdin; a plaintext --token-secret/--password works but\n" +
			"warns. After login, verify with `pc config test-auth`.\n\n" +
			"Two-factor (TOTP) users: pass --otp <code> (or --otp-ref env:NAME, or\n" +
			"PVE_CLI_OTP); on a terminal the code is prompted when the server asks for\n" +
			"it. A recovery key is accepted as --otp recovery:<key>. With a code given\n" +
			"or on a terminal, ticket login is verified against the server, and a\n" +
			"two-factor ticket is cached in the keyring and renewed while in use.",
		Example: "  pc auth login https://pve1:8006 --token-id 'svc@pve!cli'\n" +
			"  pc auth login https://pve1:8006 --token-id 'svc@pve!cli' --token-secret-ref env:PVE_TOKEN\n" +
			"  pass show pve/token | pc auth login https://pve1:8006 --token-id 'svc@pve!cli' --token-secret -\n" +
			"  pc auth login https://pve1:8006 --user root@pam\n" +
			"  pc auth login https://pve1:8006 --user ops@pve --password-ref env:PVE_PW --otp 123456\n" +
			"  pc auth login https://pbs1:8007 --provider pbs --token-id 'svc@pbs!cli'",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			provider = strings.ToLower(strings.TrimSpace(provider))
			switch provider {
			case "pve", "pdm", "pbs":
			default:
				return fmt.Errorf("invalid --provider %q: want pve, pdm or pbs", provider)
			}
			// PBS listens on 8007; fill it in when the URL names no port so
			// the probe, the pin and the saved profile all target the API.
			server := config.WithDefaultPort(provider, args[0])
			if (tokenID == "") == (user == "") {
				return fmt.Errorf("provide exactly one of --token-id (token auth) or --user (ticket auth)")
			}
			// Refuse a cleartext (non-loopback http) server up front: ticket
			// login would send the password and TFA code over it, and runtime
			// refuses it for every auth type anyway.
			su, perr := url.Parse(strings.TrimRight(server, "/"))
			if perr != nil || su.Scheme == "" || su.Host == "" {
				return fmt.Errorf("invalid server URL %q: want https://host:port", server)
			}
			if err := transport.EnsureSecureURL(su); err != nil {
				return err
			}
			if profile == "" {
				profile = "default"
			}

			// cred is the credential stored in the keyring: the token secret
			// (token auth) or the user's password (ticket auth).
			var cred string
			auth := config.AuthConfig{Type: "token", TokenID: tokenID}
			var err error
			if tokenID != "" {
				cred, err = loginSecret(secret, secretRef, "--token-secret", "Token secret: ")
			} else {
				auth = config.AuthConfig{Type: "ticket", User: user}
				cred, err = loginSecret(password, passwordRef, "--password", fmt.Sprintf("Password for %s: ", user))
			}
			if err != nil {
				return err
			}

			path := config.DefaultPath()
			f, err := config.Load(path)
			if err != nil {
				return err
			}

			// Trust-on-first-use: when the user neither pinned a fingerprint nor
			// opted out of verification, probe the server cert. Fresh Proxmox
			// installs ship self-signed certs, so the common first-run outcome is
			// an untrusted cert — offer to pin it instead of forcing --insecure or
			// an out-of-band `openssl … -fingerprint` over SSH.
			if fingerprint == "" && !insecure {
				fp, trusted, perr := transport.ProbeServerCert(server, 10*time.Second)
				switch {
				case perr != nil:
					fmt.Fprintf(os.Stderr, "[pc] could not reach %s to check its certificate (%v); saving the profile anyway\n", server, perr)
				case trusted:
					// System-trusted cert (public CA / already-trusted) — nothing to pin.
				case isTTY():
					fmt.Fprintf(os.Stderr, "\nThe server's certificate is not trusted by your system (self-signed?).\n  SHA-256 fingerprint: %s\n", fp)
					if promptYesNo("Trust and pin this fingerprint? [y/N]: ") {
						fingerprint = fp
						fmt.Fprintln(os.Stderr, "[pc] pinned the server fingerprint for this profile.")
					} else {
						fmt.Fprintln(os.Stderr, "[pc] not pinned — commands will fail TLS verification until you pin a fingerprint (--fingerprint) or trust the CA.")
					}
				default:
					// Non-interactive + untrusted: never auto-pin without confirmation.
					fmt.Fprintf(os.Stderr, "[pc] server certificate is untrusted; re-run with --fingerprint %s to pin it (or --insecure).\n", fp)
				}
			}

			if auth.Type == "ticket" {
				headers, err := loginVerifyHeaders(f.Profiles[profile], provider, server, profile, a.headers)
				if err != nil {
					return err
				}
				if err := verifyTicketLogin(cmd.Context(), provider, server, user, cred, otp, otpRef, fingerprint, insecure, headers); err != nil {
					return err
				}
			}

			if err := keyring.Set(keyringService, profile, cred); err != nil {
				fmt.Fprintf(os.Stderr, "[pc] keyring unavailable (%v); storing credential in config file\n", err)
				auth.Secret = cred
			} else {
				auth.SecretRef = fmt.Sprintf("keyring://%s/%s", keyringService, profile)
			}

			// Login may spend time probing TLS or verifying a ticket. Re-read just
			// before saving so concurrent header edits/removals are preserved rather
			// than overwritten by the snapshot used for the verification request.
			f, err = config.Load(path)
			if err != nil {
				return err
			}
			if f.Profiles == nil {
				f.Profiles = map[string]config.Profile{}
			}
			if f.Contexts == nil {
				f.Contexts = map[string]config.Context{}
			}
			existing := f.Profiles[profile]
			preservedHeaders, preservedRefs := existing.Headers, existing.HeaderRefs
			if (len(preservedHeaders) > 0 || len(preservedRefs) > 0) &&
				!config.SameServerEndpoint(existing.Provider, existing.Server, provider, server) {
				preservedHeaders, preservedRefs = nil, nil
				warnProfileHeadersRemoved(profile, existing.Provider, existing.Server, provider, server)
			}

			prof := config.Profile{
				Provider:   orElse(provider, "pve"),
				Server:     server,
				Auth:       auth,
				Headers:    preservedHeaders,
				HeaderRefs: preservedRefs,
			}
			prof.TLS.Fingerprint = fingerprint
			if insecure {
				verify := false
				prof.TLS.Verify = &verify
			}
			f.Profiles[profile] = prof
			f.Contexts[profile] = config.Context{Profile: profile}
			f.CurrentContext = profile

			if err := config.Save(path, f); err != nil {
				return err
			}
			fmt.Fprintf(os.Stdout, "saved profile %q and set it as the current context (%s)\n", profile, path)
			// One-time onboarding nudge: the command tree is deep, so shell
			// completion is the fastest way to discover it. Stderr + TTY-gated
			// so it never pollutes scripted/CI output.
			if isTTY() {
				fmt.Fprintln(os.Stderr, "[pc] tip: enable shell completion for faster command discovery — see `pc completion --help` (e.g. `pc completion bash`)")
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&tokenID, "token-id", "", "API token id (user@realm!name) — token auth")
	cmd.Flags().StringVar(&secret, "token-secret", "", "API token secret (prompted if omitted; `-` reads stdin; prefer --token-secret-ref)")
	cmd.Flags().StringVar(&secretRef, "token-secret-ref", "", "resolve the API token secret from env:NAME or keyring://service/key")
	cmd.Flags().StringVar(&user, "user", "", "user (user@realm) — ticket auth")
	cmd.Flags().StringVar(&password, "password", "", "ticket-auth password (prompted if omitted; `-` reads stdin; prefer --password-ref)")
	cmd.Flags().StringVar(&passwordRef, "password-ref", "", "resolve the ticket-auth password from env:NAME or keyring://service/key")
	cmd.MarkFlagsMutuallyExclusive("token-id", "user")
	cmd.MarkFlagsMutuallyExclusive("token-secret", "token-secret-ref")
	cmd.Flags().StringVar(&otp, "otp", "", "two-factor TOTP code for ticket auth (or recovery:<key>; env PVE_CLI_OTP; prompted on a terminal)")
	cmd.Flags().StringVar(&otpRef, "otp-ref", "", "resolve the two-factor code from env:NAME or keyring://service/key")
	cmd.MarkFlagsMutuallyExclusive("password", "password-ref")
	cmd.MarkFlagsMutuallyExclusive("otp", "otp-ref")
	cmd.MarkFlagsMutuallyExclusive("token-id", "otp")
	cmd.MarkFlagsMutuallyExclusive("token-id", "otp-ref")
	cmd.Flags().StringVar(&profile, "profile", "default", "profile name to write")
	cmd.Flags().StringVar(&fingerprint, "fingerprint", "", "pin the server cert SHA-256 fingerprint")
	cmd.Flags().StringVar(&provider, "provider", "pve", "backend provider: pve|pdm|pbs (pbs defaults the port to 8007)")
	cmd.Flags().BoolVar(&insecure, "insecure", false, "disable TLS verification for this profile")
	return cmd
}

func warnProfileHeadersRemoved(profile, previousProvider, previousServer, newProvider, newServer string) {
	fmt.Fprintf(stderrWriter(), "[pc] warning: saved headers (including header references) for profile %q were removed because the new endpoint %s (provider %s) differs from the previous profile endpoint %s (provider %s); re-run `pc config header set` to bind headers to this server\n", profile, newServer, orElse(newProvider, "pve"), previousServer, orElse(previousProvider, "pve"))
}

// loginVerifyHeaders resolves the saved headers that apply to an auth-login
// verification request. Saved headers and references are bound to the
// profile's endpoint, so a changed provider/server drops them before the
// request (matching what is persisted after login).
func loginVerifyHeaders(existing config.Profile, provider, server, profile string, flags []string) (config.Headers, error) {
	profileHeaders, profileRefs := existing.Headers, existing.HeaderRefs
	if !config.SameServerEndpoint(existing.Provider, existing.Server, provider, server) {
		profileHeaders, profileRefs = nil, nil
	}
	return config.ResolveHeaders(profileHeaders, profileRefs, profile, flags, nil)
}

// verifyTicketLogin performs a ticket login at `auth login` time when a
// two-factor code was supplied (--otp, --otp-ref, PVE_CLI_OTP) or stdin is a
// terminal, so bad credentials or a rejected code fail the login (nothing is
// saved) and a two-factor ticket is cached for later commands. A server that
// can't be reached only warns, like the certificate probe. Non-interactive
// logins without a code stay offline, as before.
func verifyTicketLogin(ctx context.Context, provider, server, user, password, otp, otpRef, fingerprint string, insecure bool, headers config.Headers) error {
	// A TOTP code expires in seconds, so argv is acceptable for it; a typed
	// response such as recovery:<key> stays valid until used, so warn (§7:
	// security warnings go to stderr and are not TTY-gated).
	if otp != "" && strings.Contains(otp, ":") && !strings.HasPrefix(strings.ToLower(otp), "totp:") {
		fmt.Fprintln(stderrWriter(), "[pc] warning: a plaintext --otp recovery key leaks to shell history and the process table; prefer --otp-ref env:NAME, PVE_CLI_OTP, or the terminal prompt")
	}
	if otpRef != "" {
		v, err := config.ResolveSecretRef(otpRef)
		if err != nil {
			return err
		}
		if v == "" {
			return fmt.Errorf("--otp-ref %s resolved to an empty code", otpRef)
		}
		otp = v
	}
	if otp == "" {
		otp = os.Getenv("PVE_CLI_OTP")
	}
	prompt := otpPrompter(user)
	if otp == "" && prompt == nil {
		return nil
	}
	hc, err := transport.NewHTTPClient(transport.TLSConfig{Fingerprint: fingerprint, Insecure: insecure}, 0, config.HeaderFromMap(headers))
	if err != nil {
		return err
	}
	tp, err := auth.NewProviderTicket(provider, keyringService, server, user, password, hc)
	if err != nil {
		return err
	}
	tp.OTP, tp.PromptOTP = otp, prompt
	cache := tp.Cache
	if err := tp.Refresh(ctx); err != nil {
		var ae *protocol.APIError
		if errors.As(err, &ae) {
			return err
		}
		fmt.Fprintf(os.Stderr, "[pc] could not verify the login against %s (%v); saving the profile anyway\n", server, err)
		return nil
	}
	if tp.TFA() {
		if c, ok := cache.Load(); ok && c.User == user {
			fmt.Fprintln(os.Stderr, "[pc] two-factor login OK; ticket cached in the keyring (renewed while in use; re-run with --otp after ~2h idle)")
		} else {
			fmt.Fprintln(os.Stderr, "[pc] two-factor login OK, but no keyring is available to cache the ticket; each command will need PVE_CLI_OTP or a terminal prompt")
		}
	}
	return nil
}

// loginSecret resolves the login credential via the shared resolveSecretInput
// (ref / `-` stdin / warned plaintext / TTY prompt). When nothing is given and
// stdin isn't a terminal it still reads one line from stdin, preserving the
// pre-existing `echo secret | pc auth login …` behavior.
// An empty result (e.g. `--token-secret -` with blank stdin) is rejected rather
// than saved as an empty credential.
func loginSecret(value, ref, flag, label string) (string, error) {
	s, err := resolveSecretInput(value, ref, flag, label)
	if err == nil && s == "" && value == "" && ref == "" && !isInputTTY() {
		s, err = promptSecret(label)
	}
	if errors.Is(err, io.EOF) {
		// Empty stdin (promptSecret only reports EOF when no data was read):
		// fall through to the clearer "empty credential" error.
		s, err = "", nil
	}
	if err != nil {
		return "", err
	}
	if s == "" {
		return "", fmt.Errorf("empty credential: provide a non-empty %s (or %s-ref)", flag, flag)
	}
	return s, nil
}

// promptYesNo asks a y/N question on stderr and returns true only on an
// explicit yes. In non-interactive mode it returns false (never auto-confirm a
// security decision like fingerprint pinning).
func promptYesNo(prompt string) bool {
	if !isTTY() {
		return false
	}
	fmt.Fprint(os.Stderr, prompt)
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	s := strings.ToLower(strings.TrimSpace(line))
	return s == "y" || s == "yes"
}

// promptSecret reads a secret from stdin. On an interactive terminal it prints
// the prompt to stderr and reads with echo DISABLED (so the secret never lands
// in the screen, scrollback, or a shared session). On a pipe/redirect (e.g.
// `--client-key -`) it reads a single line and strips only the trailing newline
// — intentional leading/trailing spaces in a secret are preserved.
func promptSecret(prompt string) (string, error) {
	if term.IsTerminal(int(os.Stdin.Fd())) {
		fmt.Fprint(os.Stderr, prompt)
		b, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr) // the suppressed Enter leaves the cursor mid-line
		if err != nil {
			return "", err
		}
		return string(b), nil
	}
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func orElse(v, def string) string {
	if v == "" {
		return def
	}
	return v
}
