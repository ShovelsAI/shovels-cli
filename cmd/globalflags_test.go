package cmd

import (
	"bytes"
	"maps"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// --- Error conditions ---

func TestUnclassifiedCommandAdvertisesEveryAPIOnlyFlag(t *testing.T) {
	root := &cobra.Command{Use: "shovels"}
	unclassified := &cobra.Command{Use: "unclassified", Run: func(*cobra.Command, []string) {}}
	root.AddCommand(unclassified)

	advertised := advertisedAPIOnlyFlags(unclassified)

	for _, flag := range []string{"limit", "max-records", "no-retry", "timeout", "dry-run"} {
		if !advertised[flag] {
			t.Errorf("a command with no contract record should still advertise --%s, got %v", flag, advertised)
		}
	}
}

// Fail open, matching the help filter: an unclassified command advertises all
// five, and rejecting one it advertises would make help a lie.
//
// The case is posed rather than driven through the binary because
// TestEveryRunnableCommandHasAValidContractRecord forbids a shipped command
// without a record, fixtures included. A posed tree carries its own flag set,
// so marking a flag Changed here says nothing about any other case.
func TestUnclassifiedCommandRejectsNoAPIOnlyFlag(t *testing.T) {
	root := &cobra.Command{Use: "shovels"}
	root.PersistentFlags().String("limit", "50", "maximum records")
	unclassified := &cobra.Command{Use: "unclassified", Run: func(*cobra.Command, []string) {}}
	root.AddCommand(unclassified)
	if err := unclassified.ParseFlags([]string{"--limit", "3"}); err != nil {
		t.Fatalf("parsing --limit on the posed command: %v", err)
	}

	unhonored := unhonoredAPIOnlyFlags(unclassified)

	if len(unhonored) != 0 {
		t.Errorf("a command with no contract record should reject nothing, got %v", unhonored)
	}
}

// --- Edge cases ---

// version honors none of the five and renders through cobra's default usage
// template, whose Global Flags expression is substituted for the filter. A
// cobra release renaming that expression makes the substitution a silent
// no-op, and --limit comes back; --base-url proves the section still renders.
func TestDefaultUsageTemplateAdvertisesOnlyTheHonoredGlobalFlags(t *testing.T) {
	usage := versionCmd.UsageString()

	if strings.Contains(usage, "--limit") {
		t.Errorf("version usage should not advertise the unhonored --limit, got:\n%s", usage)
	}
	if !strings.Contains(usage, "--base-url") {
		t.Errorf("version usage should advertise --base-url, got:\n%s", usage)
	}
}

// Every command wired to writeGroupedUsage honors all five flags, so only a
// command posed against a filtered record shows that path filters too.
func TestGroupedUsageAdvertisesOnlyTheHonoredGlobalFlags(t *testing.T) {
	root := &cobra.Command{Use: "shovels"}
	root.PersistentFlags().String("limit", "50", "maximum records")
	root.PersistentFlags().Bool("dry-run", false, "print the request")
	config := &cobra.Command{Use: "config"}
	set := &cobra.Command{Use: "set", Run: func(*cobra.Command, []string) {}}
	set.Flags().Bool("force", false, "overwrite an existing value")
	config.AddCommand(set)
	root.AddCommand(config)
	setGroupedUsage(set, []flagGroup{{Title: "Required Flags", Names: []string{"force"}}})
	var usage bytes.Buffer
	set.SetOut(&usage)

	_ = set.Usage()

	if !strings.Contains(usage.String(), "--dry-run") {
		t.Errorf("grouped usage should advertise the honored --dry-run, got:\n%s", usage.String())
	}
	if strings.Contains(usage.String(), "--limit") {
		t.Errorf("grouped usage should not advertise the unhonored --limit, got:\n%s", usage.String())
	}
}

// TestGroupCommandAdvertisesWhatItsSubcommandsHonor pins that config shows only
// --dry-run, the one API-only flag that config set honors and config show does
// not.
func TestGroupCommandAdvertisesWhatItsSubcommandsHonor(t *testing.T) {
	advertised := advertisedAPIOnlyFlags(configCmd)

	if !maps.Equal(advertised, map[string]bool{"dry-run": true}) {
		t.Errorf("config should advertise only --dry-run, got %v", advertised)
	}
}

// standInGlobalFlags registers, on a command built in a test, the persistent
// flags root.go's init puts on the real root, so a run function that reads
// them can be exercised without the root command and its PersistentPreRunE.
func standInGlobalFlags(cmd *cobra.Command) {
	cmd.Flags().Bool("dry-run", false, "")
	cmd.Flags().String("timeout", "30s", "")
	cmd.Flags().Bool("no-retry", false, "")
	cmd.Flags().String("limit", "50", "")
	cmd.Flags().Int("max-records", 10000, "")
}
