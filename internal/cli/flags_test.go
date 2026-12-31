package cli

import (
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// Registering a flag writes its default into the variable. When two commands share a
// variable but not the default, the last registration wins for both, and --help keeps
// showing a default that is not used.
func TestFlagsStartWithTheirDocumentedDefault(t *testing.T) {
	var check func(cmd *cobra.Command)
	check = func(cmd *cobra.Command) {
		cmd.LocalNonPersistentFlags().VisitAll(func(f *pflag.Flag) {
			if !f.Changed && f.Value.String() != f.DefValue {
				t.Errorf("%s --%s: starts as %q, documented default %q", cmd.CommandPath(), f.Name, f.Value, f.DefValue)
			}
		})
		for _, sub := range cmd.Commands() {
			check(sub)
		}
	}
	check(rootCmd)
}
