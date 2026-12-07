package cmd

import (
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
		return printMessages(msgs)
	},
}

func init() {
	pendingCmd.Flags().IntVar(&pendingDays, "days", 7, "Unanswered for at least this many days")
	pendingCmd.Flags().IntVar(&pendingWithin, "within", 30, "Ignore anything older than this many days")
	pendingCmd.Flags().StringVar(&pendingFolder, "folder", "", "Only mailboxes containing this text")
	pendingCmd.Flags().BoolVar(&pendingAll, "all", false, "Also list mails that do not look like a request")
	rootCmd.AddCommand(pendingCmd)
}
