package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"

	"github.com/ciroiriarte/pve-cli/internal/config"
)

// withTempConfig points PVE_CLI_CONFIG at a temp file for the test.
func withTempConfig(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	t.Setenv("PVE_CLI_CONFIG", path)
	return path
}

func keyringKeyFromRef(t *testing.T, service, ref string) string {
	t.Helper()
	prefix := "keyring://" + service + "/"
	if !strings.HasPrefix(ref, prefix) {
		t.Fatalf("keyring ref %q does not start with %q", ref, prefix)
	}
	key := strings.TrimPrefix(ref, prefix)
	if key == "" {
		t.Fatalf("keyring ref %q has an empty key", ref)
	}
	return key
}

func TestConfigSetGetRoundTrip(t *testing.T) {
	withTempConfig(t)
	if _, err := runCLI(t, "config", "set", "current_context", "home"); err != nil {
		t.Fatal(err)
	}
	out, err := runCLI(t, "config", "get", "current_context")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out) != "home" {
		t.Errorf("get current_context = %q, want home", out)
	}
}

func TestConfigSetServerClearsHeadersAndWarns(t *testing.T) {
	path := withTempConfig(t)
	if err := config.Save(path, &config.File{
		Profiles: map[string]config.Profile{
			"home": {
				Provider: "pve",
				Server:   "https://old.example",
				Headers:  config.Headers{"X-Project": "internal"},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}

	var setErr error
	stderr := captureStderr(t, func() {
		_, setErr = runCLI(t, "config", "set", "profiles.home.server", "https://new.example")
	})
	if setErr != nil {
		t.Fatal(setErr)
	}
	for _, want := range []string{"profile \"home\" endpoint changed (server or provider)", "saved custom headers were cleared", "pc config header set"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("warning %q does not contain %q", stderr, want)
		}
	}
	f, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Profiles["home"].Headers; len(got) != 0 {
		t.Errorf("headers after config set = %#v, want none", got)
	}
}

func TestConfigSetProviderClearsHeadersAndWarns(t *testing.T) {
	path := withTempConfig(t)
	if err := config.Save(path, &config.File{
		Profiles: map[string]config.Profile{
			"home": {
				Provider: "pbs",
				Server:   "https://backup.example",
				Headers:  config.Headers{"X-Project": "internal"},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}

	var setErr error
	stderr := captureStderr(t, func() {
		_, setErr = runCLI(t, "config", "set", "profiles.home.provider", "pve")
	})
	if setErr != nil {
		t.Fatal(setErr)
	}
	for _, want := range []string{"profile \"home\" endpoint changed (server or provider)", "saved custom headers were cleared", "pc config header set"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("warning %q does not contain %q", stderr, want)
		}
	}
	f, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Profiles["home"].Headers; len(got) != 0 {
		t.Errorf("headers after provider change = %#v, want none", got)
	}
}

func TestConfigSetProviderKeepsHeadersForSameEndpoint(t *testing.T) {
	path := withTempConfig(t)
	if err := config.Save(path, &config.File{
		Profiles: map[string]config.Profile{
			"home": {
				Provider: "pve",
				Server:   "https://pve.example",
				Headers:  config.Headers{"X-Project": "internal"},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}

	var setErr error
	stderr := captureStderr(t, func() {
		_, setErr = runCLI(t, "config", "set", "profiles.home.provider", "pdm")
	})
	if setErr != nil {
		t.Fatal(setErr)
	}
	if strings.Contains(stderr, "saved custom headers were cleared") {
		t.Errorf("unexpected cleared-header warning: %q", stderr)
	}
	f, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Profiles["home"].Headers["X-Project"]; got != "internal" {
		t.Errorf("X-Project = %q, want internal", got)
	}
}

func TestAuthLoginWritesProfileAndKeyring(t *testing.T) {
	keyring.MockInit() // in-memory keyring
	path := withTempConfig(t)

	_, err := runCLI(t, "auth", "login", "https://pve1:8006",
		"--token-id", "svc@pve!cli", "--token-secret", "s3cr3t", "--profile", "lab",
		"--fingerprint", "sha256:AB")
	if err != nil {
		t.Fatalf("auth login: %v", err)
	}

	f, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if f.CurrentContext != "lab" {
		t.Errorf("current_context = %q, want lab", f.CurrentContext)
	}
	p, ok := f.Profiles["lab"]
	if !ok {
		t.Fatal("profile lab not written")
	}
	if p.Server != "https://pve1:8006" || p.Auth.TokenID != "svc@pve!cli" {
		t.Errorf("profile = %+v", p)
	}
	if p.Auth.Secret != "" {
		t.Errorf("secret should not be inline when keyring works, got %q", p.Auth.Secret)
	}
	if p.Auth.SecretRef != "keyring://pve-cli/lab" {
		t.Errorf("secret_ref = %q", p.Auth.SecretRef)
	}
	if got, _ := keyring.Get("pve-cli", "lab"); got != "s3cr3t" {
		t.Errorf("keyring secret = %q, want s3cr3t", got)
	}
}

func TestConfigViewRedactsInlineSecret(t *testing.T) {
	path := withTempConfig(t)
	if err := config.Save(path, &config.File{
		Profiles: map[string]config.Profile{
			"x": {Provider: "pve", Server: "https://h:8006",
				Auth:       config.AuthConfig{Type: "token", TokenID: "a!b", Secret: "PLAINTEXT"},
				Headers:    map[string]string{"X-API-Token": "TOKENVALUE", "X-API-Key": "KEYVALUE", "X-Proxy-Project": "visible-value", "Cf-Access-Jwt-Assertion": "jwt-value"},
				HeaderRefs: config.HeaderRefs{"CF-Access-Client-Secret": "env:CF_ACCESS_CLIENT_SECRET"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	out, err := runCLI(t, "config", "view")
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"PLAINTEXT", "TOKENVALUE", "KEYVALUE", "visible-value", "jwt-value"} {
		if strings.Contains(out, secret) {
			t.Errorf("config view leaked %s:\n%s", secret, out)
		}
	}
	if !strings.Contains(out, "redacted") {
		t.Errorf("expected redaction marker:\n%s", out)
	}
	for _, want := range []string{"X-Proxy-Project", "Cf-Access-Jwt-Assertion", "header_refs", "env:CF_ACCESS_CLIENT_SECRET"} {
		if !strings.Contains(out, want) {
			t.Errorf("config view output missing %q:\n%s", want, out)
		}
	}
}

func TestConfigHeaderCommandsPersistAndSelectProfile(t *testing.T) {
	path := withTempConfig(t)
	t.Setenv("PVE_CLI_PROFILE", "")
	t.Setenv("PVE_CLI_CONTEXT", "")
	if err := config.Save(path, &config.File{
		CurrentContext: "home",
		Contexts: map[string]config.Context{
			"home": {Profile: "home-profile"},
			"corp": {Profile: "corp-profile"},
		},
		Profiles: map[string]config.Profile{
			"home-profile": {Provider: "pve", Server: "https://home:8006"},
			"corp-profile": {Provider: "pve", Server: "https://corp:8006"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := runCLI(t, "config", "header", "set", "x-zebra: z"); err != nil {
		t.Fatalf("set on current profile: %v", err)
	}
	if _, err := runCLI(t, "config", "header", "set", "x-alpha: a home"); err != nil {
		t.Fatalf("set second current-profile header: %v", err)
	}
	if _, err := runCLI(t, "--context", "corp", "config", "header", "set", "x-alpha: a"); err != nil {
		t.Fatalf("set on selected context: %v", err)
	}
	list, err := runCLI(t, "config", "header", "list")
	if err != nil {
		t.Fatal(err)
	}
	if list != "X-Alpha\nX-Zebra\n" {
		t.Errorf("current profile headers = %q, want canonical sorted names only", list)
	}
	withValues, err := runCLI(t, "config", "header", "list", "--show-values")
	if err != nil {
		t.Fatal(err)
	}
	if withValues != "X-Alpha: a home\nX-Zebra: z\n" {
		t.Errorf("current profile headers with values = %q", withValues)
	}

	t.Setenv("PVE_CLI_PROFILE", "corp-profile")
	list, err = runCLI(t, "config", "header", "list")
	if err != nil {
		t.Fatal(err)
	}
	if list != "X-Alpha\n" {
		t.Errorf("env-selected profile headers = %q", list)
	}
	t.Setenv("PVE_CLI_PROFILE", "")

	if _, err := runCLI(t, "--context", "corp", "config", "header", "delete", "x-alpha", "--yes"); err != nil {
		t.Fatalf("delete header: %v", err)
	}
	if _, err := runCLI(t, "--context", "corp", "config", "header", "remove", "X-Alpha", "--yes"); err != nil {
		t.Fatalf("idempotent remove alias: %v", err)
	}

	f, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := f.Profiles["home-profile"].Headers["X-Zebra"]; !ok {
		t.Errorf("home header was not persisted: %#v", f.Profiles["home-profile"].Headers)
	}
	if len(f.Profiles["corp-profile"].Headers) != 0 {
		t.Errorf("corp header was not removed: %#v", f.Profiles["corp-profile"].Headers)
	}
}

func TestConfigHeaderListToleratesMalformedAndReservedKeys(t *testing.T) {
	path := withTempConfig(t)
	if err := config.Save(path, &config.File{
		CurrentContext: "home",
		Contexts:       map[string]config.Context{"home": {Profile: "home"}},
		Profiles: map[string]config.Profile{
			"home": {Provider: "pve", Server: "https://home:8006", Headers: config.Headers{
				"Bad Name": "malformed-value", "authorization": "sensitive-value", "x-valid": "visible-value",
			}},
		},
	}); err != nil {
		t.Fatal(err)
	}

	list, err := runCLI(t, "config", "header", "list")
	if err != nil {
		t.Fatalf("list malformed/reserved headers: %v", err)
	}
	if list != "Bad Name\nX-Valid\nauthorization\n" {
		t.Errorf("header list = %q, want raw malformed/reserved names and canonical valid name", list)
	}
	if strings.Contains(list, "value") {
		t.Errorf("default header list leaked values: %q", list)
	}
	withValues, err := runCLI(t, "config", "header", "list", "--show-values")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(withValues, "Bad Name: malformed-value") || !strings.Contains(withValues, "authorization: sensitive-value") {
		t.Errorf("--show-values output missing malformed/reserved entries: %q", withValues)
	}
}

func TestConfigHeaderRemoveMalformedRawName(t *testing.T) {
	path := withTempConfig(t)
	if err := config.Save(path, &config.File{
		CurrentContext: "home",
		Contexts:       map[string]config.Context{"home": {Profile: "home"}},
		Profiles: map[string]config.Profile{
			"home": {Provider: "pve", Server: "https://home:8006", Headers: config.Headers{"Bad Header": "legacy"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := runCLI(t, "config", "header", "delete", "bad header", "--yes"); err != nil {
		t.Fatalf("delete malformed raw name: %v", err)
	}
	f, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Profiles["home"].Headers) != 0 {
		t.Errorf("malformed header was not removed: %#v", f.Profiles["home"].Headers)
	}
}

func TestConfigHeaderSetRefsAndKeyring(t *testing.T) {
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)
	path := withTempConfig(t)
	t.Setenv("PVE_CLI_PROFILE", "")
	t.Setenv("PVE_CLI_CONTEXT", "")
	t.Setenv("PVE_CLI_HEADERS", "")
	t.Setenv("PC_TEST_PROXY_ID", "id-from-env")
	if err := config.Save(path, &config.File{
		CurrentContext: "home",
		Contexts:       map[string]config.Context{"home": {Profile: "home"}},
		Profiles: map[string]config.Profile{
			"home": {Provider: "pve", Server: "https://home:8006"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := runCLI(t, "config", "header", "set", "X-Code", "00123"); err != nil {
		t.Fatalf("set literal header: %v", err)
	}
	if _, err := runCLI(t, "config", "header", "set", "CF-Access-Client-Id", "--ref", "env:PC_TEST_PROXY_ID"); err != nil {
		t.Fatalf("set env ref header: %v", err)
	}
	withStdin(t, "stdin-secret-value\n")
	if _, err := runCLI(t, "config", "header", "set", "CF-Access-Client-Secret"); err != nil {
		t.Fatalf("set keyring header from omitted value: %v", err)
	}
	withStdin(t, "dash-secret-value\n")
	if _, err := runCLI(t, "config", "header", "set", "X-Proxy-Secret", "-"); err != nil {
		t.Fatalf("set keyring header from explicit stdin marker: %v", err)
	}

	f, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	p := f.Profiles["home"]
	if got := p.Headers["X-Code"]; got != "00123" {
		t.Errorf("literal X-Code = %q, want string 00123", got)
	}
	if len(p.Headers) != 1 {
		t.Errorf("Headers = %#v, want only X-Code", p.Headers)
	}
	if got := p.HeaderRefs["Cf-Access-Client-Id"]; got != "env:PC_TEST_PROXY_ID" {
		t.Errorf("HeaderRefs[Cf-Access-Client-Id] = %q, want env:PC_TEST_PROXY_ID", got)
	}
	keyringRefs := map[string]string{}
	for _, name := range []string{"Cf-Access-Client-Secret", "X-Proxy-Secret"} {
		ref := p.HeaderRefs[name]
		keyringRefs[name] = ref
		if !strings.HasPrefix(ref, "keyring://pve-cli/header:") {
			t.Errorf("HeaderRefs[%q] = %q, want generated keyring ref", name, ref)
			continue
		}
		if got, err := keyring.Get(keyringService, keyringKeyFromRef(t, keyringService, ref)); err != nil {
			t.Errorf("keyring lookup for %s: %v", ref, err)
		} else if want := map[string]string{"Cf-Access-Client-Secret": "stdin-secret-value", "X-Proxy-Secret": "dash-secret-value"}[name]; got != want {
			t.Errorf("keyring value for %s = %q, want %q", name, got, want)
		}
	}
	if keyringRefs["Cf-Access-Client-Secret"] == keyringRefs["X-Proxy-Secret"] {
		t.Errorf("two keyring headers share a keyring entry: %q", keyringRefs["Cf-Access-Client-Secret"])
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"stdin-secret-value", "dash-secret-value", "id-from-env"} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("config file leaked secret %q:\n%s", secret, raw)
		}
	}

	// The resolved profile sends both literal and reference headers.
	s, err := config.Resolve(f, config.Overrides{})
	if err != nil {
		t.Fatalf("Resolve profile with header refs: %v", err)
	}
	for name, want := range map[string]string{
		"X-Code":                  "00123",
		"Cf-Access-Client-Id":     "id-from-env",
		"Cf-Access-Client-Secret": "stdin-secret-value",
		"X-Proxy-Secret":          "dash-secret-value",
	} {
		if got := s.Headers[name]; got != want {
			t.Errorf("resolved header %s = %q, want %q", name, got, want)
		}
	}

	list, err := runCLI(t, "config", "header", "list")
	if err != nil {
		t.Fatal(err)
	}
	if list != "Cf-Access-Client-Id\nCf-Access-Client-Secret\nX-Code\nX-Proxy-Secret\n" {
		t.Errorf("default header list = %q", list)
	}
	withValues, err := runCLI(t, "config", "header", "list", "--show-values")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Cf-Access-Client-Id (ref): env:PC_TEST_PROXY_ID\n",
		fmt.Sprintf("Cf-Access-Client-Secret (ref): %s\n", keyringRefs["Cf-Access-Client-Secret"]),
		"X-Code: 00123\n",
		fmt.Sprintf("X-Proxy-Secret (ref): %s\n", keyringRefs["X-Proxy-Secret"]),
	} {
		if !strings.Contains(withValues, want) {
			t.Errorf("--show-values output missing %q:\n%s", want, withValues)
		}
	}

	jsonOut, err := runCLI(t, "config", "header", "list", "-o", "json")
	if err != nil {
		t.Fatal(err)
	}
	var entries []struct {
		Name  string `json:"name"`
		Value string `json:"value"`
		Ref   string `json:"ref"`
	}
	if err := json.Unmarshal([]byte(jsonOut), &entries); err != nil {
		t.Fatalf("header list -o json: %v\n%s", err, jsonOut)
	}
	if len(entries) != 4 {
		t.Errorf("json entries = %d, want 4: %s", len(entries), jsonOut)
	}
	for _, entry := range entries {
		if entry.Value != "" || entry.Ref != "" {
			t.Errorf("default json list leaked a value/ref for %s: %+v", entry.Name, entry)
		}
	}
	for _, hidden := range []string{"00123", "env:", "keyring://", "stdin-secret-value"} {
		if strings.Contains(jsonOut, hidden) {
			t.Errorf("default json list leaked %q:\n%s", hidden, jsonOut)
		}
	}
	jsonValues, err := runCLI(t, "config", "header", "list", "-o", "json", "--show-values")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(jsonValues), &entries); err != nil {
		t.Fatalf("header list -o json --show-values: %v\n%s", err, jsonValues)
	}
	var sawRef, sawValue bool
	for _, entry := range entries {
		if entry.Name == "Cf-Access-Client-Id" && entry.Ref == "env:PC_TEST_PROXY_ID" {
			sawRef = true
		}
		if entry.Name == "X-Code" && entry.Value == "00123" {
			sawValue = true
		}
	}
	if !sawRef || !sawValue {
		t.Errorf("json --show-values missing ref/value: %s", jsonValues)
	}

	yamlOut, err := runCLI(t, "config", "header", "list", "-o", "yaml")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(yamlOut, "name: Cf-Access-Client-Id") {
		t.Errorf("yaml list missing entry name:\n%s", yamlOut)
	}
	for _, hidden := range []string{"00123", "env:", "keyring://"} {
		if strings.Contains(yamlOut, hidden) {
			t.Errorf("default yaml list leaked %q:\n%s", hidden, yamlOut)
		}
	}
	yamlValues, err := runCLI(t, "config", "header", "list", "-o", "yaml", "--show-values")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"name: Cf-Access-Client-Id", "ref: env:PC_TEST_PROXY_ID", "value: \"00123\""} {
		if !strings.Contains(yamlValues, want) {
			t.Errorf("yaml --show-values missing %q:\n%s", want, yamlValues)
		}
	}

	// Setting a literal replaces a saved reference; setting a reference
	// replaces a saved literal.
	if _, err := runCLI(t, "config", "header", "set", "Cf-Access-Client-Id", "literal-id"); err != nil {
		t.Fatalf("replace ref with literal: %v", err)
	}
	if _, err := runCLI(t, "config", "header", "set", "X-Code", "--ref", "env:PC_TEST_PROXY_ID"); err != nil {
		t.Fatalf("replace literal with ref: %v", err)
	}
	f, err = config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	p = f.Profiles["home"]
	if _, ok := p.HeaderRefs["Cf-Access-Client-Id"]; ok {
		t.Errorf("setting a literal left the old header ref: %#v", p.HeaderRefs)
	}
	if got := p.Headers["Cf-Access-Client-Id"]; got != "literal-id" {
		t.Errorf("literal replacement = %q, want literal-id", got)
	}
	if _, ok := p.Headers["X-Code"]; ok {
		t.Errorf("setting a ref left the old literal: %#v", p.Headers)
	}
	if got := p.HeaderRefs["X-Code"]; got != "env:PC_TEST_PROXY_ID" {
		t.Errorf("ref replacement = %q", got)
	}

	// delete removes a header reference too.
	if _, err := runCLI(t, "config", "header", "delete", "cf-access-client-id", "--yes"); err != nil {
		t.Fatalf("delete literal header: %v", err)
	}
	var removeErr error
	stderr := captureStderr(t, func() {
		_, removeErr = runCLI(t, "config", "header", "remove", "x-proxy-secret", "--yes")
	})
	if removeErr != nil {
		t.Fatalf("remove ref header via alias: %v", removeErr)
	}
	if !strings.Contains(stderr, "OS keyring entry") {
		t.Errorf("removing a keyring-backed header should explain keyring retention, got %q", stderr)
	}
	if got, err := keyring.Get(keyringService, keyringKeyFromRef(t, keyringService, keyringRefs["X-Proxy-Secret"])); err != nil || got != "dash-secret-value" {
		t.Errorf("removed header's keyring entry = %q, %v; want retained dash-secret-value", got, err)
	}
	f, err = config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	p = f.Profiles["home"]
	if _, ok := p.Headers["Cf-Access-Client-Id"]; ok {
		t.Errorf("deleted literal header still present: %#v", p.Headers)
	}
	if _, ok := p.HeaderRefs["X-Proxy-Secret"]; ok {
		t.Errorf("removed ref header still present: %#v", p.HeaderRefs)
	}
}

func TestConfigHeaderKeyringEntriesAreIsolatedPerConfigAndUpdate(t *testing.T) {
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)
	pathA := filepath.Join(t.TempDir(), "a.yaml")
	pathB := filepath.Join(t.TempDir(), "b.yaml")
	t.Setenv("PVE_CLI_PROFILE", "")
	t.Setenv("PVE_CLI_CONTEXT", "")
	t.Setenv("PVE_CLI_HEADERS", "")
	for _, tc := range []struct{ path, server string }{
		{pathA, "https://a.example:8006"},
		{pathB, "https://b.example:8006"},
	} {
		if err := config.Save(tc.path, &config.File{
			CurrentContext: "home",
			Contexts:       map[string]config.Context{"home": {Profile: "home"}},
			Profiles:       map[string]config.Profile{"home": {Provider: "pve", Server: tc.server}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	setSecret := func(path, secret string) string {
		t.Helper()
		t.Setenv("PVE_CLI_CONFIG", path)
		withStdin(t, secret+"\n")
		var setErr error
		captureStderr(t, func() {
			_, setErr = runCLI(t, "config", "header", "set", "CF-Access-Client-Secret")
		})
		if setErr != nil {
			t.Fatalf("set secret in %s: %v", path, setErr)
		}
		f, err := config.Load(path)
		if err != nil {
			t.Fatal(err)
		}
		ref := f.Profiles["home"].HeaderRefs["Cf-Access-Client-Secret"]
		if ref == "" {
			t.Fatalf("profile in %s has no keyring header ref", path)
		}
		if got, err := keyring.Get(keyringService, keyringKeyFromRef(t, keyringService, ref)); err != nil || got != secret {
			t.Fatalf("keyring entry for %s = %q, %v; want %q", path, got, err, secret)
		}
		return ref
	}
	resolveHeader := func(path string) string {
		t.Helper()
		f, err := config.Load(path)
		if err != nil {
			t.Fatal(err)
		}
		s, err := config.Resolve(f, config.Overrides{})
		if err != nil {
			t.Fatalf("Resolve(%s): %v", path, err)
		}
		return s.Headers["Cf-Access-Client-Secret"]
	}

	refA := setSecret(pathA, "secret-a")
	refB := setSecret(pathB, "secret-b")
	if refA == refB {
		t.Fatalf("different configs share keyring entry %q", refA)
	}
	if got := resolveHeader(pathA); got != "secret-a" {
		t.Errorf("config A header = %q, want secret-a", got)
	}
	if got := resolveHeader(pathB); got != "secret-b" {
		t.Errorf("config B header = %q, want secret-b", got)
	}
	fA, err := config.Load(pathA)
	if err != nil {
		t.Fatal(err)
	}
	if got := fA.Profiles["home"].HeaderRefs["Cf-Access-Client-Secret"]; got != refA {
		t.Fatalf("setting config B changed config A ref to %q", got)
	}

	refA2 := setSecret(pathA, "secret-a2")
	if refA2 == refA {
		t.Errorf("updating config A reused active keyring ref %q", refA)
	}
	if got := resolveHeader(pathA); got != "secret-a2" {
		t.Errorf("updated config A header = %q, want secret-a2", got)
	}
	if got := resolveHeader(pathB); got != "secret-b" {
		t.Errorf("updating config A changed config B header to %q", got)
	}
	if got, err := keyring.Get(keyringService, keyringKeyFromRef(t, keyringService, refA)); err != nil || got != "secret-a" {
		t.Errorf("old keyring entry = %q, %v; want retained secret-a", got, err)
	}
}

func TestConfigHeaderKeyringSaveFailurePreservesActiveValue(t *testing.T) {
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)
	path := withTempConfig(t)
	t.Setenv("PVE_CLI_PROFILE", "")
	t.Setenv("PVE_CLI_CONTEXT", "")
	if err := config.Save(path, &config.File{
		CurrentContext: "home",
		Contexts:       map[string]config.Context{"home": {Profile: "home"}},
		Profiles:       map[string]config.Profile{"home": {Provider: "pve", Server: "https://home:8006"}},
	}); err != nil {
		t.Fatal(err)
	}

	withStdin(t, "old-secret\n")
	if _, err := runCLI(t, "config", "header", "set", "CF-Access-Client-Secret"); err != nil {
		t.Fatalf("initial set: %v", err)
	}
	f, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	oldRef := f.Profiles["home"].HeaderRefs["Cf-Access-Client-Secret"]
	oldKey := keyringKeyFromRef(t, keyringService, oldRef)

	oldSave := saveConfigFile
	var stagedRef string
	saveConfigFile = func(_ string, f *config.File) error {
		stagedRef = f.Profiles["home"].HeaderRefs["Cf-Access-Client-Secret"]
		return errors.New("simulated disk full")
	}
	t.Cleanup(func() { saveConfigFile = oldSave })

	withStdin(t, "new-secret\n")
	_, err = runCLI(t, "config", "header", "set", "CF-Access-Client-Secret")
	if err == nil || !strings.Contains(err.Error(), "simulated disk full") {
		t.Fatalf("set with failing save: got %v, want simulated disk full", err)
	}
	if stagedRef == "" {
		t.Fatal("save was not attempted with a new header ref")
	}
	if stagedRef == oldRef {
		t.Fatalf("staged ref reused active ref %q", oldRef)
	}
	stagedKey := keyringKeyFromRef(t, keyringService, stagedRef)
	if _, err := keyring.Get(keyringService, stagedKey); err == nil {
		t.Errorf("failed save left staged keyring entry %q behind", stagedKey)
	}
	if got, err := keyring.Get(keyringService, oldKey); err != nil || got != "old-secret" {
		t.Errorf("active keyring value = %q, %v; want old-secret", got, err)
	}
	f, err = config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Profiles["home"].HeaderRefs["Cf-Access-Client-Secret"]; got != oldRef {
		t.Errorf("saved header ref = %q, want unchanged %q", got, oldRef)
	}
	s, err := config.Resolve(f, config.Overrides{})
	if err != nil {
		t.Fatalf("Resolve after failed save: %v", err)
	}
	if got := s.Headers["Cf-Access-Client-Secret"]; got != "old-secret" {
		t.Errorf("resolved header after failed save = %q, want old-secret", got)
	}
}

func TestConfigHeaderSetEmptyValueIsConfigError(t *testing.T) {
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)
	path := withTempConfig(t)
	t.Setenv("PVE_CLI_PROFILE", "")
	t.Setenv("PVE_CLI_CONTEXT", "")
	if err := config.Save(path, &config.File{
		CurrentContext: "home",
		Contexts:       map[string]config.Context{"home": {Profile: "home"}},
		Profiles:       map[string]config.Profile{"home": {Provider: "pve", Server: "https://home:8006"}},
	}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, stdin, want string }{
		{"blank line", "\n", "value is empty"},
		{"eof", "", "no value on stdin"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withStdin(t, tc.stdin)
			_, err := runCLI(t, "config", "header", "set", "X-Proxy-Secret")
			if err == nil {
				t.Fatal("expected an empty-value error")
			}
			if code := ExitCodeFor(err); code != ExitAuthConfig {
				t.Errorf("exit code = %d, want %d (err %v)", code, ExitAuthConfig, err)
			}
			if !strings.Contains(err.Error(), `header "X-Proxy-Secret"`) || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not contain %q and %q", err, `header "X-Proxy-Secret"`, tc.want)
			}
		})
	}
	f, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	p := f.Profiles["home"]
	if len(p.Headers) != 0 || len(p.HeaderRefs) != 0 {
		t.Errorf("empty value modified config: headers=%#v refs=%#v", p.Headers, p.HeaderRefs)
	}
}

func TestConfigHeaderDeleteRequiresConfirmation(t *testing.T) {
	path := withTempConfig(t)
	t.Setenv("PVE_CLI_PROFILE", "")
	t.Setenv("PVE_CLI_CONTEXT", "")
	if err := config.Save(path, &config.File{
		CurrentContext: "home",
		Contexts:       map[string]config.Context{"home": {Profile: "home"}},
		Profiles: map[string]config.Profile{
			"home": {Provider: "pve", Server: "https://home:8006", Headers: config.Headers{"X-Proxy-Project": "ops"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	_, err := runCLI(t, "config", "header", "delete", "X-Proxy-Project")
	if err == nil || !strings.Contains(err.Error(), "refusing destructive action") {
		t.Fatalf("delete without --yes = %v, want confirm refusal", err)
	}
	for _, want := range []string{`profile "home"`, `"X-Proxy-Project"`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("confirm refusal %q does not contain %q", err, want)
		}
	}
	f, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Profiles["home"].Headers["X-Proxy-Project"]; got != "ops" {
		t.Errorf("header after refused delete = %q, want ops", got)
	}

	if _, err := runCLI(t, "config", "header", "delete", "X-Proxy-Project", "--yes"); err != nil {
		t.Fatalf("delete with --yes: %v", err)
	}
	f, err = config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := f.Profiles["home"].Headers["X-Proxy-Project"]; ok {
		t.Errorf("header still present after confirmed delete: %#v", f.Profiles["home"].Headers)
	}
	// Idempotent when already absent: no confirmation needed and no mutation.
	if _, err := runCLI(t, "config", "header", "delete", "X-Proxy-Project"); err != nil {
		t.Fatalf("delete absent header: %v", err)
	}
}

func TestConfigHeaderValidationAndWarnings(t *testing.T) {
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)
	path := withTempConfig(t)
	t.Setenv("PVE_CLI_PROFILE", "")
	t.Setenv("PVE_CLI_CONTEXT", "")
	if err := config.Save(path, &config.File{
		CurrentContext: "home",
		Contexts:       map[string]config.Context{"home": {Profile: "home"}},
		Profiles: map[string]config.Profile{
			"home": {Provider: "pve", Server: "https://home:8006"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	var err error
	stderr := captureStderr(t, func() {
		_, err = runCLI(t, "config", "header", "set", "X-API-Key", "literal-secret")
	})
	if err != nil {
		t.Fatalf("set sensitive literal: %v", err)
	}
	for _, want := range []string{"plaintext sensitive header", `"X-Api-Key"`, "stored in the config file", "header set X-Api-Key --ref"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("sensitive literal warning %q does not contain %q", stderr, want)
		}
	}
	if strings.Contains(stderr, "literal-secret") {
		t.Errorf("warning leaked the literal value: %q", stderr)
	}

	stderr = captureStderr(t, func() {
		_, err = runCLI(t, "config", "header", "set", "X-Proxy-Project", "operations")
	})
	if err != nil {
		t.Fatalf("set non-sensitive literal: %v", err)
	}
	if strings.Contains(stderr, "plaintext sensitive header") {
		t.Errorf("non-sensitive header should not warn: %q", stderr)
	}

	for _, args := range [][]string{
		{"config", "header", "set", "Bad Name: x"},
		{"config", "header", "set", "Authorization: Bearer x"},
		{"config", "header", "set", "X-Key", "--ref", "env:"},
		{"config", "header", "set", "X-Key", "bad\r\nvalue"},
		{"config", "set", "profiles.home.headers.X-Code", "00123"},
		{"config", "set", "profiles.home.headers.X-New", "value"},
		{"config", "set", "profiles.home.header_refs.X-New", "env:FOO"},
	} {
		_, err := runCLI(t, args...)
		if err == nil {
			t.Errorf("runCLI(%q) succeeded; want an error", args)
			continue
		}
		if code := ExitCodeFor(err); code != ExitAuthConfig {
			t.Errorf("runCLI(%q) exit code = %d, want %d (err %v)", args, code, ExitAuthConfig, err)
		}
	}
	f, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	p := f.Profiles["home"]
	if got := p.Headers["X-Api-Key"]; got != "literal-secret" {
		t.Errorf("X-Api-Key after rejected edits = %q, want literal-secret", got)
	}
	if _, ok := p.Headers["X-Code"]; ok {
		t.Errorf("rejected config set wrote X-Code: %#v", p.Headers)
	}
	if _, ok := p.Headers["X-New"]; ok {
		t.Errorf("rejected config set wrote X-New to headers: %#v", p.Headers)
	}
	if _, ok := p.HeaderRefs["X-New"]; ok {
		t.Errorf("rejected config set wrote X-New to header_refs: %#v", p.HeaderRefs)
	}
}

func TestConfigHeaderSetKeyringUnavailable(t *testing.T) {
	keyring.MockInitWithError(errors.New("keyring locked"))
	t.Cleanup(keyring.MockInit)
	path := withTempConfig(t)
	t.Setenv("PVE_CLI_PROFILE", "")
	t.Setenv("PVE_CLI_CONTEXT", "")
	if err := config.Save(path, &config.File{
		CurrentContext: "home",
		Contexts:       map[string]config.Context{"home": {Profile: "home"}},
		Profiles: map[string]config.Profile{
			"home": {Provider: "pve", Server: "https://home:8006"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	withStdin(t, "secret-value\n")
	if _, err := runCLI(t, "config", "header", "set", "CF-Access-Client-Secret"); err == nil || !strings.Contains(err.Error(), "keyring") {
		t.Fatalf("expected a clear keyring error, got %v", err)
	}
	f, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	p := f.Profiles["home"]
	if len(p.Headers) != 0 || len(p.HeaderRefs) != 0 {
		t.Errorf("failed keyring store modified config: headers=%#v refs=%#v", p.Headers, p.HeaderRefs)
	}
}

func TestConfigTestAuthWarnsAboutPlaintextHeaders(t *testing.T) {
	path := withTempConfig(t)
	t.Setenv("PVE_CLI_PROFILE", "")
	t.Setenv("PVE_CLI_CONTEXT", "")
	t.Setenv("PVE_CLI_TOKEN_SECRET", "env-token")
	t.Setenv("PVE_CLI_HEADERS", "")
	if err := config.Save(path, &config.File{
		CurrentContext: "home",
		Contexts:       map[string]config.Context{"home": {Profile: "home"}},
		Profiles: map[string]config.Profile{
			"home": {
				Provider: "pve", Server: "https://home:8006",
				Auth:    config.AuthConfig{Type: "token", TokenID: "u@pam!c"},
				Headers: config.Headers{"X-API-Key": "stored-header-secret"},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	var err error
	stderr := captureStderr(t, func() {
		_, err = runCLI(t, "config", "test-auth", "--offline")
	})
	if err != nil {
		t.Fatalf("config test-auth --offline: %v", err)
	}
	for _, want := range []string{"sensitive header", `"X-Api-Key"`, "stored in plaintext"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("profile header warning %q does not contain %q", stderr, want)
		}
	}
	if strings.Contains(stderr, "stored-header-secret") {
		t.Errorf("profile header warning leaked the value: %q", stderr)
	}

	// A sensitive --header flag warns too, naming its source.
	stderr = captureStderr(t, func() {
		_, err = runCLI(t, "config", "test-auth", "--offline", "--header", "CF-Access-Client-Secret: cli-header-secret")
	})
	if err != nil {
		t.Fatalf("config test-auth --offline with --header: %v", err)
	}
	for _, want := range []string{"sensitive header", `"Cf-Access-Client-Secret"`, "via --header"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("--header warning %q does not contain %q", stderr, want)
		}
	}
	if strings.Contains(stderr, "cli-header-secret") {
		t.Errorf("--header warning leaked the value: %q", stderr)
	}
}

func TestConfigHeaderCommandsRequireSelectedProfile(t *testing.T) {
	path := withTempConfig(t)
	t.Setenv("PVE_CLI_PROFILE", "")
	t.Setenv("PVE_CLI_CONTEXT", "")
	if err := config.Save(path, &config.File{Profiles: map[string]config.Profile{}}); err != nil {
		t.Fatal(err)
	}
	if _, err := runCLI(t, "config", "header", "list"); err == nil || !strings.Contains(err.Error(), "no profile selected") {
		t.Fatalf("expected clear no-profile error, got %v", err)
	}
}

func TestGlobalHeaderFlagReachesAPIRequest(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("X-Proxy-Route")
		_, _ = w.Write([]byte(`{"data":{"version":"test"}}`))
	}))
	defer srv.Close()
	args := append([]string{"--header", "x-proxy-route: front"}, withCreds(srv, "raw", "version")...)
	if _, err := runCLI(t, args...); err != nil {
		t.Fatalf("raw version with --header: %v", err)
	}
	if got != "front" {
		t.Errorf("API request custom header = %q, want front", got)
	}
}

func TestConfigInit(t *testing.T) {
	path := withTempConfig(t)
	if _, err := runCLI(t, "config", "init"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("config init did not create %s", path)
	}
}
