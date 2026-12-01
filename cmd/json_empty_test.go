package cmd

import (
	"io"
	"os"
	"strings"
	"testing"
)

// Scripts (the Obsidian dashboard) parse --json output, so no hits must be "[]", not a hint line.
func TestEmptyInboxIsValidJSON(t *testing.T) {
	actSandbox(t)
	t.Setenv("MAILCTL_DATA_DIR", t.TempDir())
	jsonFlag, inboxUnread = true, true
	orig := os.Stdout
	t.Cleanup(func() { os.Stdout, jsonFlag, inboxUnread = orig, false, false })
	r, w, _ := os.Pipe()
	os.Stdout = w
	err := inboxCmd.RunE(inboxCmd, nil)
	w.Close()
	out, _ := io.ReadAll(r)
	if err != nil || strings.TrimSpace(string(out)) != "[]" {
		t.Fatalf("err=%v out=%q", err, out)
	}
}
