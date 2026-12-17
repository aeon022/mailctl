package cmd

import (
	"fmt"
	"time"

	"github.com/aeon022/mailctl/internal/actlog"
	"github.com/aeon022/mailctl/internal/config"
	"github.com/aeon022/mailctl/internal/queue"

	"github.com/aeon022/mailctl/internal/mail"
	"github.com/aeon022/mailctl/internal/markdown"
	"github.com/spf13/cobra"
)

// sendMail is a variable so tests never reach a mail client or SMTP server.
var sendMail = mail.Send

var sendCmd = &cobra.Command{
	Use:   "send <draft.md>",
	Short: "Send an email from a Markdown file",
	Example: `  mailctl send email.md
  mailctl send email.md --at 17:05
  mailctl send email.md --at "2026-12-18 08:30"`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		draft, err := markdown.ParseFile(args[0])
		if err != nil {
			return err
		}
		if sendAt != "" {
			at, err := queue.ParseAt(sendAt, time.Now())
			if err != nil {
				return err
			}
			it, err := queue.Add(config.QueueDir(), draft, at)
			if err != nil {
				return err
			}
			if isJSON() {
				outputJSON(map[string]any{"status": "scheduled", "id": it.ID, "at": at, "to": draft.To, "subject": draft.Subject})
				return nil
			}
			fmt.Printf("Scheduled: %q → %v at %s (id %s)\n", draft.Subject, draft.To, at.Format("Mon 02.01. 15:04"), it.ID)
			fmt.Println(queueAgentHint())
			return nil
		}
		if err := sendMail(draft); err != nil {
			return fmt.Errorf("send: %w", err)
		}
		actlog.Sent(draft.Subject)
		if isJSON() {
			outputJSON(map[string]any{
				"status":  "sent",
				"to":      draft.To,
				"subject": draft.Subject,
			})
			return nil
		}
		fmt.Printf("Sent: %q → %v\n", draft.Subject, draft.To)
		return nil
	},
}

var sendAt string

func init() {
	sendCmd.Flags().StringVar(&sendAt, "at", "", `send later: "17:05" (today), "2026-12-18 08:30" or RFC 3339`)
	rootCmd.AddCommand(sendCmd)
}
