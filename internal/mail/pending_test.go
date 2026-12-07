//go:build darwin

package mail

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

func TestAwaitingReply(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, "Envelope Index"))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE subjects(ROWID INTEGER PRIMARY KEY, subject TEXT)`,
		`CREATE TABLE addresses(ROWID INTEGER PRIMARY KEY, address TEXT, comment TEXT)`,
		`CREATE TABLE mailboxes(ROWID INTEGER PRIMARY KEY, url TEXT)`,
		`CREATE TABLE messages(ROWID INTEGER PRIMARY KEY, subject INT, sender INT, mailbox INT, date_received INT, read INT, deleted INT, conversation_id INT, unsubscribe_type INT, summary INT)`,
		`CREATE TABLE summaries(ROWID INTEGER PRIMARY KEY, summary TEXT)`,
		`INSERT INTO subjects VALUES (1,'offen'),(2,'beantwortet'),(3,'news'),(4,'frisch')`,
		`INSERT INTO addresses VALUES (1,'gast@x.at','Gast'),(2,'ich@y.at',''),(3,'no-reply@z.com','')`,
		`INSERT INTO mailboxes VALUES (1,'imap://ABCDEFGH-1/INBOX'),(2,'imap://ABCDEFGH-1/Sent%20Messages')`,
		// day 100 = 8640000
		`INSERT INTO messages VALUES (1,1,1,1,8640000,1,0,1,0,0)`,
		`INSERT INTO messages VALUES (2,2,1,1,8640000,1,0,2,0,0),(3,2,2,2,8650000,1,0,2,0,0)`,
		`INSERT INTO messages VALUES (4,3,3,1,8640000,1,0,3,0,0),(5,3,1,1,8640000,1,0,4,7,0)`,
		`INSERT INTO messages VALUES (6,4,1,1,9400000,1,0,5,0,0)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	old := envelopeDir
	envelopeDir = func() string { return dir }
	defer func() { envelopeDir = old }()

	got, err := AwaitingReply(7*24*time.Hour, 45*24*time.Hour, "", true, time.Unix(9500000, 0))
	if err != nil || len(got) != 1 || got[0].Subject != "offen" {
		t.Fatalf("got %+v, err %v", got, err)
	}
}
