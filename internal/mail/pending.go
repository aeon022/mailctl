//go:build darwin

package mail

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/aeon022/mailctl/internal/models"
	"golang.org/x/text/unicode/norm"
)

var (
	sentBox    = regexp.MustCompile(`(?i)(^|/)(sent( messages| items)?|gesendet(e elemente)?)$`)
	inBox      = regexp.MustCompile(`(?i)^(inbox|posteingang)($|/)`)
	ignoredBox = regexp.MustCompile(`(?i)(drafts|entw|trash|papierkorb|gel.*schte|spam|junk)`)
	robot      = regexp.MustCompile(`(?i)(no[-_.]?reply|do[-_.]?not[-_.]?reply|newsletter|notification|mailer-daemon|postmaster|bounce|(versand|bestell|order|shipment)[-_.]?(bestaetigung|confirm|update)|auto[-_.]?confirm|antworten sie nicht|nicht antworten|do not reply|@([\w-]+\.)*(paypal|amazon)\.)`)
	// looks like somebody expects an answer
	asks = regexp.MustCompile(`(?i)\?|anfrag|anfragen|raummiete|\bmiet|reservier|termin|r(ü|ue)ckmeld|bitte um|\bk(ö|oe)nn(t|ten|en) (ihr|sie|du|wir)|w(ä|ae)re .*m(ö|oe)glich|booking|bewerb|angebot|einladung`)
)

// AwaitingReply lists conversations whose newest message came from someone
// else, sits in an inbox folder and is older than minAge (but not older than
// maxAge). Newsletters (List-Unsubscribe) and robot senders are skipped.
// Unless all is set, only mails that read like a question or request count.
// ponytail: keyword heuristic on subject + preview; an answer given by phone or in a new thread still counts as open.
func AwaitingReply(minAge, maxAge time.Duration, folder string, all bool, now time.Time) ([]models.Message, error) {
	db, done, err := openEnvelope()
	if err != nil {
		return nil, err
	}
	defer done()
	rows, err := db.Query(`
SELECT m.ROWID, s.subject, COALESCE(a.comment,''), COALESCE(a.address,''),
       m.date_received, m.read, mb.url, m.conversation_id, COALESCE(m.unsubscribe_type,0), COALESCE(su.summary,'')
FROM messages m
JOIN subjects s ON s.ROWID = m.subject
JOIN mailboxes mb ON mb.ROWID = m.mailbox
LEFT JOIN addresses a ON a.ROWID = m.sender
LEFT JOIN summaries su ON su.ROWID = m.summary
WHERE m.deleted = 0 AND m.date_received >= ?
ORDER BY m.date_received DESC`, now.Add(-maxAge).Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type row struct {
		msg  models.Message
		addr string
		list bool
		asks bool
	}
	var rowsIn []row
	own := map[string]bool{}
	for rows.Next() {
		var (
			id, ts, conv, unsub int64
			read                int
			subj, name, ad, url string
			summary             string
		)
		if err := rows.Scan(&id, &subj, &name, &ad, &ts, &read, &url, &conv, &unsub, &summary); err != nil {
			return nil, err
		}
		acct, box := splitMailboxURL(url)
		box = norm.NFC.String(box) // Mail stores "ü" decomposed
		if ignoredBox.MatchString(box) {
			continue
		}
		ad = strings.ToLower(ad)
		if sentBox.MatchString(box) {
			own[ad] = true
		}
		from := ad
		if name != "" {
			from = displayFrom(name, ad)
		}
		rowsIn = append(rowsIn, row{models.Message{
			ID: fmt.Sprint(id), Subject: clean(subj), From: from, Date: time.Unix(ts, 0), Read: read == 1,
			Mailbox: box, Account: acct, Source: sourceName, ThreadID: fmt.Sprint(conv), Body: clean(summary),
		}, ad, unsub != 0, asks.MatchString(subj + " " + summary)})
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	seen := map[string]bool{}
	var out []models.Message
	for _, r := range rowsIn { // newest first: the first row of a conversation decides
		if seen[r.msg.ThreadID] {
			continue
		}
		seen[r.msg.ThreadID] = true
		if own[r.addr] || r.list || robot.MatchString(r.msg.From) || (!all && !r.asks) || !inBox.MatchString(r.msg.Mailbox) ||
			now.Sub(r.msg.Date) < minAge {
			continue
		}
		if folder != "" && !strings.Contains(strings.ToLower(r.msg.Mailbox), strings.ToLower(norm.NFC.String(folder))) {
			continue
		}
		out = append(out, r.msg)
	}
	return out, nil
}
