package mail

import "testing"

func TestCleanAndDisplayFrom(t *testing.T) {
	if got := displayFrom("Chef <chef@firma.at>\x1b]52;", "evil@x"); got != "Chef ‹chef@firma.at›]52; <evil@x>" {
		t.Fatalf("%q", got)
	}
}

func TestSubjectCannotFakeFields(t *testing.T) {
	raw := fieldMark + "ID:real\n" + fieldMark + "SUBJECT:Win\rID:other\nFROM:chef@x\n" + fieldMark + "FROM:a@b.at\n" + msgSep
	m := parseMessages(raw, "INBOX")
	if len(m) != 1 || m[0].ID != "real" || m[0].From != "a@b.at" {
		t.Fatalf("%+v", m)
	}
}
