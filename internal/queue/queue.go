// Package queue holds emails scheduled for later ("mailctl send --at").
//
// One JSON file per mail in Dir. A LaunchAgent runs Run every minute and sends
// what is due. A mail that could not go out within Grace of its time (the Mac
// was asleep or off) is never sent late on its own: it is marked missed and
// waits for the user to send or cancel it.
package queue

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/aeon022/mailctl/internal/models"
)

// Grace is how late a mail may still go out on its own.
const Grace = 10 * time.Minute

// Item is one scheduled mail.
type Item struct {
	ID     string        `json:"id"`
	At     time.Time     `json:"at"`
	Draft  *models.Draft `json:"draft"`
	Missed bool          `json:"missed,omitempty"`
	Err    string        `json:"error,omitempty"` // last failed attempt
}

// ParseAt reads "17:05" (today), "2026-12-18 08:30" or RFC 3339, in local time.
// The time must lie in the future.
func ParseAt(v string, now time.Time) (time.Time, error) {
	v = strings.TrimSpace(v)
	var t time.Time
	var err error
	if hm, e := time.ParseInLocation("15:04", v, now.Location()); e == nil {
		t = time.Date(now.Year(), now.Month(), now.Day(), hm.Hour(), hm.Minute(), 0, 0, now.Location())
	} else if t, err = time.ParseInLocation("2006-01-02 15:04", v, now.Location()); err != nil {
		if t, err = time.Parse(time.RFC3339, v); err != nil {
			return time.Time{}, fmt.Errorf("--at wants 17:05, \"2026-12-18 08:30\" or RFC 3339, got %q", v)
		}
	}
	if !t.After(now) {
		return time.Time{}, fmt.Errorf("--at %s is not in the future", t.Format("2006-01-02 15:04"))
	}
	return t, nil
}

// Add schedules d for at. Attachment paths are made absolute and must exist,
// so a typo fails now and not at send time.
func Add(dir string, d *models.Draft, at time.Time) (Item, error) {
	for i, a := range d.Attachments {
		abs, err := filepath.Abs(a)
		if err != nil {
			return Item{}, err
		}
		if _, err := os.Stat(abs); err != nil {
			return Item{}, fmt.Errorf("attachment: %w", err)
		}
		d.Attachments[i] = abs
	}
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	it := Item{ID: at.Format("0102-1504") + "-" + hex.EncodeToString(b), At: at, Draft: d}
	return it, save(dir, it)
}

// List returns all scheduled mails, earliest first.
func List(dir string) ([]Item, error) {
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	var items []Item
	for _, f := range files {
		it, err := load(f)
		if err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].At.Before(items[j].At) })
	return items, nil
}

// Cancel removes a scheduled mail.
func Cancel(dir, id string) error {
	if err := os.Remove(path(dir, id)); errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("no scheduled mail %q (see mailctl queue)", id)
	} else {
		return err
	}
}

// SendNow sends one scheduled mail right away (e.g. a missed one) and removes it.
func SendNow(dir, id string, send func(*models.Draft) error) (Item, error) {
	var it Item
	err := locked(dir, func() error {
		var err error
		if it, err = load(path(dir, id)); err != nil {
			return fmt.Errorf("no scheduled mail %q (see mailctl queue)", id)
		}
		return deliver(dir, it, send)
	})
	return it, err
}

// Run sends every mail that is due and marks those past Grace as missed.
// It returns the mails sent and newly missed. A concurrent Run is skipped.
func Run(dir string, now time.Time, send func(*models.Draft) error) (sent, missed []Item, err error) {
	err = locked(dir, func() error {
		// A ".sending" file means a run died mid-send: the mail may be out
		// already, so it is never resent automatically.
		stale, _ := filepath.Glob(filepath.Join(dir, "*.sending"))
		for _, f := range stale {
			if it, e := load(f); e == nil {
				it.Missed, it.Err = true, "interrupted while sending: check Sent before resending"
				if e := save(dir, it); e == nil {
					_ = os.Remove(f)
					missed = append(missed, it)
				}
			}
		}
		items, e := List(dir)
		if e != nil {
			return e
		}
		for _, it := range items {
			switch {
			case it.Missed || it.At.After(now):
			case now.Sub(it.At) > Grace:
				it.Missed = true
				if e := save(dir, it); e != nil {
					return e
				}
				missed = append(missed, it)
			default:
				if e := deliver(dir, it, send); e != nil {
					it.Err = e.Error() // retried next minute until Grace runs out
					_ = save(dir, it)
					continue
				}
				sent = append(sent, it)
			}
		}
		return nil
	})
	return sent, missed, err
}

// deliver moves the file aside while sending, so a crash cannot send twice.
func deliver(dir string, it Item, send func(*models.Draft) error) error {
	p := path(dir, it.ID)
	sending := strings.TrimSuffix(p, ".json") + ".sending"
	if err := os.Rename(p, sending); err != nil {
		return err
	}
	if err := send(it.Draft); err != nil {
		_ = os.Rename(sending, p)
		return err
	}
	return os.Remove(sending)
}

func path(dir, id string) string { return filepath.Join(dir, filepath.Base(id)+".json") }

func load(p string) (Item, error) {
	var it Item
	b, err := os.ReadFile(p)
	if err == nil {
		err = json.Unmarshal(b, &it)
	}
	if err != nil {
		return it, fmt.Errorf("queue file %s: %w", filepath.Base(p), err)
	}
	return it, nil
}

func save(dir string, it Item) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(it, "", "  ")
	if err != nil {
		return err
	}
	tmp := path(dir, it.ID) + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path(dir, it.ID))
}

var errBusy = errors.New("queue busy")

func locked(dir string, fn func() error) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, ".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errBusy
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return fn()
}

// Busy reports whether err means another run holds the queue.
func Busy(err error) bool { return errors.Is(err, errBusy) }
