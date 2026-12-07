package mail

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/aeon022/mailctl/internal/models"
)

// IgnoreFile holds one text per line; `pending` hides mails whose sender or
// subject contains one of them. Lines starting with # are comments.
var IgnoreFile = func() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "mailctl", "pending-ignore")
}

func ignored() []string {
	b, _ := os.ReadFile(IgnoreFile())
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.ToLower(strings.TrimSpace(l)); l != "" && !strings.HasPrefix(l, "#") {
			out = append(out, l)
		}
	}
	return out
}

// WithoutIgnored drops the messages the ignore file names.
func WithoutIgnored(msgs []models.Message) []models.Message {
	rules := ignored()
	out := []models.Message{}
next:
	for _, m := range msgs {
		hay := strings.ToLower(m.From + " " + m.Subject)
		for _, r := range rules {
			if strings.Contains(hay, r) {
				continue next
			}
		}
		out = append(out, m)
	}
	return out
}

// AddIgnore appends one rule.
func AddIgnore(rule string) error {
	rule = strings.TrimSpace(strings.ReplaceAll(rule, "\n", " "))
	for _, r := range ignored() {
		if r == strings.ToLower(rule) {
			return nil
		}
	}
	p := IgnoreFile()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString(rule + "\n")
	return err
}
