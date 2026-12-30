package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
)

// The release packager supplies the notices for the target platform.
var thirdPartyNotices string

func init() {
	rootCmd.AddCommand(&cobra.Command{
		Use:   "licenses",
		Short: "Print the third-party notices bundled with this release",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if thirdPartyNotices == "" {
				return fmt.Errorf("this development build has no bundled notices, use scripts/package.py for release builds")
			}
			_, err := fmt.Fprint(cmd.OutOrStdout(), thirdPartyNotices)
			return err
		},
	})
}
