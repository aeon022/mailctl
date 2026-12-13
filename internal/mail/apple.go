//go:build darwin

package mail

import (
	"fmt"
	"github.com/aeon022/mailctl/internal/unsub"
	"github.com/aeon022/missionctl-core/applescript"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/aeon022/mailctl/internal/models"
	"github.com/google/uuid"
)

const sourceName = "apple"

// Send sends an email via Apple Mail.
func Send(d *models.Draft) error {
	script := buildOutgoingScript(d, false)
	_, err := applescript.Run(script)
	return err
}

// SaveDraft saves an email to the Drafts folder via Apple Mail.
func SaveDraft(d *models.Draft) error {
	script := buildOutgoingScript(d, true)
	_, err := applescript.Run(script)
	return err
}

func buildOutgoingScript(d *models.Draft, draftOnly bool) string {
	toList := formatAddressList(d.To)
	ccList := formatAddressList(d.CC)
	bccList := formatAddressList(d.BCC)

	accountLine := ""
	if d.Account != "" {
		accountLine = fmt.Sprintf(`set sender of msg to "%s"`, applescript.EscapeLine(d.Account))
	}

	attachLines := ""
	for _, a := range d.Attachments {
		attachLines += fmt.Sprintf(`
		make new attachment with properties {file name:(POSIX file "%s")} at after the last paragraph of content of msg`, applescript.EscapeLine(a))
	}

	action := `send msg`
	if draftOnly {
		action = `save msg`
	}

	return fmt.Sprintf(`
tell application "Mail"
	set msg to make new outgoing message with properties {subject:"%s", content:"%s", visible:false}
	tell msg
		%s
		%s
		%s
		%s
		%s
	end tell
	%s
end tell
`,
		applescript.EscapeLine(d.Subject),
		applescript.EscapeLine(d.Body),
		accountLine,
		toList,
		ccList,
		bccList,
		attachLines,
		action,
	)
}

func formatAddressList(addrs []string) string {
	var lines []string
	for _, a := range addrs {
		lines = append(lines, fmt.Sprintf(`make new to recipient with properties {address:"%s"}`, applescript.EscapeLine(a)))
	}
	return strings.Join(lines, "\n\t\t")
}

// appleMsgFields is the AppleScript snippet that formats one message's
// header fields — the ID/SUBJECT/FROM/DATE/READ block parseMessages splits
// on — appending each to the `output` accumulator. Assumes an AppleScript
// variable `m` is bound to the current message. Shared by every builder
// that dumps message headers (FetchInbox, SearchMessages, FetchThread),
// which previously copy-pasted this ~15-line block with drift risk.
var appleMsgFields = `
					set mSubject to subject of m
					set mFrom to sender of m
					set mDate to date received of m
					set mRead to read status of m
					set mID to message id of m
					set readStr to "0"
					if mRead then set readStr to "1"
					set yr to year of mDate as string
					set mo to text -2 thru -1 of ("0" & ((month of mDate as integer) as string))
					set dy to text -2 thru -1 of ("0" & (day of mDate as string))
					set hr to text -2 thru -1 of ("0" & (hours of mDate as string))
					set mn to text -2 thru -1 of ("0" & (minutes of mDate as string))
					set sc to text -2 thru -1 of ("0" & (seconds of mDate as string))
					set mDateStr to yr & "-" & mo & "-" & dy & "T" & hr & ":" & mn & ":" & sc
					set output to output & "` + fieldMark + `ID:" & mID & linefeed
					set output to output & "` + fieldMark + `SUBJECT:" & mSubject & linefeed
					set output to output & "` + fieldMark + `FROM:" & mFrom & linefeed
					set output to output & "` + fieldMark + `DATE:" & mDateStr & linefeed
					set output to output & "` + fieldMark + `READ:" & readStr & linefeed
`

// appleMsgTail closes out the record with the BODY placeholder (fetched
// separately, on demand, via FetchMessageBody) and the "---MSG---"
// delimiter parseMessages splits on.
// msgSep and fieldMark are unguessable, so a subject cannot start a record or
// a field of its own.
var fieldMark = "@@" + uuid.NewString() + "@@"

var msgSep = "---MSG-" + uuid.NewString() + "---"

var appleMsgTail = `					set output to output & "` + fieldMark + `BODY:" & linefeed
					set output to output & "` + msgSep + `" & linefeed
`

// appleMsgDump is the header-only record (no ACCOUNT line), for call sites
// whose results already span multiple accounts merged into one list, e.g.
// SearchMessages.
var appleMsgDump = appleMsgFields + appleMsgTail

// appleMsgDumpWithAccount adds the ACCOUNT field, for call sites iterating
// per-account with an account variable "a" in scope.
var appleMsgDumpWithAccount = appleMsgFields + `					set output to output & "` + fieldMark + `ACCOUNT:" & (name of a) & linefeed
` + appleMsgTail

// FetchInbox returns recent message headers from all accounts' inboxes.
// Body is NOT fetched here — use FetchMessageBody for on-demand loading.
//
// Unfiltered fetches (the common case — sync_inbox always calls this with
// unreadOnly=false) use bounded index access (`message i of mbox`) instead
// of `messages of mbox`, which materializes every message in the mailbox as
// a list before the script ever slices it down to `count`. That's cheap for
// a small inbox but became the dominant cost once real accounts here had
// thousands of messages (Gmail 7652, one Exchange account 7917) —
// AppleScript was building 7000+-element lists just to read the first 150.
// `whose read status is false` still needs the full-list form since there's
// no bounded-range equivalent for an arbitrary filter; that path stays
// slow, but nothing in this codebase calls it with a large default count.
func FetchInbox(count int, unreadOnly bool) ([]models.Message, error) {
	selection := `
				set msgCount to count of messages of mbox
				if msgCount > %d then set msgCount to %d
				repeat with i from 1 to msgCount
					set m to message i of mbox
`
	if unreadOnly {
		selection = `
				set msgs to (messages of mbox whose read status is false)
				set msgCount to count of msgs
				if msgCount > %d then set msgCount to %d
				repeat with i from 1 to msgCount
					set m to item i of msgs
`
	}
	script := fmt.Sprintf(`
tell application "Mail"
	set output to ""
	-- inbox names vary by account type: "INBOX" for IMAP, "Posteingang" for Exchange
	set inboxNames to {"INBOX", "Posteingang", "Inbox"}
	repeat with a in accounts
		set mbox to missing value
		try
			repeat with mb in mailboxes of a
				if (name of mb) is in inboxNames then
					set mbox to mb
					exit repeat
				end if
			end repeat
		end try
		if mbox is missing value then
			-- skip accounts where no inbox-named mailbox was found
		else
			try`+selection+`%s				end repeat
			end try
		end if
	end repeat
	return output
end tell
`, count, count, appleMsgDumpWithAccount)
	out, err := applescript.Run(script)
	if err != nil {
		return nil, err
	}
	return parseMessages(out, "INBOX"), nil
}

// FetchMessageBody fetches the full body of a single message by subject+sender.
// account, if known (the caller already has it from the synced message list),
// narrows the first-pass search to that one account's inbox instead of looping
// through every account — the previous version always scanned accounts in
// Mail.app's iteration order regardless of which one the message actually
// belonged to, which meant every open paid for N-1 wasted account scans
// whenever the matching account wasn't first. Falls back to the old
// every-account, every-mailbox scan if account is empty or the message isn't
// found there (e.g. it moved to Sent/Archive/Trash since last sync).
func FetchMessageBody(account, subject, from string) (string, error) {
	return fetchMessageProperty(account, subject, from, "content of m")
}

// FetchUnsubscribeHeaders returns the List-Unsubscribe / List-Unsubscribe-Post
// header values of the message matching subject+from, read from Mail.app's
// "all headers" of the message (same lookup as FetchMessageBody).
func FetchUnsubscribeHeaders(account, subject, from string) (listUnsub, post string, err error) {
	raw, err := fetchMessageProperty(account, subject, from, "all headers of m")
	if err != nil {
		return "", "", err
	}
	if raw == "" {
		return "", "", fmt.Errorf("message not found: subject=%q from=%q", subject, from)
	}
	listUnsub, post = unsub.ParseRawHeaders(raw)
	return listUnsub, post, nil
}

// fetchMessageProperty finds one message by subject+sender (its account's
// inbox first, then every mailbox) and returns the AppleScript expression
// expr evaluated on it, e.g. "content of m".
func fetchMessageProperty(account, subject, from, expr string) (string, error) {
	// match on the address only: Mail's sender quotes some names ("Almer, Gunter" <…>) and the
	// cached From may or may not (Envelope Index sync stores them unquoted)
	if i := strings.LastIndex(from, "<"); i >= 0 && strings.HasSuffix(from, ">") {
		from = from[i+1 : len(from)-1]
	}
	accountBlock := ""
	if account != "" {
		accountBlock = fmt.Sprintf(`
	try
		set targetAccount to account "%s"
		repeat with mb in mailboxes of targetAccount
			if (name of mb) is in inboxNames then
				try
					set msgs to (messages of mb whose subject is "%s")
					repeat with m in msgs
						try
							if sender of m contains "%s" then
								return content of m
							end if
						end try
					end repeat
				end try
				exit repeat
			end if
		end repeat
	end try
`, applescript.EscapeLine(account), applescript.EscapeLine(subject), applescript.EscapeLine(from))
	}
	script := fmt.Sprintf(`
tell application "Mail"
	set inboxNames to {"INBOX", "Posteingang", "Inbox"}
%s
	-- check inbox of each account first (fastest path)
	repeat with a in accounts
		try
			repeat with mb in mailboxes of a
				if (name of mb) is in inboxNames then
					try
						set msgs to (messages of mb whose subject is "%s")
						repeat with m in msgs
							try
								if sender of m contains "%s" then
									return content of m
								end if
							end try
						end repeat
					end try
					exit repeat
				end if
			end repeat
		end try
	end repeat
	-- fall back to all mailboxes (sent, archive, etc.)
	repeat with a in accounts
		repeat with mbox in mailboxes of a
			try
				set msgs to (messages of mbox whose subject is "%s")
				repeat with m in msgs
					try
						if sender of m contains "%s" then
							return content of m
						end if
					end try
				end repeat
			end try
		end repeat
	end repeat
	return ""
end tell
`, accountBlock, applescript.EscapeLine(subject), applescript.EscapeLine(from), applescript.EscapeLine(subject), applescript.EscapeLine(from))
	script = strings.ReplaceAll(script, "return content of m", "return "+expr)
	return applescript.Run(script)
}

// SearchMessages matches query against subject, sender and summary in a
// read-only copy of Mail's Envelope Index (see envelope.go) — no AppleScript.
func SearchMessages(query string, count int, since, until time.Time) ([]models.Message, error) {
	return queryEnvelope("(s.subject LIKE '%'||?||'%' OR a.address LIKE '%'||?||'%' OR a.comment LIKE '%'||?||'%' OR su.summary LIKE '%'||?||'%')"+dateClause(since, until), query, count)
}

// dateClause limits m.date_received to [since, until); zero times are open ends. The values are
// integers, so formatting them into the SQL is safe.
func dateClause(since, until time.Time) string {
	c := ""
	if !since.IsZero() {
		c += fmt.Sprintf(" AND m.date_received >= %d", since.Unix())
	}
	if !until.IsZero() {
		c += fmt.Sprintf(" AND m.date_received < %d", until.Unix())
	}
	return c
}

// ShowMessage returns one message by its id (as search/inbox --json print it) with the full text:
// read from Mail's local .emlx file, or asked from Mail.app when the body was never downloaded
// (e.g. Exchange without offline copies).
func ShowMessage(id string) (models.Message, error) {
	if _, err := strconv.ParseInt(id, 10, 64); err != nil {
		return models.Message{}, fmt.Errorf("message id must be a number (see mailctl search --json)")
	}
	msgs, err := queryEnvelope("m.ROWID = ?", id, 1)
	if err != nil {
		return models.Message{}, err
	}
	if len(msgs) == 0 {
		return models.Message{}, fmt.Errorf("no message with id %s", id)
	}
	m := msgs[0]
	if dir := envelopeDir(); dir != "" {
		if body, ok := emlxBody(filepath.Dir(dir), id); ok {
			m.Body = body
			return m, nil
		}
	}
	if body, err := FetchMessageBody("", m.Subject, m.From); err == nil && strings.TrimSpace(body) != "" {
		m.Body = clean(strings.TrimSpace(body))
	}
	return m, nil
}

// FetchThread returns all messages whose subject contains subject (simple thread simulation), from the Envelope Index copy.
func FetchThread(subject string, count int) ([]models.Message, error) {
	return queryEnvelope("s.subject LIKE '%'||?||'%'", subject, count)
}

// ListAccounts returns all Apple Mail account names.
func ListAccounts() ([]string, error) {
	script := `
tell application "Mail"
	set output to ""
	repeat with a in accounts
		set output to output & (name of a) & linefeed
	end repeat
	return output
end tell`
	out, err := applescript.Run(script)
	if err != nil {
		return nil, err
	}
	var accounts []string
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			accounts = append(accounts, line)
		}
	}
	return accounts, nil
}

// MarkUnreadInMail sets the read status of a message to unread in Apple Mail.
func MarkUnreadInMail(messageID string) error {
	script := fmt.Sprintf(`
tell application "Mail"
	repeat with a in accounts
		repeat with mbox in mailboxes of a
			try
				set found to (messages of mbox whose message id is %q)
				if (count of found) > 0 then
					set read status of item 1 of found to false
					return
				end if
			end try
		end repeat
	end repeat
end tell`, messageID)
	_, err := applescript.Run(script)
	return err
}

// DeleteInMail moves a message to Trash in Apple Mail. Returns an error if
// no message with this id was found in any mailbox — the previous version
// had no way to signal that: the per-mailbox `try` only guarded against a
// single mailbox erroring on the whose-search, and if the id matched
// nothing anywhere the script just finished normally, reporting success
// while deleting nothing. Callers then removed the local cache row
// regardless, orphaning the real message in Apple Mail, untracked. Same bug
// class fixed in calctl's DeleteEvent on 2026-08-01.
func DeleteInMail(messageID string) error {
	script := fmt.Sprintf(`
set wasDeleted to false
tell application "Mail"
	repeat with a in accounts
		repeat with mbox in mailboxes of a
			try
				set found to (messages of mbox whose message id is %q)
				if (count of found) > 0 then
					delete item 1 of found
					set wasDeleted to true
					exit repeat
				end if
			end try
		end repeat
		if wasDeleted then exit repeat
	end repeat
end tell
return wasDeleted as string`, messageID)
	out, err := applescript.Run(script)
	if err != nil {
		return err
	}
	if strings.TrimSpace(out) != "true" {
		return fmt.Errorf("no message found with id %q in any mailbox", messageID)
	}
	return nil
}

// OpenInMail activates Apple Mail and opens the message with the given message-id.
func OpenInMail(messageID string) error {
	script := fmt.Sprintf(`
tell application "Mail"
	activate
	repeat with a in accounts
		repeat with mbox in mailboxes of a
			try
				set found to (messages of mbox whose message id is %q)
				if (count of found) > 0 then
					open item 1 of found
					return
				end if
			end try
		end repeat
	end repeat
end tell`, messageID)
	_, err := applescript.Run(script)
	return err
}

// ── Parsing ───────────────────────────────────────────────────────────────────

func parseMessages(raw, defaultMailbox string) []models.Message {
	var msgs []models.Message
	for _, block := range strings.Split(raw, msgSep) {
		block = strings.TrimSpace(block)
		if block == "" {
			continue
		}
		m := models.Message{
			ID:      uuid.New().String(),
			Mailbox: defaultMailbox,
			Source:  sourceName,
		}
		for _, field := range strings.Split(block, fieldMark) {
			key, val, ok := strings.Cut(field, ":")
			if !ok {
				continue
			}
			val = strings.TrimSpace(clean(strings.ReplaceAll(val, "\r", "\n")))
			if key != "BODY" {
				val = strings.ReplaceAll(val, "\n", " ")
			}
			switch key {
			case "ID":
				if val != "" {
					m.ID = val
				}
			case "SUBJECT":
				m.Subject = val
			case "FROM":
				m.From = safeFrom(val)
			case "DATE":
				m.Date = parseAppleDate(val)
			case "READ":
				m.Read = val == "1"
			case "ACCOUNT":
				m.Account = val
			case "BODY":
				m.Body = val
			}
		}
		if m.Subject == "" && m.From == "" {
			continue
		}
		msgs = append(msgs, m)
	}
	return msgs
}

// parseAppleDate parses the ISO date string we format in AppleScript.
func parseAppleDate(s string) time.Time {
	s = strings.TrimSpace(s)
	t, err := time.ParseInLocation("2006-01-02T15:04:05", s, time.Local)
	if err == nil {
		return t
	}
	// fallback for any legacy cached values
	for _, f := range []string{time.RFC3339, time.RFC1123Z, time.RFC1123} {
		if t, err := time.Parse(f, s); err == nil {
			return t.Local()
		}
	}
	return time.Time{}
}

// ── Helpers ───────────────────────────────────────────────────────────────────

// fetchSyncInbox is what sync stores: the fast Envelope Index read, or the AppleScript fetch if the
// index can't be read (no Full Disk Access, schema change, unknown account).
func fetchSyncInbox(count int) ([]models.Message, error) {
	if names, err := accountNamesByID(); err == nil {
		if msgs, err := inboxFromEnvelope(count, names); err == nil {
			return msgs, nil
		}
	}
	return FetchInbox(count, false)
}

// accountNamesByID maps Mail's account UUIDs (the host part of mailbox URLs) to account names:
// one Apple Event per property list, not per account.
func accountNamesByID() (map[string]string, error) {
	out, err := applescript.Run(`tell application "Mail"
	set ids to id of every account
	set ns to name of every account
	set o to ""
	repeat with i from 1 to count of ids
		set o to o & (item i of ids) & tab & (item i of ns) & linefeed
	end repeat
	return o
end tell`)
	if err != nil {
		return nil, err
	}
	m := map[string]string{}
	for _, l := range strings.Split(out, "\n") {
		if id, name, ok := strings.Cut(l, "\t"); ok {
			m[id] = name
		}
	}
	return m, nil
}
