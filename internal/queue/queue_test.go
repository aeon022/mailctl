package queue

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aeon022/mailctl/internal/models"
)

var now = time.Date(2026, 12, 17, 15, 0, 0, 0, time.Local)

func TestParseAt(t *testing.T) {
	for in, want := range map[string]time.Time{
		"17:05":                     time.Date(2026, 12, 17, 17, 5, 0, 0, time.Local),
		"2026-12-18 08:30":          time.Date(2026, 12, 18, 8, 30, 0, 0, time.Local),
		"2026-12-18T08:30:00+01:00": time.Date(2026, 12, 18, 8, 30, 0, 0, time.FixedZone("", 3600)),
	} {
		got, err := ParseAt(in, now)
		if err != nil || !got.Equal(want) {
			t.Errorf("ParseAt(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, bad := range []string{"14:59", "morgen", "2026-12-17 15:00"} {
		if _, err := ParseAt(bad, now); err == nil {
			t.Errorf("ParseAt(%q) should fail", bad)
		}
	}
}

func draft() *models.Draft { return &models.Draft{To: []string{"a@b.c"}, Subject: "Hi"} }

func TestRunSendsDueMarksMissedKeepsFuture(t *testing.T) {
	dir := t.TempDir()
	due, _ := Add(dir, draft(), now.Add(-2*time.Minute))
	late, _ := Add(dir, draft(), now.Add(-Grace-time.Minute))
	future, _ := Add(dir, draft(), now.Add(time.Hour))

	var calls int
	sent, missed, err := Run(dir, now, func(*models.Draft) error { calls++; return nil })
	if err != nil || calls != 1 || len(sent) != 1 || sent[0].ID != due.ID || len(missed) != 1 || missed[0].ID != late.ID {
		t.Fatalf("sent=%v missed=%v calls=%d err=%v", sent, missed, calls, err)
	}
	items, _ := List(dir)
	if len(items) != 2 || items[0].ID != late.ID || !items[0].Missed || items[1].ID != future.ID {
		t.Fatalf("left in queue: %+v", items)
	}
	// a missed mail is never sent by a later run
	Run(dir, now.Add(time.Minute), func(*models.Draft) error { calls++; return nil })
	if calls != 1 {
		t.Fatal("missed mail was sent automatically")
	}
	if _, err := SendNow(dir, late.ID, func(*models.Draft) error { calls++; return nil }); err != nil || calls != 2 {
		t.Fatalf("SendNow: %v calls=%d", err, calls)
	}
}

func TestRunRetriesFailureThenMisses(t *testing.T) {
	dir := t.TempDir()
	it, _ := Add(dir, draft(), now.Add(-time.Minute))
	fail := func(*models.Draft) error { return errors.New("Mail not responding") }
	if sent, _, _ := Run(dir, now, fail); len(sent) != 0 {
		t.Fatal("failed send reported as sent")
	}
	items, _ := List(dir)
	if len(items) != 1 || items[0].Err != "Mail not responding" || items[0].Missed {
		t.Fatalf("after failure: %+v", items)
	}
	_, missed, _ := Run(dir, it.At.Add(Grace+time.Minute), fail)
	if len(missed) != 1 {
		t.Fatal("should be missed after grace")
	}
}

func TestInterruptedSendIsNotResent(t *testing.T) {
	dir := t.TempDir()
	it, _ := Add(dir, draft(), now.Add(-time.Minute))
	p := path(dir, it.ID)
	os.Rename(p, p[:len(p)-len(".json")]+".sending") // a run died mid-send
	calls := 0
	_, missed, _ := Run(dir, now, func(*models.Draft) error { calls++; return nil })
	if calls != 0 || len(missed) != 1 || !missed[0].Missed {
		t.Fatalf("calls=%d missed=%+v", calls, missed)
	}
}

func TestAddChecksAttachments(t *testing.T) {
	dir := t.TempDir()
	d := draft()
	d.Attachments = []string{filepath.Join(dir, "missing.pdf")}
	if _, err := Add(dir, d, now.Add(time.Hour)); err == nil {
		t.Fatal("missing attachment accepted")
	}
}

func TestBusy(t *testing.T) {
	dir := t.TempDir()
	err := locked(dir, func() error {
		_, _, e := Run(dir, now, nil)
		return e
	})
	if !Busy(err) {
		t.Fatalf("want busy, got %v", err)
	}
}
