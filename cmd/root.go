package cmd

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
)

var (
	verbose bool
	quiet   bool
)

var rootCmd = &cobra.Command{
	Use:   "hoptag",
	Short: "hoptag — Modern Infrastructure as Code (IaC) Auto-Tagger & Governance CLI",
	Long: `hoptag is a high-performance, AST-safe CLI tool developed by Hoopoe Labs.
It automatically scans Terraform / OpenTofu IaC files and injects, merges, and validates
resource tags and labels across AWS, Microsoft Azure, and Google Cloud Platform (GCP).

Features:
  - AST-safe: Preserves comments, whitespace, and formatting using HashiCorp hclwrite.
  - Multi-Cloud: Seamlessly targets AWS (tags), Azure (tags), and GCP (labels).
  - Non-destructive: In-place edits, native override files, or clean backups.
  - Governance-ready: Enforces required tag keys and regex value compliance.`,
	SilenceUsage:  true,
	SilenceErrors: true,
}

// Execute runs the root command.
func Execute() {
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "%s %s\n", red(bold("Error:")), err)
		os.Exit(1)
	}
}

func init() {
	rootCmd.PersistentFlags().BoolVarP(&verbose, "verbose", "v", false, "Enable verbose output")
	rootCmd.PersistentFlags().BoolVarP(&quiet, "quiet", "q", false, "Suppress non-error output")
}

// Color helpers
func green(s string) string {
	return "\033[32m" + s + "\033[0m"
}

func yellow(s string) string {
	return "\033[33m" + s + "\033[0m"
}

func red(s string) string {
	return "\033[31m" + s + "\033[0m"
}

func cyan(s string) string {
	return "\033[36m" + s + "\033[0m"
}

func bold(s string) string {
	return "\033[1m" + s + "\033[0m"
}

func printBanner() {
	if quiet {
		return
	}
	fmt.Printf("\033[1;96m%s\033[0m  \033[1;97m%s\033[0m\n\n", boldGlyphs("hoptag"), boldGlyphs(Version))
}

// boldGlyphs maps letters and digits to a bold typeface so the header stays
// bold in terminals that ignore the ANSI bold attribute.
func boldGlyphs(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'A' && r <= 'Z':
			r = r - 'A' + 0x1D5D4
		case r >= 'a' && r <= 'z':
			r = r - 'a' + 0x1D5EE
		case r >= '0' && r <= '9':
			r = r - '0' + 0x1D7EC
		}
		b.WriteRune(r)
	}
	return b.String()
}
