package cli

import (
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
				Auth:    config.AuthConfig{Type: "token", TokenID: "a!b", Secret: "PLAINTEXT"},
				Headers: map[string]string{"X-API-Token": "TOKENVALUE", "X-API-Key": "KEYVALUE", "X-Proxy-Project": "visible-value"}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	out, err := runCLI(t, "config", "view")
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"PLAINTEXT", "TOKENVALUE", "KEYVALUE"} {
		if strings.Contains(out, secret) {
			t.Errorf("config view leaked %s:\n%s", secret, out)
		}
	}
	if !strings.Contains(out, "redacted") {
		t.Errorf("expected redaction marker:\n%s", out)
	}
	if !strings.Contains(out, "visible-value") {
		t.Errorf("non-sensitive header value should remain visible:\n%s", out)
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

	if _, err := runCLI(t, "--context", "corp", "config", "header", "remove", "x-alpha"); err != nil {
		t.Fatalf("remove header: %v", err)
	}
	if _, err := runCLI(t, "--context", "corp", "config", "header", "remove", "X-Alpha"); err != nil {
		t.Fatalf("idempotent remove: %v", err)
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
	if _, err := runCLI(t, "config", "header", "remove", "bad header"); err != nil {
		t.Fatalf("remove malformed raw name: %v", err)
	}
	f, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Profiles["home"].Headers) != 0 {
		t.Errorf("malformed header was not removed: %#v", f.Profiles["home"].Headers)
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
