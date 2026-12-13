package cmd

import (
	"context"
	"fmt"
	"time"

	"github.com/aeon022/mailctl/internal/config"
	"github.com/aeon022/mailctl/internal/mail"
	"github.com/aeon022/mailctl/internal/store"
	"github.com/spf13/cobra"
)

var (
	searchCount              int
	searchLive               bool
	searchSince, searchUntil string
)

// parseDay reads YYYY-MM-DD as local midnight; "" is the zero time (no limit).
func parseDay(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	t, err := time.ParseInLocation("2006-01-02", s, time.Local)
	if err != nil {
		return t, fmt.Errorf("dates are YYYY-MM-DD, got %q", s)
	}
	return t, nil
}

var searchCmd = &cobra.Command{
	Use:   "search <query>",
	Short: "Search emails by subject, sender, or body",
	Example: `  mailctl search "invoice"
  mailctl search "13. März" --since 2026-11-01
  mailctl show 123456   # one message with its full text (ids: mailctl search --json)`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		query := args[0]
		since, err := parseDay(searchSince)
		if err != nil {
			return err
		}
		until, err := parseDay(searchUntil)
		if err != nil {
			return err
		}
		if !until.IsZero() {
			until = until.AddDate(0, 0, 1) // --until is inclusive
		}

		// All mailboxes via the fast Envelope Index copy; the cache only knows inboxes.
		msgs, err := mail.SearchMessages(query, searchCount, since, until)
		if searchLive || (err == nil && len(msgs) > 0) || !since.IsZero() || !until.IsZero() {
			if err != nil {
				return err
			}
			return printMessages(msgs)
		}

		s, err := store.New(config.DBPath(), config.Shared())
		if err != nil {
			return err
		}
		defer s.Close()
		msgs, err = s.ListMessages(context.Background(), store.Filter{
			Query: query,
			Limit: searchCount,
		})
		if err != nil {
			return err
		}
		if len(msgs) == 0 && !isJSON() {
			fmt.Printf("No results for %q — try --live for a fresh search\n", query)
			return nil
		}
		return printMessages(msgs)
	},
}

func init() {
	searchCmd.Flags().IntVar(&searchCount, "count", 20, "Max results")
	searchCmd.Flags().BoolVar(&searchLive, "live", false, "Deprecated: search always covers all mailboxes now; --live only skips the cache fallback")
	searchCmd.Flags().StringVar(&searchSince, "since", "", "Only mail received on or after this day (YYYY-MM-DD)")
	searchCmd.Flags().StringVar(&searchUntil, "until", "", "Only mail received on or before this day (YYYY-MM-DD)")
	rootCmd.AddCommand(searchCmd, showCmd)
}

var showCmd = &cobra.Command{
	Use:     "show <id>",
	Short:   "Show one message with its full text (id from search/inbox --json)",
	Example: `  mailctl show 123456`,
	Args:    cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		m, err := mail.ShowMessage(args[0])
		if err != nil {
			return err
		}
		if isJSON() {
			outputJSON(m)
			return nil
		}
		fmt.Printf("From:    %s\nSubject: %s\nDate:    %s\nMailbox: %s\n\n%s\n", m.From, m.Subject, m.Date.Format("Mon Jan 02 2006 15:04"), m.Mailbox, m.Body)
		return nil
	},
}
