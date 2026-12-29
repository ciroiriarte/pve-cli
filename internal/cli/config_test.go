package cli

import (
	"encoding/json"
	"errors"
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

	if _, err := runCLI(t, "--context", "corp", "config", "header", "delete", "x-alpha"); err != nil {
		t.Fatalf("delete header: %v", err)
	}
	if _, err := runCLI(t, "--context", "corp", "config", "header", "remove", "X-Alpha"); err != nil {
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
	if _, err := runCLI(t, "config", "header", "delete", "bad header"); err != nil {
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
	wantRefs := map[string]string{
		"Cf-Access-Client-Id":     "env:PC_TEST_PROXY_ID",
		"Cf-Access-Client-Secret": "keyring://pve-cli/header:home:Cf-Access-Client-Secret",
		"X-Proxy-Secret":          "keyring://pve-cli/header:home:X-Proxy-Secret",
	}
	for name, want := range wantRefs {
		if got := p.HeaderRefs[name]; got != want {
			t.Errorf("HeaderRefs[%q] = %q, want %q", name, got, want)
		}
	}
	for _, key := range []struct{ name, want string }{
		{"header:home:Cf-Access-Client-Secret", "stdin-secret-value"},
		{"header:home:X-Proxy-Secret", "dash-secret-value"},
	} {
		if got, err := keyring.Get("pve-cli", key.name); err != nil || got != key.want {
			t.Errorf("keyring %q = %q, %v; want %q", key.name, got, err, key.want)
		}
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
		"Cf-Access-Client-Secret (ref): keyring://pve-cli/header:home:Cf-Access-Client-Secret\n",
		"X-Code: 00123\n",
		"X-Proxy-Secret (ref): keyring://pve-cli/header:home:X-Proxy-Secret\n",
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
	if _, err := runCLI(t, "config", "header", "delete", "cf-access-client-id"); err != nil {
		t.Fatalf("delete literal header: %v", err)
	}
	if _, err := runCLI(t, "config", "header", "remove", "x-proxy-secret"); err != nil {
		t.Fatalf("remove ref header via alias: %v", err)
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
