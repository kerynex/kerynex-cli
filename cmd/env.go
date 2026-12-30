package cmd

import (
	"fmt"
	"os"
	"sort"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

var envCmd = &cobra.Command{
	Use:   "env",
	Short: "Manage server environments",
	Long:  "Create, list, switch, and delete server environments (e.g., local, uat, prod).",
	RunE: func(cmd *cobra.Command, args []string) error {
		return envListCmd.RunE(cmd, args)
	},
}

var envListCmd = &cobra.Command{
	Use:   "list",
	Short: "List all environments",
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := loadConfig()
		if err != nil {
			return err
		}

		names := cfg.ListEnvironments()
		sort.Strings(names)

		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		_, _ = fmt.Fprintln(w, "NAME\tSERVER\tACTIVE") //nolint:errcheck // flushed below
		for _, name := range names {
			env := cfg.Environments[name]
			active := ""
			if name == cfg.ActiveEnv {
				active = "*"
			}
			_, _ = fmt.Fprintf(w, "%s\t%s\t%s\n", name, env.ServerAddr, active) //nolint:errcheck // flushed below
		}
		return w.Flush()
	},
}

var envCreateServerAddr string

var envCreateCmd = &cobra.Command{
	Use:   "create <name>",
	Short: "Create a new environment",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := loadConfig()
		if err != nil {
			return err
		}

		name := args[0]
		if envCreateServerAddr == "" {
			return fmt.Errorf("--server is required")
		}

		if err := cfg.AddEnvironment(name, envCreateServerAddr); err != nil {
			return err
		}
		fmt.Printf("Environment %q created with server %s\n", name, envCreateServerAddr)
		return nil
	},
}

var envUseRun bool

var envUseCmd = &cobra.Command{
	Use:   "use <name>",
	Short: "Switch active environment",
	Long: `Switch the active environment.
Use --run to launch the TUI immediately after switching.`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := loadConfig()
		if err != nil {
			return err
		}

		name := args[0]
		if err := cfg.SetActiveEnv(name); err != nil {
			return err
		}
		fmt.Printf("Switched to environment %q (%s)\n", name, cfg.Environments[name].ServerAddr)

		if envUseRun {
			return runTUI(cmd, nil)
		}
		return nil
	},
}

var envDeleteCmd = &cobra.Command{
	Use:   "delete <name>",
	Short: "Delete an environment",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := loadConfig()
		if err != nil {
			return err
		}

		name := args[0]
		if err := cfg.RemoveEnvironment(name); err != nil {
			return err
		}
		fmt.Printf("Environment %q deleted\n", name)
		return nil
	},
}

func init() {
	envCreateCmd.Flags().StringVar(&envCreateServerAddr, "server", "", "server address (required)")
	envUseCmd.Flags().BoolVar(&envUseRun, "run", false, "launch TUI after switching environment")

	envCmd.AddCommand(envListCmd)
	envCmd.AddCommand(envCreateCmd)
	envCmd.AddCommand(envUseCmd)
	envCmd.AddCommand(envDeleteCmd)
	rootCmd.AddCommand(envCmd)
}
