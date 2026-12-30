package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

var logCmd = &cobra.Command{
	Use:   "log",
	Short: "Manage logging configuration",
	Long:  "Set log level or clear local log files.",
	RunE: func(cmd *cobra.Command, args []string) error {
		return logLevelCmd.RunE(cmd, args)
	},
}

var validLevels = []string{"debug", "info", "warn", "error"}

var logLevelCmd = &cobra.Command{
	Use:   "level [debug|info|warn|error]",
	Short: "Get or set the log level",
	Long: `Get or set the log level for the active environment.
Without arguments, prints the current level.
With an argument, sets the level and persists it to config.`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := loadConfig()
		if err != nil {
			return err
		}

		if len(args) == 0 {
			fmt.Printf("Current log level: %s\n", cfg.LogLevel)
			return nil
		}

		level := strings.ToLower(strings.TrimSpace(args[0]))
		valid := false
		for _, v := range validLevels {
			if level == v {
				valid = true
				break
			}
		}
		if !valid {
			return fmt.Errorf("invalid log level %q; valid levels: %s", args[0], strings.Join(validLevels, ", "))
		}

		if err := cfg.SetLogLevel(level); err != nil {
			return fmt.Errorf("failed to save log level: %w", err)
		}
		fmt.Printf("Log level set to %q\n", level)
		return nil
	},
}

var logClearCmd = &cobra.Command{
	Use:   "clear",
	Short: "Clear local log files",
	Long:  "Delete log files for the active environment and all accounts.",
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := loadConfig()
		if err != nil {
			return err
		}

		if err := cfg.ClearLogs(); err != nil {
			return err
		}
		fmt.Println("Cleared local logs for this environment.")
		return nil
	},
}

func init() {
	logCmd.AddCommand(logLevelCmd)
	logCmd.AddCommand(logClearCmd)
	rootCmd.AddCommand(logCmd)
}
