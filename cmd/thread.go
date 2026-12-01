package cmd

import (
	"context"
	"fmt"
	"os"

	"github.com/aeon022/mailctl/internal/config"
	"github.com/aeon022/mailctl/internal/mail"
	"github.com/aeon022/mailctl/internal/store"
	"github.com/spf13/cobra"
)

var threadCount int

var threadCmd = &cobra.Command{
	Use:     "thread <subject>",
	Short:   "Show all messages in a thread (matched by subject)",
	Example: `  mailctl thread "Re: Invoice #123"`,
	Args:    cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		subject := args[0]

		// Envelope Index copy first (all mailboxes, fast); the cache only knows inboxes.
		if msgs, err := mail.FetchThread(subject, threadCount); err == nil && len(msgs) > 0 {
			return printMessages(msgs)
		}

		s, err := store.New(config.DBPath(), config.Shared())
		if err == nil {
			defer s.Close()
			msgs, _ := s.ListMessages(context.Background(), store.Filter{
				Query: subject,
				Limit: threadCount,
			})
			if len(msgs) > 0 {
				return printMessages(msgs)
			}
		}

		// fall back to a live search in the platform mail client
		fmt.Fprintf(os.Stderr, "Not in cache — searching your mail client for %q...\n", subject)
		msgs, err := mail.FetchThread(subject, threadCount)
		if err != nil {
			return err
		}
		if len(msgs) == 0 && !isJSON() {
			fmt.Println("No messages found.")
			return nil
		}
		return printMessages(msgs)
	},
}

func init() {
	threadCmd.Flags().IntVar(&threadCount, "count", 50, "Max messages to show")
	rootCmd.AddCommand(threadCmd)
}
