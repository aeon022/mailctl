//go:build darwin

package mail

import (
	"bytes"
	"database/sql"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/aeon022/mailctl/internal/models"
	"github.com/google/uuid"
	_ "modernc.org/sqlite"
)

// Search and thread lookups read a private copy of Mail.app's Envelope Index
// (read-only) instead of driving Mail.app through AppleScript — which was 6s to
// minutes per query and launches the Apple app. The copy (db + WAL) is taken per
// call so Mail.app's open file is never touched and the WAL is replayed in our
// copy. The index holds subject, sender and a short summary, not full bodies.
// ponytail: ~120 MB copy per call (~0.1s); cache by mtime if it ever matters.

// envelopeDir is a var so tests can point at a fixture.
var envelopeDir = func() string {
	m, _ := filepath.Glob(filepath.Join(os.Getenv("HOME"), "Library/Mail/V*/MailData"))
	if len(m) == 0 {
		return ""
	}
	return m[len(m)-1]
}

// openEnvelope opens a private copy of the index; done removes it.
func openEnvelope() (*sql.DB, func(), error) {
	src := envelopeDir()
	if src == "" {
		return nil, nil, fmt.Errorf("Mail envelope index not found (Full Disk Access for the terminal may be missing)")
	}
	tmp, err := os.MkdirTemp("", "mailctl-ei-")
	if err != nil {
		return nil, nil, err
	}
	for _, f := range []string{"Envelope Index", "Envelope Index-wal"} {
		if err := copyFile(filepath.Join(src, f), filepath.Join(tmp, f)); err != nil && f == "Envelope Index" {
			os.RemoveAll(tmp)
			return nil, nil, fmt.Errorf("copy envelope index: %w", err)
		}
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(tmp, "Envelope Index")+"?mode=ro")
	if err != nil {
		os.RemoveAll(tmp)
		return nil, nil, err
	}
	return db, func() { db.Close(); os.RemoveAll(tmp) }, nil
}

func queryEnvelope(where string, arg string, count int) ([]models.Message, error) {
	db, done, err := openEnvelope()
	if err != nil {
		return nil, err
	}
	defer done()

	args := make([]any, 0, 5)
	for range strings.Count(where, "?") {
		args = append(args, arg)
	}
	args = append(args, count)
	rows, err := db.Query(`
SELECT m.ROWID, s.subject, COALESCE(a.comment,''), COALESCE(a.address,''),
       m.date_received, m.read, mb.url, m.conversation_id, COALESCE(su.summary,'')
FROM messages m
JOIN subjects s ON s.ROWID = m.subject
JOIN mailboxes mb ON mb.ROWID = m.mailbox
LEFT JOIN addresses a ON a.ROWID = m.sender
LEFT JOIN summaries su ON su.ROWID = m.summary
WHERE m.deleted = 0 AND (`+where+`)
ORDER BY m.date_received DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []models.Message
	for rows.Next() {
		var (
			id, ts, conv   int64
			read           int
			subj, name, ad string
			mbURL, summary string
		)
		if err := rows.Scan(&id, &subj, &name, &ad, &ts, &read, &mbURL, &conv, &summary); err != nil {
			return nil, err
		}
		from := ad
		if name != "" {
			from = displayFrom(name, ad)
		}
		acct, box := splitMailboxURL(mbURL)
		out = append(out, models.Message{
			ID: fmt.Sprint(id), Subject: clean(subj), From: from, Date: time.Unix(ts, 0),
			Read: read == 1, Mailbox: box, Account: acct, Source: sourceName,
			ThreadID: fmt.Sprint(conv),
			Body:     clean(summary), // preview only, the index has no full bodies
		})
	}
	return out, rows.Err()
}

// splitMailboxURL turns "ews://UUID/Posteingang/Buchhaltung" into ("UUID-prefix", "Posteingang/Buchhaltung").
func splitMailboxURL(u string) (account, box string) {
	p, err := url.Parse(u)
	if err != nil {
		return "", u
	}
	b, _ := url.PathUnescape(strings.TrimPrefix(p.Path, "/"))
	return p.Scheme + ":" + p.Host[:min(8, len(p.Host))], b
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(to)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}

// inboxFromEnvelope reads the newest count inbox messages per account from the Envelope Index
// copy: ~1 s instead of 55-95 s of AppleScript, where Mail.app loads every message for every
// property (7 s per field per 50 Gmail messages, even with bulk `subject of messages 1 thru 50`).
// Inbox = a top-level INBOX/Posteingang/Inbox mailbox, as stored (IMAP, Exchange) or as a label
// (Gmail keeps messages in "Alle Nachrichten" and marks inbox membership in `labels`).
// names maps the account UUID in the mailbox URL to Mail's account name.
func inboxFromEnvelope(count int, names map[string]string) ([]models.Message, error) {
	db, done, err := openEnvelope()
	if err != nil {
		return nil, err
	}
	defer done()
	rows, err := db.Query(`
WITH inbox AS (SELECT ROWID, url FROM mailboxes
               WHERE url GLOB '*://*/INBOX' OR url GLOB '*://*/Posteingang' OR url GLOB '*://*/Inbox'),
hits AS (SELECT m.ROWID AS mid, ib.url AS url FROM messages m JOIN inbox ib ON ib.ROWID = m.mailbox
         UNION
         SELECT l.message_id, ib.url FROM labels l JOIN inbox ib ON ib.ROWID = l.mailbox_id),
ranked AS (SELECT h.mid, h.url, ROW_NUMBER() OVER (PARTITION BY h.url ORDER BY m.date_received DESC) AS rn
           FROM hits h JOIN messages m ON m.ROWID = h.mid WHERE m.deleted = 0)
SELECT COALESCE(g.message_id_header,''), COALESCE(m.subject_prefix,'') || s.subject,
       COALESCE(a.comment,''), COALESCE(a.address,''), m.date_received, m.read, r.url, m.conversation_id
FROM ranked r
JOIN messages m ON m.ROWID = r.mid
JOIN subjects s ON s.ROWID = m.subject
LEFT JOIN addresses a ON a.ROWID = m.sender
LEFT JOIN message_global_data g ON g.ROWID = m.global_message_id
WHERE r.rn <= ?
ORDER BY m.date_received DESC`, count)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []models.Message
	for rows.Next() {
		var (
			mid, subj, name, ad, mbURL string
			ts, conv                   int64
			read                       int
		)
		if err := rows.Scan(&mid, &subj, &name, &ad, &ts, &read, &mbURL, &conv); err != nil {
			return nil, err
		}
		u, err := url.Parse(mbURL)
		if err != nil || names[u.Host] == "" {
			return nil, fmt.Errorf("no Mail account for %s", mbURL) // fall back rather than store a wrong account
		}
		from := ad
		if name != "" {
			from = displayFrom(name, ad)
		}
		// Mail's `message id` (used to open/delete/mark in Mail.app) is the header without <>
		id := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(mid), "<"), ">")
		if id == "" {
			id = uuid.NewString()
		}
		out = append(out, models.Message{
			ID: id, Subject: strings.TrimSpace(clean(subj)), From: from, Date: time.Unix(ts, 0), Read: read == 1,
			Mailbox: "INBOX", Account: names[u.Host], Source: sourceName, ThreadID: fmt.Sprint(conv),
		})
	}
	return out, rows.Err()
}

// emlxBody finds Mail's file for message id below root (…/V10) — <id>.emlx, or <id>.partial.emlx when
// attachments were not downloaded — and returns its text. An .emlx is a byte count line followed by
// the RFC822 message.
// ponytail: walks the whole Mail folder (~1.5 s for 45k files); index by id if show gets hot.
func emlxBody(root, id string) (string, bool) {
	var found string
	filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if n := d.Name(); n == id+".emlx" || n == id+".partial.emlx" {
			found = path
			return filepath.SkipAll
		}
		return nil
	})
	if found == "" {
		return "", false
	}
	data, err := os.ReadFile(found)
	if err != nil {
		return "", false
	}
	nl := bytes.IndexByte(data, '\n')
	if nl < 0 {
		return "", false
	}
	raw := data[nl+1:]
	if n, err := strconv.Atoi(strings.TrimSpace(string(data[:nl]))); err == nil && n <= len(raw) {
		raw = raw[:n] // the trailing plist with Mail's flags is not part of the message
	}
	m, err := parseMboxMessage(raw, "", "", "")
	if err != nil || m.Body == "" {
		return "", false
	}
	return m.Body, true
}
