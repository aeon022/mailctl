package cmd

import (
	"fmt"
	"time"

	"github.com/aeon022/mailctl/internal/mail"
	"github.com/spf13/cobra"
)

var (
	pendingDays, pendingWithin int
	pendingFolder              string
	pendingAll                 bool
)

var pendingCmd = &cobra.Command{
	Use:   "pending",
	Short: "Conversations still waiting for your reply",
	Example: `  mailctl pending
  mailctl pending --days 3 --folder künstler`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		day := 24 * time.Hour
		msgs, err := mail.AwaitingReply(time.Duration(pendingDays)*day, time.Duration(pendingWithin)*day, pendingFolder, pendingAll, time.Now())
		if err != nil {
			return err
		}
		return printMessages(mail.WithoutIgnored(msgs))
	},
}

var pendingIgnoreCmd = &cobra.Command{
	Use:     "ignore <text>",
	Short:   "Hide senders or subjects containing this text from pending",
	Example: `  mailctl pending ignore @example.org`,
	Args:    cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := mail.AddIgnore(args[0]); err != nil {
			return err
		}
		fmt.Printf("Ignoring %q (%s)\n", args[0], mail.IgnoreFile())
		return nil
	},
}

func init() {
	pendingCmd.AddCommand(pendingIgnoreCmd)
	pendingCmd.Flags().IntVar(&pendingDays, "days", 7, "Unanswered for at least this many days")
	pendingCmd.Flags().IntVar(&pendingWithin, "within", 30, "Ignore anything older than this many days")
	pendingCmd.Flags().StringVar(&pendingFolder, "folder", "", "Only mailboxes containing this text")
	pendingCmd.Flags().BoolVar(&pendingAll, "all", false, "Also list mails that do not look like a request")
	rootCmd.AddCommand(pendingCmd)
}
