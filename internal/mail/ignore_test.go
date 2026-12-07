package mail

import (
	"path/filepath"
	"testing"

	"github.com/aeon022/mailctl/internal/models"
)

func TestIgnore(t *testing.T) {
	old := IgnoreFile
	p := filepath.Join(t.TempDir(), "ignore")
	IgnoreFile = func() string { return p }
	defer func() { IgnoreFile = old }()

	if err := AddIgnore("@Intern.at"); err != nil {
		t.Fatal(err)
	}
	_ = AddIgnore("@intern.at")
	got := WithoutIgnored([]models.Message{{From: "A <a@intern.at>"}, {From: "gast@x.at", Subject: "Anfrage"}})
	if len(got) != 1 || got[0].From != "gast@x.at" || len(ignored()) != 1 {
		t.Fatalf("got %+v rules %v", got, ignored())
	}
}
