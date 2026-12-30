package cmd

import (
	"fmt"
	"os"

	"github.com/kerynex/kerynex-cli/internal/app"
	"github.com/kerynex/kerynex-cli/internal/config"
	"github.com/kerynex/kerynex-cli/internal/version"
	"github.com/spf13/cobra"
)

var (
	cfgFile     string
	envName     string
	logLevel    string
	accountName string
	forceLogin  bool
)

// rootCmd is the default command that launches the TUI.
var rootCmd = &cobra.Command{
	Use:     "kerynex-cli",
	Short:   "Kerynex CLI - Terminal IM Client",
	Version: version.GitVersion,
	Long: `Kerynex CLI is a terminal-based instant messaging client.

First run will show the login page where you can register or sign in.
Subsequent runs auto-login with the last active account.
Data is stored under ~/.kerynex/servers/<scope>/accounts/user_<id>/.`,
	SilenceUsage:  true,
	SilenceErrors: true,
	RunE:          runTUI,
}

func init() {
	rootCmd.PersistentFlags().StringVar(&cfgFile, "config", "", "config file (default: ~/.kerynex/config.yaml)")
	rootCmd.PersistentFlags().StringVar(&envName, "env", "", "environment to use (overrides active_env in config)")
	rootCmd.PersistentFlags().StringVar(&logLevel, "log-level", "", "log level: debug, info, warn, error (overrides config)")
	rootCmd.Flags().StringVar(&accountName, "account", "", "account identity to use for this session (not persisted)")
	rootCmd.Flags().BoolVar(&forceLogin, "login", false, "skip auto-login and show login page")
}

// Execute runs the root command.
func Execute() {
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// loadConfig loads config and applies the --env override if set.
func loadConfig() (*config.Config, error) {
	cfg, err := config.Load(cfgFile)
	if err != nil {
		return nil, err
	}
	if envName != "" {
		if _, ok := cfg.Environments[envName]; !ok {
			return nil, fmt.Errorf("environment %q not found in config", envName)
		}
		cfg.ActiveEnv = envName
	}
	return cfg, nil
}

// runTUI delegates to App.Run for the full TUI lifecycle.
func runTUI(cmd *cobra.Command, _ []string) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}

	a, err := app.New(cfg, app.Options{
		ForceLogin:       forceLogin,
		AccountOverride:  accountName,
		LogLevelOverride: logLevel,
	})
	if err != nil {
		return err
	}

	return a.Run(cmd.Context())
}
