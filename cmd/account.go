package cmd

import (
	"fmt"
	"os"
	"sort"
	"text/tabwriter"

	apiv1 "github.com/kerynex/kerynex-proto/gen/go/api/v1"
	"github.com/spf13/cobra"
)

var accountCmd = &cobra.Command{
	Use:   "account",
	Short: "Manage local accounts",
	Long:  "List, switch, and inspect locally registered accounts for the active environment.",
	RunE: func(cmd *cobra.Command, args []string) error {
		return accountListCmd.RunE(cmd, args)
	},
}

var accountListCmd = &cobra.Command{
	Use:   "list",
	Short: "List all registered accounts",
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := loadConfig()
		if err != nil {
			return err
		}

		reg, err := cfg.LoadRegistry()
		if err != nil {
			return fmt.Errorf("failed to load registry: %w", err)
		}

		if len(reg.Accounts) == 0 {
			fmt.Println("No registered accounts.")
			return nil
		}

		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		_, _ = fmt.Fprintln(w, "IDENTITY\tTYPE\tVALUE\tNICKNAME\tUSER_ID\tACTIVE") //nolint:errcheck // flushed below

		entries := make([]*struct {
			identity     string
			identityType string
			rawValue     string
			nickname     string
			userID       int32
			active       string
		}, 0, len(reg.Accounts))

		for _, a := range reg.Accounts {
			active := ""
			if a.Identity == reg.Active {
				active = "*"
			}
			typeName := "unknown"
			switch a.IdentityType {
			case apiv1.IdentityType_IDENTITY_TYPE_EMAIL:
				typeName = "email"
			case apiv1.IdentityType_IDENTITY_TYPE_PHONE:
				typeName = "phone"
			case apiv1.IdentityType_IDENTITY_TYPE_UNSPECIFIED:
				// typeName stays "unknown"
			}
			entries = append(entries, &struct {
				identity     string
				identityType string
				rawValue     string
				nickname     string
				userID       int32
				active       string
			}{a.Identity, typeName, a.RawValue, a.Nickname, a.UserID, active})
		}
		sort.Slice(entries, func(i, j int) bool {
			return entries[i].identity < entries[j].identity
		})
		for _, e := range entries {
			_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%d\t%s\n", e.identity, e.identityType, e.rawValue, e.nickname, e.userID, e.active) //nolint:errcheck // flushed below
		}
		return w.Flush()
	},
}

var accountUseRun bool

var accountUseCmd = &cobra.Command{
	Use:   "use <identity>",
	Short: "Switch the active account",
	Long: `Switch the active account for the current environment.
The next TUI launch will auto-login with this account.
Use "kerynex-cli account list" to see available identities.
Use --run to launch the TUI immediately after switching.`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := loadConfig()
		if err != nil {
			return err
		}

		identity := args[0]
		if err := cfg.SetActiveAccount(identity); err != nil {
			return err
		}
		fmt.Printf("Switched active account to %q\n", identity)

		if accountUseRun {
			return runTUI(cmd, nil)
		}
		return nil
	},
}

var accountCurrentCmd = &cobra.Command{
	Use:   "current",
	Short: "Show the current active account",
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := loadConfig()
		if err != nil {
			return err
		}

		active, err := cfg.ActiveAccount()
		if err != nil {
			return fmt.Errorf("failed to load active account: %w", err)
		}
		if active == nil {
			fmt.Println("No active account.")
			return nil
		}
		fmt.Printf("Identity:  %s\n", active.Identity)
		fmt.Printf("Value:     %s\n", active.RawValue)
		fmt.Printf("Nickname:  %s\n", active.Nickname)
		fmt.Printf("User ID:   %d\n", active.UserID)
		return nil
	},
}

func init() {
	accountUseCmd.Flags().BoolVar(&accountUseRun, "run", false, "launch TUI after switching account")
	accountCmd.AddCommand(accountListCmd)
	accountCmd.AddCommand(accountUseCmd)
	accountCmd.AddCommand(accountCurrentCmd)
	rootCmd.AddCommand(accountCmd)
}
