package config

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"
)

func baseFile() *File {
	return &File{
		CurrentContext: "home",
		Contexts: map[string]Context{
			"home": {Profile: "homelab"},
		},
		Profiles: map[string]Profile{
			"homelab": {
				Provider: "pve",
				Server:   "https://pve1:8006",
				Auth:     AuthConfig{Type: "token", TokenID: "u@pam!c", Secret: "filesecret"},
				Defaults: ProfileDefault{Output: "json"},
			},
		},
	}
}

func TestResolveFromProfile(t *testing.T) {
	s, err := Resolve(baseFile(), Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	if s.Server != "https://pve1:8006" {
		t.Errorf("server = %q", s.Server)
	}
	if s.Output != "json" {
		t.Errorf("output = %q, want json (profile default)", s.Output)
	}
	if s.Secret != "filesecret" {
		t.Errorf("secret = %q", s.Secret)
	}
}

func TestEnvOverridesProfile(t *testing.T) {
	t.Setenv("PVE_CLI_SERVER", "https://env-host:8006")
	t.Setenv("PVE_CLI_TOKEN_SECRET", "envsecret")
	s, err := Resolve(baseFile(), Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	if s.Server != "https://env-host:8006" {
		t.Errorf("env did not override server: %q", s.Server)
	}
	if s.Secret != "envsecret" {
		t.Errorf("env did not override secret: %q", s.Secret)
	}
}

func TestFlagOverridesEnv(t *testing.T) {
	t.Setenv("PVE_CLI_SERVER", "https://env-host:8006")
	s, err := Resolve(baseFile(), Overrides{Server: "https://flag-host:8006"})
	if err != nil {
		t.Fatal(err)
	}
	if s.Server != "https://flag-host:8006" {
		t.Errorf("flag did not win: %q", s.Server)
	}
}

func TestResolveHeadersPrecedenceAndCanonicalization(t *testing.T) {
	t.Setenv("PVE_CLI_HEADERS", "X-Shared: from env\nX-Env-Only: env")
	f := baseFile()
	p := f.Profiles["homelab"]
	p.Headers = map[string]string{"x-shared": "from profile", "X-Profile-Only": "profile"}
	f.Profiles["homelab"] = p

	s, err := Resolve(f, Overrides{Headers: []string{"x-SHARED: from flag", "X-Flag-Only: flag"}})
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"X-Shared": "from flag", "X-Env-Only": "env", "X-Profile-Only": "profile", "X-Flag-Only": "flag",
	} {
		if got := s.Headers[name]; got != want {
			t.Errorf("header %s = %q, want %q", name, got, want)
		}
	}
	for name := range s.Headers {
		if name != "X-Shared" && name != "X-Env-Only" && name != "X-Profile-Only" && name != "X-Flag-Only" {
			t.Errorf("header name %q was not canonicalized", name)
		}
	}
}

func TestResolveHeadersRejectReservedAndMalformedInput(t *testing.T) {
	t.Run("profile reserved", func(t *testing.T) {
		t.Setenv("PVE_CLI_HEADERS", "")
		f := baseFile()
		p := f.Profiles["homelab"]
		p.Headers = map[string]string{"authorization": "not allowed"}
		f.Profiles["homelab"] = p
		_, err := Resolve(f, Overrides{})
		if err == nil || !strings.Contains(err.Error(), `profile "homelab" headers`) || !strings.Contains(err.Error(), `"authorization"`) {
			t.Fatalf("expected profile reserved-header error, got %v", err)
		}
	})
	t.Run("env reserved", func(t *testing.T) {
		t.Setenv("PVE_CLI_HEADERS", "Cookie: nope")
		_, err := Resolve(baseFile(), Overrides{})
		if err == nil || !strings.Contains(err.Error(), "PVE_CLI_HEADERS") || !strings.Contains(err.Error(), "Cookie") {
			t.Fatalf("expected env reserved-header error, got %v", err)
		}
	})
	t.Run("flag reserved", func(t *testing.T) {
		t.Setenv("PVE_CLI_HEADERS", "")
		_, err := Resolve(baseFile(), Overrides{Headers: []string{"Content-Type: nope"}})
		if err == nil || !strings.Contains(err.Error(), "--header flag") || !strings.Contains(err.Error(), "Content-Type") {
			t.Fatalf("expected flag reserved-header error, got %v", err)
		}
	})
	t.Run("malformed env", func(t *testing.T) {
		t.Setenv("PVE_CLI_HEADERS", "not a header")
		_, err := Resolve(baseFile(), Overrides{})
		if err == nil || !strings.Contains(err.Error(), "PVE_CLI_HEADERS line 1") || !strings.Contains(err.Error(), "malformed") {
			t.Fatalf("expected source-named malformed-header error, got %v", err)
		}
	})
	t.Run("invalid names and values", func(t *testing.T) {
		t.Setenv("PVE_CLI_HEADERS", "")
		for _, line := range []string{
			"Bad Name: value", "X-Test: a\r\nb", "X-Test: a\x00b",
			"X-Test: a\x01b", "X-Test: a\x7fb",
		} {
			_, err := Resolve(baseFile(), Overrides{Headers: []string{line}})
			if err == nil || !strings.Contains(err.Error(), "--header flag") {
				t.Errorf("Resolve(%q) error = %v, want source-named validation error", line, err)
			}
		}
		for _, value := range []string{"a\tb", "a\x80b"} {
			if _, _, err := ValidateHeader("X-Test", value, "test"); err != nil {
				t.Errorf("ValidateHeader allowed value %q returned error: %v", value, err)
			}
		}
	})
	t.Run("websocket and replay headers reserved", func(t *testing.T) {
		for _, name := range []string{
			"Upgrade", "Sec-WebSocket-Key", "sec-websocket-version", "Sec-WebSocket-Protocol",
			"Sec-WebSocket-Extensions", "sEc-WeBsOcKeT-Custom", "Idempotency-Key", "X-Idempotency-Key",
		} {
			if _, _, err := ValidateHeader(name, "value", "test"); err == nil {
				t.Errorf("ValidateHeader(%q) succeeded; want reserved-header error", name)
			}
		}
		if _, _, err := ValidateHeader("X-Proxy-Upgrade", "value", "test"); err != nil {
			t.Errorf("ordinary proxy header rejected: %v", err)
		}
	})
}

func TestResolveSkipsProfileHeadersWhenServerOverrideDiffers(t *testing.T) {
	for _, tc := range []struct {
		name   string
		server string
		isEnv  bool
	}{
		{name: "flag --server", server: "https://other:8006"},
		{name: "PVE_CLI_SERVER", server: "https://env-other:8006", isEnv: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PVE_CLI_HEADERS", "X-Env-Only: still-sent")
			t.Setenv("PVE_CLI_SERVER", "")
			f := baseFile()
			p := f.Profiles["homelab"]
			p.Headers = Headers{"X-Saved": "must-not-send"}
			f.Profiles["homelab"] = p
			var warning bytes.Buffer
			ov := Overrides{Warn: &warning}
			if tc.isEnv {
				t.Setenv("PVE_CLI_SERVER", tc.server)
			} else {
				ov.Server = tc.server
			}
			s, err := Resolve(f, ov)
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := s.Headers["X-Saved"]; ok {
				t.Errorf("saved profile header was sent to a different server: %#v", s.Headers)
			}
			if got := s.Headers["X-Env-Only"]; got != "still-sent" {
				t.Errorf("PVE_CLI_HEADERS value = %q, want still-sent", got)
			}
			for _, want := range []string{"saved headers", "were not sent", "--header/PVE_CLI_HEADERS", "pc config header set"} {
				if !strings.Contains(warning.String(), want) {
					t.Errorf("warning %q does not contain %q", warning.String(), want)
				}
			}
		})
	}
}

func TestSameServerNormalizesDefaultPortAndTrailingSlash(t *testing.T) {
	cases := []struct {
		provider, a, b string
	}{
		{"pve", "https://pve.example", "https://PVE.example:443/"},
		{"pdm", "https://pdm.example:443/", "https://pdm.example"},
		{"pve", "http://pve.example", "http://PVE.example:80/"},
		{"pdm", "http://pdm.example:80/", "http://pdm.example"},
		{"pbs", "https://pbs.example", "https://pbs.example:8007///"},
		{"pbs", "http://pbs.example", "http://pbs.example:8007"},
	}
	for _, tc := range cases {
		if !SameServer(tc.provider, tc.a, tc.b) {
			t.Errorf("SameServer(%q, %q, %q) = false, want true", tc.provider, tc.a, tc.b)
		}
	}
	for _, tc := range []struct {
		provider, a, b string
	}{
		{"pve", "https://pve.example", "https://pve.example:8006"},
		{"pdm", "https://pdm.example", "https://pdm.example:8006"},
		{"pve", "http://pve.example", "http://pve.example:443"},
		{"pve", "https://pve.example:443", "https://pve.example:9443"},
		{"pdm", "https://pdm.example:443", "https://pdm.example:8006"},
		{"pbs", "https://pbs.example:8007", "https://pbs.example:9443"},
		{"pbs", "http://pbs.example", "http://pbs.example:80"},
	} {
		if SameServer(tc.provider, tc.a, tc.b) {
			t.Errorf("SameServer(%q, %q, %q) = true, want false", tc.provider, tc.a, tc.b)
		}
	}
}

func TestSameServerEndpointUsesEachProvidersDefaults(t *testing.T) {
	for _, tc := range []struct {
		providerA, serverA, providerB, serverB string
		want                                   bool
	}{
		{"pve", "https://pve.example", "pdm", "https://pve.example:443", true},
		{"pbs", "https://pbs.example", "pve", "https://pbs.example", false},
		{"", "https://pve.example", "pve", "https://pve.example:443", true},
	} {
		if got := sameServerEndpoint(tc.providerA, tc.serverA, tc.providerB, tc.serverB); got != tc.want {
			t.Errorf("sameServerEndpoint(%q, %q, %q, %q) = %t, want %t", tc.providerA, tc.serverA, tc.providerB, tc.serverB, got, tc.want)
		}
	}
}

func TestHeaderFromMap(t *testing.T) {
	got := HeaderFromMap(Headers{"X-Test": "value"})
	if got.Get("X-Test") != "value" {
		t.Errorf("HeaderFromMap value = %q", got.Get("X-Test"))
	}
}

func TestUnknownProfileErrors(t *testing.T) {
	if _, err := Resolve(baseFile(), Overrides{Profile: "nope"}); err == nil {
		t.Fatal("expected error for unknown profile")
	}
}

func TestValidateRequiresServerAndCreds(t *testing.T) {
	if err := (&Settings{AuthType: "token", TokenID: "x", Secret: "y"}).Validate(); err == nil {
		t.Error("expected error without server")
	}
	if err := (&Settings{Server: "https://h:8006", AuthType: "token"}).Validate(); err == nil {
		t.Error("expected error without token creds")
	}
	if err := (&Settings{Server: "https://h:8006", AuthType: "token", TokenID: "x", Secret: "y"}).Validate(); err != nil {
		t.Errorf("unexpected error: %v", err)
	}
}

// keyringRefFile is baseFile with the secret behind a keyring reference.
func keyringRefFile() *File {
	f := baseFile()
	p := f.Profiles["homelab"]
	p.Auth.Secret = ""
	p.Auth.SecretRef = "keyring://pve-cli/homelab"
	f.Profiles["homelab"] = p
	return f
}

// #34: a locked/unavailable keyring must not block a valid env or flag secret —
// the profile reference is only dereferenced when nothing higher is set.
func TestUnavailableKeyringDoesNotBlockOverrides(t *testing.T) {
	keyring.MockInitWithError(errors.New("keyring locked"))
	t.Cleanup(keyring.MockInit)

	t.Run("env", func(t *testing.T) {
		t.Setenv("PVE_CLI_TOKEN_SECRET", "envsecret")
		s, err := Resolve(keyringRefFile(), Overrides{})
		if err != nil {
			t.Fatalf("env secret should bypass the keyring: %v", err)
		}
		if s.Secret != "envsecret" {
			t.Errorf("secret = %q, want envsecret", s.Secret)
		}
	})
	t.Run("flag", func(t *testing.T) {
		s, err := Resolve(keyringRefFile(), Overrides{Secret: "flagsecret"})
		if err != nil {
			t.Fatalf("flag secret should bypass the keyring: %v", err)
		}
		if s.Secret != "flagsecret" {
			t.Errorf("secret = %q, want flagsecret", s.Secret)
		}
	})
	t.Run("flag ref", func(t *testing.T) {
		t.Setenv("PC_TEST_SECRET", "refsecret")
		t.Setenv("PVE_CLI_TOKEN_SECRET", "envsecret")
		s, err := Resolve(keyringRefFile(), Overrides{SecretRef: "env:PC_TEST_SECRET"})
		if err != nil {
			t.Fatalf("flag ref should bypass the keyring: %v", err)
		}
		if s.Secret != "refsecret" {
			t.Errorf("secret = %q, want refsecret (flag ref beats env)", s.Secret)
		}
	})
	t.Run("nothing else", func(t *testing.T) {
		_, err := Resolve(keyringRefFile(), Overrides{})
		if err == nil || !strings.Contains(err.Error(), "keyring") {
			t.Fatalf("expected a clear keyring error, got %v", err)
		}
	})
}

// #34: SecretSource names the source that actually won, not the profile's.
func TestSecretSourceReportsWinner(t *testing.T) {
	keyring.MockInit()
	t.Setenv("PC_TEST_SECRET", "x")
	cases := []struct {
		name, env string
		f         *File
		ov        Overrides
		want      string
	}{
		{"flag", "e", keyringRefFile(), Overrides{Secret: "f"}, "flag --token-secret"},
		{"flag ref", "e", keyringRefFile(), Overrides{SecretRef: "env:PC_TEST_SECRET"}, "flag --token-secret-ref env:PC_TEST_SECRET"},
		{"env", "e", keyringRefFile(), Overrides{}, "env PVE_CLI_TOKEN_SECRET"},
		{"inline", "", baseFile(), Overrides{}, "inline (plaintext in config)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("PVE_CLI_TOKEN_SECRET", c.env)
			s, err := Resolve(c.f, c.ov)
			if err != nil {
				t.Fatal(err)
			}
			if s.SecretSource != c.want {
				t.Errorf("SecretSource = %q, want %q", s.SecretSource, c.want)
			}
		})
	}
	if err := keyring.Set("pve-cli", "homelab", "kr"); err != nil {
		t.Fatal(err)
	}
	s, err := Resolve(keyringRefFile(), Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	if s.SecretSource != "profile keyring://pve-cli/homelab" || s.Secret != "kr" {
		t.Errorf("profile ref: source=%q secret=%q", s.SecretSource, s.Secret)
	}
}

func TestSecretRefOverrideEmptyErrors(t *testing.T) {
	t.Setenv("PC_TEST_EMPTY", "")
	if _, err := Resolve(baseFile(), Overrides{SecretRef: "env:PC_TEST_EMPTY"}); err == nil {
		t.Fatal("expected error for a ref that resolves to an empty secret")
	}
}
