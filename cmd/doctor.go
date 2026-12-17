package cmd

import (
	"fmt"
	"os"
	"runtime"

	"github.com/aeon022/mailctl/internal/queue"

	"github.com/aeon022/mailctl/internal/config"
	"github.com/aeon022/mailctl/internal/mail"
	"github.com/aeon022/missionctl-core/doctor"
	"github.com/spf13/cobra"
)

var doctorCmd = &cobra.Command{
	Use:   "doctor",
	Short: "Check config, database, and mail client health",
	Run: func(cmd *cobra.Command, args []string) {
		checks := []doctor.Check{
			doctor.CheckSQLite("Database", config.DBPath(), "messages"),
			doctor.CheckDataDir("Data directory", config.DBPath(), config.Shared()),
		}
		if runtime.GOOS == "linux" {
			if dir, ok := mail.ThunderbirdProfileFound(); ok {
				checks = append(checks, doctor.Check{Label: "Thunderbird profile", OK: true, Detail: dir})
			} else {
				checks = append(checks, doctor.Check{Label: "Thunderbird profile", OK: false, Detail: "no default profile found under ~/.thunderbird"})
			}
		} else {
			checks = append(checks, doctor.CheckAppleApp("Mail.app", "Mail"))
		}
		checks = append(checks, queueCheck())
		if !doctor.PrintReport(checks) {
			os.Exit(1)
		}
	},
}

func init() {
	rootCmd.AddCommand(doctorCmd)
}

// queueCheck fails on missed scheduled mails, so missionctl doctor shows them too.
func queueCheck() doctor.Check {
	items, err := queue.List(config.QueueDir())
	if err != nil {
		return doctor.Check{Label: "Scheduled mails", OK: false, Detail: err.Error()}
	}
	missed := 0
	for _, it := range items {
		if it.Missed {
			missed++
		}
	}
	switch {
	case missed > 0:
		return doctor.Check{Label: "Scheduled mails", OK: false, Detail: fmt.Sprintf("%d missed — see mailctl queue (send <id> or cancel <id>)", missed)}
	case len(items) > 0:
		if _, err := os.Stat(queueAgentPath()); err != nil {
			return doctor.Check{Label: "Scheduled mails", OK: false, Detail: fmt.Sprintf("%d waiting but LaunchAgent not installed — mailctl queue --install", len(items))}
		}
		return doctor.Check{Label: "Scheduled mails", OK: true, Detail: fmt.Sprintf("%d waiting", len(items))}
	}
	return doctor.Check{Label: "Scheduled mails", OK: true, Detail: "none"}
}
