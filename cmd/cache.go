package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

var cacheCmd = &cobra.Command{
	Use:   "cache",
	Short: "Manage local cached data",
	Long:  "List, inspect, and clear locally cached data (accounts, databases, downloads, tokens).",
	RunE: func(cmd *cobra.Command, args []string) error {
		return cacheListCmd.RunE(cmd, args)
	},
}

var cacheClearAll bool

var cacheClearCmd = &cobra.Command{
	Use:   "clear [identity]",
	Short: "Clear local cached data",
	Long: `Clear local data for the selected environment and server. Close its clients first.
Without an identity, remove the active account. Specify user_<id> from cache list
to remove one account, including its profile, database, credentials and downloads.
Use --all alone to remove all of these accounts and the environment log.
This does not sign out devices, delete a server account or remove exported files.`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		selector := ""
		if len(args) > 0 {
			if cacheClearAll || strings.TrimSpace(args[0]) == "" {
				return fmt.Errorf("specify one non-empty identity or --all")
			}
			selector = args[0]
		}
		cfg, err := loadConfig()
		if err != nil {
			return err
		}
		if err := cfg.ClearCache(selector, cacheClearAll); err != nil {
			return err
		}
		if cacheClearAll {
			fmt.Println("Cleared local accounts and logs for this environment.")
		} else {
			fmt.Println("Cleared local account data and registry entry.")
		}
		return nil
	},
}

var cacheListCmd = &cobra.Command{
	Use:   "list",
	Short: "List cached data for the active environment",
	RunE: func(cmd *cobra.Command, args []string) error {
		cfg, err := loadConfig()
		if err != nil {
			return err
		}

		envDir := cfg.EnvDir()
		fmt.Printf("Environment: %s\n", cfg.ActiveEnv)
		fmt.Printf("Data directory: %s\n\n", envDir)

		// Show global log file size (pre-login log).
		if info, err := os.Stat(cfg.LogPath()); err == nil {
			fmt.Printf("Global log: %s (%s)\n", cfg.LogPath(), formatSize(info.Size()))
		}

		// Show accounts.
		reg, err := cfg.LoadRegistry()
		if err != nil {
			return fmt.Errorf("failed to load registry: %w", err)
		}

		if len(reg.Accounts) == 0 {
			fmt.Println("\nNo cached accounts.")
			return nil
		}

		fmt.Printf("\nCached accounts (%d):\n", len(reg.Accounts))
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		_, _ = fmt.Fprintln(w, "IDENTITY\tNICKNAME\tSIZE\tACTIVE") //nolint:errcheck // flushed below

		// Sort by identity for stable output.
		accounts := make([]*accountInfo, 0, len(reg.Accounts))
		for _, a := range reg.Accounts {
			dir := cfg.AccountDir(a.Identity)
			size := dirSize(dir)
			active := ""
			if a.Identity == reg.Active {
				active = "*"
			}
			accounts = append(accounts, &accountInfo{
				identity: a.Identity,
				nickname: a.Nickname,
				size:     size,
				active:   active,
			})
		}
		sort.Slice(accounts, func(i, j int) bool {
			return accounts[i].identity < accounts[j].identity
		})
		for _, a := range accounts {
			_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", a.identity, a.nickname, formatSize(a.size), a.active) //nolint:errcheck // flushed below
		}
		return w.Flush()
	},
}

type accountInfo struct {
	identity string
	nickname string
	size     int64
	active   string
}

func init() {
	cacheClearCmd.Flags().BoolVar(&cacheClearAll, "all", false, "clear ALL accounts and environment data")

	cacheCmd.AddCommand(cacheClearCmd)
	cacheCmd.AddCommand(cacheListCmd)
	rootCmd.AddCommand(cacheCmd)
}

// dirSize calculates total size of all files in a directory.
func dirSize(path string) int64 {
	var size int64
	_ = filepath.Walk(path, func(_ string, info os.FileInfo, err error) error {
		if err != nil {
			return nil //nolint:nilerr // skip inaccessible entries, continue walking
		}
		if !info.IsDir() {
			size += info.Size()
		}
		return nil
	})
	return size
}

// formatSize returns a human-readable file size.
func formatSize(bytes int64) string {
	const (
		kb = 1024
		mb = kb * 1024
		gb = mb * 1024
	)
	switch {
	case bytes >= gb:
		return fmt.Sprintf("%.1f GB", float64(bytes)/float64(gb))
	case bytes >= mb:
		return fmt.Sprintf("%.1f MB", float64(bytes)/float64(mb))
	case bytes >= kb:
		return fmt.Sprintf("%.1f KB", float64(bytes)/float64(kb))
	default:
		return fmt.Sprintf("%d B", bytes)
	}
}
