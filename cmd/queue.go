package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aeon022/mailctl/internal/actlog"
	"github.com/aeon022/mailctl/internal/config"
	"github.com/aeon022/mailctl/internal/queue"
	"github.com/spf13/cobra"
)

const queueAgentLabel = "sh.missionctl.mailctl-queue"

var queueInstall bool

var queueCmd = &cobra.Command{
	Use:   "queue",
	Short: "Mails scheduled with send --at: list, cancel, send now",
	Long: `Lists mails scheduled with "mailctl send --at". A LaunchAgent sends them
when due (install it once with --install). If the Mac was asleep or off and a
mail is more than 10 minutes late, it is not sent on its own: it is marked
MISSED and waits for "mailctl queue send <id>" or "mailctl queue cancel <id>".`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		if queueInstall {
			return installQueueAgent()
		}
		items, err := queue.List(config.QueueDir())
		if err != nil {
			return err
		}
		if isJSON() {
			if items == nil {
				items = []queue.Item{}
			}
			outputJSON(items)
			return nil
		}
		if len(items) == 0 {
			fmt.Println("No scheduled mails.")
			return nil
		}
		for _, it := range items {
			state := ""
			if it.Missed {
				state = "  MISSED"
			}
			if it.Err != "" {
				state += "  (" + it.Err + ")"
			}
			fmt.Printf("%s  %s  %q → %s%s\n", it.ID, it.At.Format("Mon 02.01. 15:04"), it.Draft.Subject, strings.Join(it.Draft.To, ", "), state)
		}
		fmt.Println(queueAgentHint())
		return nil
	},
}

var queueCancelCmd = &cobra.Command{
	Use:   "cancel <id>",
	Short: "Remove a scheduled mail without sending it",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := queue.Cancel(config.QueueDir(), args[0]); err != nil {
			return err
		}
		fmt.Println("Cancelled:", args[0])
		return nil
	},
}

var queueSendCmd = &cobra.Command{
	Use:   "send <id>",
	Short: "Send a scheduled (e.g. missed) mail right now",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		it, err := queue.SendNow(config.QueueDir(), args[0], sendMail)
		if queue.Busy(err) {
			return fmt.Errorf("the queue is being processed right now, try again in a minute")
		}
		if err != nil {
			return fmt.Errorf("send: %w", err)
		}
		actlog.Sent(it.Draft.Subject)
		fmt.Printf("Sent: %q → %v\n", it.Draft.Subject, it.Draft.To)
		return nil
	},
}

// queueRunCmd is what the LaunchAgent calls every minute.
var queueRunCmd = &cobra.Command{
	Use:    "run",
	Short:  "Send due mails (called by the LaunchAgent)",
	Hidden: true,
	Args:   cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		sent, missed, err := queue.Run(config.QueueDir(), time.Now(), sendMail)
		if queue.Busy(err) {
			return nil
		}
		stamp := time.Now().Format("2006-01-02 15:04:05")
		for _, it := range sent {
			actlog.Sent(it.Draft.Subject)
			fmt.Printf("%s sent %s %q → %s\n", stamp, it.ID, it.Draft.Subject, strings.Join(it.Draft.To, ", "))
		}
		for _, it := range missed {
			fmt.Printf("%s MISSED %s %q (due %s)\n", stamp, it.ID, it.Draft.Subject, it.At.Format("02.01. 15:04"))
		}
		return err
	},
}

func queueAgentPath() string {
	return filepath.Join(os.Getenv("HOME"), "Library", "LaunchAgents", queueAgentLabel+".plist")
}

// queueAgentHint is printed after scheduling: without the agent nothing is sent.
func queueAgentHint() string {
	if _, err := os.Stat(queueAgentPath()); err == nil {
		return "Sent automatically when due (Mac must be awake). Late by more than 10 min → marked MISSED, not sent."
	}
	return "WARNING: the queue LaunchAgent is not installed, nothing will be sent. Run: mailctl queue --install"
}

func queuePlist(self, logDir string) string {
	esc := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>%s</string>
<key>ProgramArguments</key><array><string>%s</string><string>queue</string><string>run</string></array>
<key>StartInterval</key><integer>60</integer>
<key>RunAtLoad</key><true/>
<key>StandardOutPath</key><string>%s/mail-queue.log</string>
<key>StandardErrorPath</key><string>%s/mail-queue.log</string>
</dict></plist>
`, queueAgentLabel, esc(self), esc(logDir), esc(logDir))
}

func installQueueAgent() error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	logDir := filepath.Join(os.Getenv("HOME"), "Library", "Logs", "missionctl")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(queueAgentPath(), []byte(queuePlist(self, logDir)), 0o644); err != nil {
		return err
	}
	fmt.Println("LaunchAgent written:", queueAgentPath())
	fmt.Printf("To activate:  launchctl bootout gui/%d %s 2>/dev/null; launchctl bootstrap gui/%d %s\n", os.Getuid(), queueAgentPath(), os.Getuid(), queueAgentPath())
	return nil
}

func init() {
	queueCmd.Flags().BoolVar(&queueInstall, "install", false, "write the LaunchAgent that sends due mails every minute")
	queueCmd.AddCommand(queueCancelCmd, queueSendCmd, queueRunCmd)
	rootCmd.AddCommand(queueCmd)
}
