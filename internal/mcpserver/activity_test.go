package mcpserver

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aeon022/mailctl/internal/models"
	"github.com/aeon022/mailctl/internal/queue"
	"github.com/aeon022/missionctl-core/activity"
	"github.com/mark3labs/mcp-go/mcp"
)

func TestHandleSendLogsSubjectOnSuccessOnly(t *testing.T) {
	t.Setenv(allowSendEnv, "1")
	t.Setenv("HOME", t.TempDir())
	t.Setenv("MISSIONCTL_DATA_DIR", t.TempDir())
	t.Setenv("MISSIONCTL_ACTIVITY", "")
	orig := sendMail
	t.Cleanup(func() { sendMail = orig })

	req := mcp.CallToolRequest{Params: mcp.CallToolParams{Arguments: map[string]any{
		"to": "x@y.test", "subject": "Angebot", "body": "vertraulich"}}}
	logged := func() []activity.Event {
		from, to := activity.Day(time.Now())
		evs, _ := activity.Read(from, to)
		return evs
	}

	sendMail = func(*models.Draft) error { return errors.New("down") }
	if res, _ := handleSend(context.Background(), req); !res.IsError || len(logged()) != 0 {
		t.Fatalf("failed send: isError=%v logged=%d", res.IsError, len(logged()))
	}
	sendMail = func(*models.Draft) error { return nil }
	if res, _ := handleSend(context.Background(), req); res.IsError {
		t.Fatal("send failed")
	}
	evs := logged()
	if len(evs) != 1 || evs[0].Action != "sent" || evs[0].Title != "Angebot" {
		t.Fatalf("events = %+v", evs)
	}
}

func TestSendIsOptIn(t *testing.T) {
	t.Setenv(allowSendEnv, "")
	origSend, origDraft := sendMail, saveDraft
	t.Cleanup(func() { sendMail, saveDraft = origSend, origDraft })
	sent, drafted := 0, 0
	sendMail = func(*models.Draft) error { sent++; return nil }
	saveDraft = func(*models.Draft) error { drafted++; return nil }

	req := mcp.CallToolRequest{Params: mcp.CallToolParams{Arguments: map[string]any{
		"to": "x@y.test", "subject": "s", "body": "b"}}}
	res, _ := handleSend(context.Background(), req)
	if sent != 0 || drafted != 1 || res.IsError {
		t.Fatalf("without opt-in nothing is sent and a draft is saved: sent=%d drafted=%d res=%+v", sent, drafted, res)
	}
}

func TestSendAtSchedulesInsteadOfSending(t *testing.T) {
	t.Setenv(allowSendEnv, "1")
	qdir := t.TempDir()
	t.Setenv("MAILCTL_QUEUE_DIR", qdir)
	orig := sendMail
	t.Cleanup(func() { sendMail = orig })
	sent := 0
	sendMail = func(*models.Draft) error { sent++; return nil }

	at := time.Now().Add(2 * time.Hour).Format("2006-01-02 15:04")
	req := mcp.CallToolRequest{Params: mcp.CallToolParams{Arguments: map[string]any{
		"to": "x@y.test", "subject": "Später", "body": "b", "send_at": at}}}
	res, _ := handleSend(context.Background(), req)
	items, _ := queue.List(qdir)
	if res.IsError || sent != 0 || len(items) != 1 || items[0].Draft.Subject != "Später" {
		t.Fatalf("res=%+v sent=%d queued=%+v", res, sent, items)
	}

	req.Params.Arguments.(map[string]any)["send_at"] = "gestern"
	if res, _ := handleSend(context.Background(), req); !res.IsError || sent != 0 {
		t.Fatal("bad send_at must fail and must not send")
	}
}
