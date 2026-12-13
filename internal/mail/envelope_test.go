//go:build darwin

package mail

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestQueryEnvelope(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, "Envelope Index"))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE subjects(ROWID INTEGER PRIMARY KEY, subject TEXT)`,
		`CREATE TABLE summaries(ROWID INTEGER PRIMARY KEY, summary TEXT)`,
		`CREATE TABLE addresses(ROWID INTEGER PRIMARY KEY, address TEXT, comment TEXT)`,
		`CREATE TABLE mailboxes(ROWID INTEGER PRIMARY KEY, url TEXT)`,
		`CREATE TABLE messages(ROWID INTEGER PRIMARY KEY, subject INT, summary INT, sender INT, mailbox INT, date_received INT, read INT, deleted INT, conversation_id INT)`,
		`INSERT INTO subjects VALUES (1,'Rechnung Oktober')`,
		`INSERT INTO summaries VALUES (1,'Anbei die Dienstleistung')`,
		`INSERT INTO addresses VALUES (1,'a@b.at','Anna')`,
		`INSERT INTO mailboxes VALUES (1,'ews://ABCDEFGH-1/Posteingang/Buchhaltung')`,
		`INSERT INTO messages VALUES (1,1,1,1,1,1700000000,1,0,7), (2,1,1,1,1,1700000001,1,1,7)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	envelopeDir = func() string { return dir }

	for _, tc := range []struct{ where, arg string }{
		{"s.subject LIKE '%'||?||'%'", "rechnung"},
		{"a.comment LIKE '%'||?||'%' OR su.summary LIKE '%'||?||'%'", "dienstleistung"},
	} {
		got, err := queryEnvelope(tc.where, tc.arg, 10)
		if err != nil || len(got) != 1 { // deleted row excluded
			t.Fatalf("%q: got %d, err %v", tc.arg, len(got), err)
		}
		if got[0].From != "Anna <a@b.at>" || got[0].Mailbox != "Posteingang/Buchhaltung" || !got[0].Read {
			t.Fatalf("bad row: %+v", got[0])
		}
	}
}

func TestInboxFromEnvelope(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, "Envelope Index"))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE subjects(ROWID INTEGER PRIMARY KEY, subject TEXT)`,
		`CREATE TABLE addresses(ROWID INTEGER PRIMARY KEY, address TEXT, comment TEXT)`,
		`CREATE TABLE mailboxes(ROWID INTEGER PRIMARY KEY, url TEXT)`,
		`CREATE TABLE labels(message_id INT, mailbox_id INT)`,
		`CREATE TABLE message_global_data(ROWID INTEGER PRIMARY KEY, message_id_header TEXT)`,
		`CREATE TABLE messages(ROWID INTEGER PRIMARY KEY, global_message_id INT, subject_prefix TEXT, subject INT, sender INT, mailbox INT, date_received INT, read INT, deleted INT, conversation_id INT)`,
		`INSERT INTO subjects VALUES (1,' Hallo')`,
		`INSERT INTO addresses VALUES (1,'a@b.at','Anna')`,
		`INSERT INTO mailboxes VALUES (1,'ews://EX/Posteingang'), (2,'ews://EX/Posteingang/Archiv'), (3,'imap://GM/%5BGmail%5D/Alle'), (4,'imap://GM/INBOX')`,
		`INSERT INTO message_global_data VALUES (1,'<new@x>'), (2,'<old@x>'), (3,'<sub@x>'), (4,'<gm@x>'), (5,'<gone@x>'), (6,'<arch@x>')`,
		`INSERT INTO messages VALUES
		 (1,1,'Re: ',1,1,1,300,0,0,9), (2,2,NULL,1,1,1,100,1,0,9), (3,6,NULL,1,1,2,400,1,0,9),
		 (4,4,NULL,1,1,3,200,0,0,9), (5,5,NULL,1,1,3,500,0,1,9), (6,3,NULL,1,1,3,50,0,0,9)`,
		`INSERT INTO labels VALUES (4,4), (5,4)`, // Gmail: in "Alle", labelled INBOX; 5 is deleted, 6 not in inbox
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	envelopeDir = func() string { return dir }

	got, err := inboxFromEnvelope(1, map[string]string{"EX": "Office", "GM": "Gmail"})
	if err != nil {
		t.Fatal(err)
	}
	// newest per account inbox only: no sub-folder, no deleted, no non-inbox Gmail message
	if len(got) != 2 || got[0].ID != "new@x" || got[1].ID != "gm@x" {
		t.Fatalf("got %+v", got)
	}
	if got[0].Subject != "Re:  Hallo" && got[0].Subject != "Re: Hallo" || got[0].Account != "Office" || got[0].Read || got[1].Account != "Gmail" {
		t.Fatalf("bad fields: %+v", got)
	}
	if _, err := inboxFromEnvelope(1, map[string]string{"EX": "Office"}); err == nil {
		t.Fatal("unknown account must fail (so sync falls back) instead of storing it nameless")
	}
}

func TestEmlxBodyAndDateClause(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "acct", "INBOX.mbox", "Messages")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	msg := "From: a@b.c\r\nSubject: Termin\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nGibt es am 13. März noch Platz?\r\n"
	emlx := fmt.Sprintf("%d\n%s<?xml version=\"1.0\"?><plist/>", len(msg), msg)
	if err := os.WriteFile(filepath.Join(dir, "4711.partial.emlx"), []byte(emlx), 0o644); err != nil {
		t.Fatal(err)
	}
	body, ok := emlxBody(root, "4711")
	if !ok || body != "Gibt es am 13. März noch Platz?" {
		t.Fatalf("got %q %v", body, ok)
	}
	if _, ok := emlxBody(root, "471"); ok {
		t.Fatal("prefix id must not match")
	}
	s := time.Unix(1000, 0)
	if got := dateClause(s, time.Unix(2000, 0)); got != " AND m.date_received >= 1000 AND m.date_received < 2000" {
		t.Fatalf("dateClause %q", got)
	}
	if dateClause(time.Time{}, time.Time{}) != "" {
		t.Fatal("open range must add nothing")
	}
}
