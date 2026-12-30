package cli

import (
	"os"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestCheckSubcommandRejectsUnknownInEveryGroup(t *testing.T) {
	groups := 0
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		if c.HasParent() && c.HasSubCommands() && !c.Runnable() {
			groups++
			path := strings.Fields(c.CommandPath())[1:]
			if err := checkSubcommand(NewRootCmd(), append(path, "no-such-verb", "102")); err == nil {
				t.Errorf("%s: unknown subcommand accepted", c.CommandPath())
			}
			if err := checkSubcommand(NewRootCmd(), path); err != nil {
				t.Errorf("%s: bare group rejected: %v", c.CommandPath(), err)
			}
		}
		for _, s := range c.Commands() {
			walk(s)
		}
	}
	walk(NewRootCmd())
	if groups < 50 {
		t.Fatalf("walked only %d groups", groups)
	}
}

func TestCheckSubcommand(t *testing.T) {
	for _, tc := range []struct{ args, want string }{
		{"ct unlock 102", `unknown command "unlock" for "pc ct"`},
		{"vm --context lab nosuch", `unknown command "nosuch" for "pc vm"`},
		{"--context lab vm nosuch", `unknown command "nosuch" for "pc vm"`},
		{"vm strat 100", "did you mean start"},
		{"vm help nosuch", `unknown command "help" for "pc vm"`},
		{"vm -- nosuch", `unknown command "nosuch" for "pc vm"`},
		{"vm --context lab", ""},
		{"vm nosuch --help", ""},
		{"vm help", ""},
		{"vm start 100", ""},
		{"vm nosuch --bogus", ""}, // cobra reports the flag
		{"nosuch", ""},            // cobra reports it at the root
		{"__complete vm nosuch", ""},
		{"", ""},
	} {
		err := checkSubcommand(NewRootCmd(), strings.Fields(tc.args))
		if tc.want == "" && err != nil {
			t.Errorf("%q: unexpected error %v", tc.args, err)
		}
		if tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%q: got %v, want %q", tc.args, err, tc.want)
		}
	}
}

func TestExecuteUnknownSubcommandExitCode(t *testing.T) {
	old := os.Args
	defer func() { os.Args = old }()
	os.Args = []string{"pc", "ct", "unlock", "102"}
	var code int
	stderr := captureStderr(t, func() { code = Execute() })
	if code != ExitGeneric || !strings.Contains(stderr, `unknown command "unlock" for "pc ct"`) {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
}
