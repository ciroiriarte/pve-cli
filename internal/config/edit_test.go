package config

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestSetValueCoercesTypesSoConfigStillLoads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")

	// String, number, and bool values into typed fields.
	mustSet := func(dotted, value string) {
		t.Helper()
		_, err := SetValue(path, dotted, value)
		if err != nil {
			t.Fatal(err)
		}
	}
	mustSet("profiles.x.server", "https://pve1:8006")
	mustSet("profiles.x.provider", "pve")
	mustSet("profiles.x.rate_limit.qps", "20")
	mustSet("profiles.x.tls.verify", "false")

	// The config must still load via the typed struct (regression: previously
	// "20"/"false" were written as strings and broke typed loading).
	f, err := Load(path)
	if err != nil {
		t.Fatalf("config no longer loads after typed set: %v", err)
	}
	p := f.Profiles["x"]
	if p.Server != "https://pve1:8006" {
		t.Errorf("server = %q", p.Server)
	}
	if p.RateLimit.QPS != 20 {
		t.Errorf("rate_limit.qps = %v, want 20", p.RateLimit.QPS)
	}
	if p.TLS.Verify == nil || *p.TLS.Verify != false {
		t.Errorf("tls.verify = %v, want false", p.TLS.Verify)
	}
}

func TestSetValueClearsHeadersWhenProfileServerChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	writeProfileWithHeaders(t, path, "https://pve.example", "pve")

	cleared, err := SetValue(path, "profiles.home.server", "https://pve.example:8006")
	if err != nil {
		t.Fatal(err)
	}
	if !cleared {
		t.Fatal("SetValue reported no cleared headers after the endpoint changed")
	}
	f, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Profiles["home"].Headers; len(got) != 0 {
		t.Errorf("headers after server change = %#v, want none", got)
	}
}

func TestSetValueKeepsHeadersWhenProfileServerIsSemanticallySame(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	writeProfileWithHeaders(t, path, "https://pve.example", "pve")

	cleared, err := SetValue(path, "profiles.home.server", "https://PVE.example:443/")
	if err != nil {
		t.Fatal(err)
	}
	if cleared {
		t.Fatal("SetValue reported cleared headers for the same endpoint")
	}
	f, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Profiles["home"].Headers["X-Request-Source"]; got != "source-pc" {
		t.Errorf("X-Request-Source = %q, want source-pc", got)
	}
}

func TestSetValueClearsHeadersWhenProviderChangeChangesEndpoint(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	writeProfileWithHeaders(t, path, "https://pbs.example", "pbs")

	cleared, err := SetValue(path, "profiles.home.provider", "pve")
	if err != nil {
		t.Fatal(err)
	}
	if !cleared {
		t.Fatal("SetValue reported no cleared headers after the provider changed the endpoint")
	}
	f, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Profiles["home"].Headers; len(got) != 0 {
		t.Errorf("headers after provider change = %#v, want none", got)
	}
}

func TestSetValueKeepsHeadersWhenProviderChangeKeepsEndpoint(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	writeProfileWithHeaders(t, path, "https://pve.example", "pve")

	cleared, err := SetValue(path, "profiles.home.provider", "pdm")
	if err != nil {
		t.Fatal(err)
	}
	if cleared {
		t.Fatal("SetValue reported cleared headers for a provider change with the same endpoint")
	}
	f, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Profiles["home"].Headers["X-Request-Source"]; got != "source-pc" {
		t.Errorf("X-Request-Source = %q, want source-pc", got)
	}
}

func TestSetValueUsesDefaultProviderWhenCheckingServerChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	writeProfileWithHeaders(t, path, "https://pve.example", "")

	cleared, err := SetValue(path, "profiles.home.server", "https://pve.example:443")
	if err != nil {
		t.Fatal(err)
	}
	if cleared {
		t.Fatal("SetValue reported cleared headers for equivalent default-PVE endpoints")
	}
	f, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Profiles["home"].Headers["X-Request-Source"]; got != "source-pc" {
		t.Errorf("X-Request-Source = %q, want source-pc", got)
	}
}

func TestSetValueClearsHeadersWhenNewEndpointCannotBeParsed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	writeProfileWithHeaders(t, path, "https://pve.example", "pve")

	cleared, err := SetValue(path, "profiles.home.server", "not a URL")
	if err != nil {
		t.Fatal(err)
	}
	if !cleared {
		t.Fatal("SetValue reported no cleared headers for an unparseable endpoint")
	}
	f, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Profiles["home"].Headers; len(got) != 0 {
		t.Errorf("headers after unparseable endpoint change = %#v, want none", got)
	}
}

func TestSetValueKeepsHeadersForNonServerKey(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	writeProfileWithHeaders(t, path, "https://pve.example", "pve")

	cleared, err := SetValue(path, "profiles.home.auth.secret", "new-secret")
	if err != nil {
		t.Fatal(err)
	}
	if cleared {
		t.Fatal("SetValue reported cleared headers for a non-server key")
	}
	f, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Profiles["home"].Headers["X-Request-Source"]; got != "source-pc" {
		t.Errorf("X-Request-Source = %q, want source-pc", got)
	}
}

func TestGetValueRedactsAggregateSecretsAndAllHeaderValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	writeProfileWithHeaders(t, path, "https://pve.example", "pve")
	f, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	profile := f.Profiles["home"]
	profile.Auth.Secret = "profile-secret"
	profile.Headers["Cf-Access-Jwt-Assertion"] = "jwt-header-value"
	profile.HeaderRefs = HeaderRefs{"Cf-Access-Client-Secret": "env:CF_ACCESS_CLIENT_SECRET"}
	f.Profiles["home"] = profile
	if err := Save(path, f); err != nil {
		t.Fatal(err)
	}

	for _, dotted := range []string{"profiles.home", "profiles.home.headers"} {
		got, err := GetValue(path, dotted)
		if err != nil {
			t.Fatalf("GetValue(%q): %v", dotted, err)
		}
		for _, secret := range []string{"profile-secret", "Bearer header-secret", "source-pc", "jwt-header-value"} {
			if strings.Contains(got, secret) {
				t.Errorf("GetValue(%q) leaked header/secret value %q: %s", dotted, secret, got)
			}
		}
		if !strings.Contains(got, "***redacted***") {
			t.Errorf("GetValue(%q) = %q, want a redaction marker", dotted, got)
		}
	}
	got, err := GetValue(path, "profiles.home")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "env:CF_ACCESS_CLIENT_SECRET") {
		t.Errorf("aggregate profile output should keep header_refs references visible: %s", got)
	}

	got, err = GetValue(path, "profiles.home.auth.secret")
	if err != nil {
		t.Fatal(err)
	}
	if got != "profile-secret" {
		t.Errorf("explicit secret leaf = %q, want the requested value", got)
	}
}

func TestSetValueRejectsHeaderPaths(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := Save(path, &File{Profiles: map[string]Profile{
		"home": {
			Provider:   "pve",
			Server:     "https://pve.example",
			Headers:    Headers{"X-Code": "00123"},
			HeaderRefs: HeaderRefs{"CF-Access-Client-Secret": "env:CF_ACCESS_CLIENT_SECRET"},
		},
	}}); err != nil {
		t.Fatal(err)
	}

	for _, dotted := range []string{
		"profiles.home.headers",
		"profiles.home.headers.X-Code",
		"profiles.home.headers.X-New",
		"profiles.home.header_refs",
		"profiles.home.header_refs.X-New",
	} {
		cleared, err := SetValue(path, dotted, "changed")
		if err == nil {
			t.Errorf("SetValue(%q) succeeded; want rejection", dotted)
			continue
		}
		var cfgErr *Error
		if !errors.As(err, &cfgErr) {
			t.Errorf("SetValue(%q) error = %T %v, want *config.Error", dotted, err, err)
		}
		if cleared {
			t.Errorf("SetValue(%q) reported cleared headers on rejection", dotted)
		}
		for _, want := range []string{dotted, "pc config header set"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("SetValue(%q) error %q does not mention %q", dotted, err, want)
			}
		}
	}
	f, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Profiles["home"].Headers["X-Code"]; got != "00123" {
		t.Errorf("X-Code after rejected sets = %q, want literal 00123 unchanged", got)
	}
	if got := f.Profiles["home"].HeaderRefs["CF-Access-Client-Secret"]; got != "env:CF_ACCESS_CLIENT_SECRET" {
		t.Errorf("header ref after rejected sets = %q", got)
	}
}

func TestSetValueClearsHeaderRefsWhenEndpointChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := Save(path, &File{Profiles: map[string]Profile{
		"home": {
			Provider:   "pbs",
			Server:     "https://pbs.example",
			HeaderRefs: HeaderRefs{"CF-Access-Client-Secret": "env:CF_ACCESS_CLIENT_SECRET"},
		},
	}}); err != nil {
		t.Fatal(err)
	}
	cleared, err := SetValue(path, "profiles.home.provider", "pve")
	if err != nil {
		t.Fatal(err)
	}
	if !cleared {
		t.Fatal("SetValue reported no cleared headers for a refs-only profile whose provider changed endpoint")
	}
	f, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Profiles["home"].HeaderRefs; len(got) != 0 {
		t.Errorf("header_refs after provider change = %#v, want none", got)
	}
}

func TestSetValueClearsHeadersWhenProviderChangesFromPVEToPBS(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	writeProfileWithHeaders(t, path, "https://pve.example", "pve")
	cleared, err := SetValue(path, "profiles.home.provider", "pbs")
	if err != nil {
		t.Fatal(err)
	}
	if !cleared {
		t.Fatal("SetValue reported no cleared headers for a pve -> pbs portless endpoint change")
	}
	f, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Profiles["home"].Headers; len(got) != 0 {
		t.Errorf("headers after pve -> pbs change = %#v, want none", got)
	}
}

func writeProfileWithHeaders(t *testing.T, path, server, provider string) {
	t.Helper()
	if err := Save(path, &File{Profiles: map[string]Profile{
		"home": {
			Provider: provider,
			Server:   server,
			Headers: Headers{
				"Authorization":    "Bearer header-secret",
				"X-Request-Source": "source-pc",
			},
		},
	}}); err != nil {
		t.Fatal(err)
	}
}

func TestCoerceScalar(t *testing.T) {
	cases := map[string]any{
		"true": true, "false": false, "20": int64(20), "2.5": 2.5,
		"https://h:8006": "https://h:8006", "user@pam!t": "user@pam!t",
	}
	for in, want := range cases {
		if got := coerceScalar(in); got != want {
			t.Errorf("coerceScalar(%q) = %v (%T), want %v (%T)", in, got, got, want, want)
		}
	}
}
