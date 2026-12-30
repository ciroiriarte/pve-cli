package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

// checkSubcommand rejects `pc <group> <typo>`. Cobra only reports unknown
// commands at the root; below it, a group without a Run prints its help and
// exits 0, so a script can't tell that nothing happened. Giving groups a RunE
// would fix that too, but it also changes their usage line and puts their help
// behind the provider gate.
func checkSubcommand(root *cobra.Command, args []string) error {
	c, rest, err := root.Find(args)
	if err != nil || !c.HasParent() || !c.HasSubCommands() || c.Runnable() {
		return nil // cobra reports these itself
	}
	c.InitDefaultHelpFlag()
	if c.ParseFlags(rest) != nil {
		return nil // cobra reports the bad flag
	}
	if help, _ := c.Flags().GetBool("help"); help || c.Flags().NArg() == 0 {
		return nil
	}
	name := c.Flags().Arg(0)
	if name == "help" && c.Flags().NArg() == 1 {
		return nil // `pc vm help` shows the group's help
	}
	msg := fmt.Sprintf("unknown command %q for %q", name, c.CommandPath())
	c.SuggestionsMinimumDistance = 2
	if s := c.SuggestionsFor(name); len(s) > 0 {
		return fmt.Errorf("%s; did you mean %s?", msg, strings.Join(s, " or "))
	}
	return fmt.Errorf("%s; see `%s --help`", msg, c.CommandPath())
}
