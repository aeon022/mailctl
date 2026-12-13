//go:build linux

package mail

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/aeon022/mailctl/internal/keyring"
	"github.com/aeon022/mailctl/internal/models"
)

const sourceName = "thunderbird"

var errNotSupportedOnLinux = fmt.Errorf(
	"not supported on Linux — mailctl reads Thunderbird's mailbox files directly and won't write back into a file Thunderbird may have open")

func inboxPath(acc tbAccount) string {
	return filepath.Join(acc.Directory, "INBOX")
}

// FetchInbox returns recent message headers+bodies from every IMAP
// account's inbox in the default Thunderbird profile. Unlike apple.go,
// body is included here directly: parsing an mbox file is a cheap local
// read, not a round trip through AppleScript, so there's no reason to
// defer it to FetchMessageBody the way the Apple backend does.
// count is a hard cap on what's retained per account while streaming (see
// mboxWindow) — mailctl#1: parsing a whole multi-GB inbox before truncating
// to count OOM'd. That bounds each account to its newest count messages by
// file order rather than every message ever received; a single account can
// never contribute more than count to the final top-count-by-date result
// below, so this is safe for the merge, not just an approximation of it.
func FetchInbox(count int, unreadOnly bool) ([]models.Message, error) {
	accounts, err := thunderbirdAccounts()
	if err != nil {
		return nil, err
	}
	var all []models.Message
	for _, acc := range accounts {
		window, err := mboxWindow(inboxPath(acc), acc.Email, "INBOX", sourceName, count, func(m models.Message) bool {
			return !unreadOnly || !m.Read
		})
		if err != nil {
			continue // no INBOX file yet for this account — skip, not fatal
		}
		all = append(all, window...)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Date.After(all[j].Date) })
	if len(all) > count {
		all = all[:count]
	}
	return all, nil
}

// FetchMessageBody re-scans the owning account's inbox for a message
// matching subject+from. account narrows the scan when known; empty
// scans every account.
func FetchMessageBody(account, subject, from string) (string, error) {
	accounts, err := thunderbirdAccounts()
	if err != nil {
		return "", err
	}
	for _, acc := range accounts {
		if account != "" && acc.Email != account {
			continue
		}
		var body string
		found := false
		streamMboxMessages(inboxPath(acc), acc.Email, "INBOX", sourceName, func(m models.Message) bool {
			if m.Subject == subject && strings.Contains(m.From, from) {
				body, found = m.Body, true
				return false // stop — no need to parse the rest of this mailbox
			}
			return true
		})
		if found {
			return body, nil
		}
	}
	return "", fmt.Errorf("message not found: subject=%q from=%q", subject, from)
}

// FetchUnsubscribeHeaders returns the List-Unsubscribe / List-Unsubscribe-Post
// header values of the message matching subject+from (same lookup as
// FetchMessageBody) — read straight from the mbox headers.
func FetchUnsubscribeHeaders(account, subject, from string) (listUnsub, post string, err error) {
	accounts, err := thunderbirdAccounts()
	if err != nil {
		return "", "", err
	}
	for _, acc := range accounts {
		if account != "" && acc.Email != account {
			continue
		}
		found := false
		streamMboxMessages(inboxPath(acc), acc.Email, "INBOX", sourceName, func(m models.Message) bool {
			if m.Subject == subject && strings.Contains(m.From, from) {
				listUnsub, post, found = m.ListUnsubscribe, m.ListUnsubscribePost, true
				return false
			}
			return true
		})
		if found {
			return listUnsub, post, nil
		}
	}
	return "", "", fmt.Errorf("message not found: subject=%q from=%q", subject, from)
}

// SearchMessages scans every account's inbox for a subject match, mirroring
// apple.go's subject-only live search.
func SearchMessages(query string, count int, since, until time.Time) ([]models.Message, error) {
	accounts, err := thunderbirdAccounts()
	if err != nil {
		return nil, err
	}
	var out []models.Message
	q := strings.ToLower(query)
	for _, acc := range accounts {
		if len(out) >= count {
			break
		}
		streamMboxMessages(inboxPath(acc), acc.Email, "INBOX", sourceName, func(m models.Message) bool {
			if strings.Contains(strings.ToLower(m.Subject), q) &&
				(since.IsZero() || !m.Date.Before(since)) && (until.IsZero() || m.Date.Before(until)) {
				out = append(out, m)
			}
			return len(out) < count // stop this mailbox once we have enough
		})
	}
	return out, nil
}

// FetchThread is the same subject-contains scan as SearchMessages — the
// Apple backend's two AppleScript blocks for this are likewise near-
// identical, just named for two different call sites.
func FetchThread(subject string, count int) ([]models.Message, error) {
	return SearchMessages(subject, count, time.Time{}, time.Time{})
}

// ListAccounts returns every IMAP account's email address.
func ListAccounts() ([]string, error) {
	accounts, err := thunderbirdAccounts()
	if err != nil {
		return nil, err
	}
	out := make([]string, len(accounts))
	for i, a := range accounts {
		out[i] = a.Email
	}
	return out, nil
}

func pickSendingAccount(accounts []tbAccount, wantEmail string) (tbAccount, error) {
	if wantEmail == "" {
		if len(accounts) == 1 {
			return accounts[0], nil
		}
		return tbAccount{}, fmt.Errorf("multiple Thunderbird accounts found — specify an account in the draft's `account` field")
	}
	for _, a := range accounts {
		if a.Email == wantEmail {
			return a, nil
		}
	}
	return tbAccount{}, fmt.Errorf("no Thunderbird account found for %q", wantEmail)
}

// Send delivers d via the sending account's own SMTP server, authenticated
// with a password from the OS keyring.
func Send(d *models.Draft) error {
	if len(d.Attachments) > 0 {
		return fmt.Errorf("attachments are not supported when sending via the Linux/Thunderbird backend yet")
	}
	accounts, err := thunderbirdAccounts()
	if err != nil {
		return err
	}
	acc, err := pickSendingAccount(accounts, d.Account)
	if err != nil {
		return err
	}
	if acc.SMTPHost == "" {
		return fmt.Errorf("no SMTP server configured for %s in Thunderbird", acc.Email)
	}
	password, err := keyring.GetPassword(acc.Email)
	if err != nil {
		return fmt.Errorf("no password stored for %s — run: mailctl account set-password %s", acc.Email, acc.Email)
	}
	msg := buildMIMEMessage(d, acc.Email)
	// Two things that aren't obvious from the call: the envelope recipient
	// list — not the Cc:/Bcc: headers — is what actually decides who
	// receives the mail, so CC and BCC have to be in it; and the SMTP login
	// is SMTPUsername, which Thunderbird stores separately from the IMAP
	// one (buildTBAccounts falls back to the IMAP one when it's absent).
	return sendViaSMTP(acc.SMTPHost, acc.SMTPPort, acc.SMTPUsername, password, acc.Email, envelopeRecipients(d), msg)
}

// SaveDraft is not supported on Linux — see the plan's Global Constraints:
// writing into Thunderbird's Drafts mbox carries the same live-file
// corruption risk as MarkUnreadInMail/DeleteInMail.
func SaveDraft(d *models.Draft) error { return errNotSupportedOnLinux }

func MarkUnreadInMail(messageID string) error { return errNotSupportedOnLinux }
func DeleteInMail(messageID string) error     { return errNotSupportedOnLinux }
func OpenInMail(messageID string) error       { return errNotSupportedOnLinux }

// ShowMessage is Apple Mail only: Thunderbird message ids are not stable across reads.
func ShowMessage(id string) (models.Message, error) { return models.Message{}, errNotSupportedOnLinux }

// AwaitingReply needs Apple Mail's envelope index; not available here.
func AwaitingReply(_, _ time.Duration, _ string, _ bool, _ time.Time) ([]models.Message, error) {
	return nil, fmt.Errorf("pending is only supported with Apple Mail")
}

func fetchSyncInbox(count int) ([]models.Message, error) { return FetchInbox(count, false) }
