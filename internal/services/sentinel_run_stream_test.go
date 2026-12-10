package services

import (
	"testing"
	"time"
)

func TestSentinelRunStreamHubDeliversDeltaAndProgress(t *testing.T) {
	ch, unsubscribe := SubscribeSentinelRun("run-stream-test")
	defer unsubscribe()

	PublishSentinelRunDelta("run-stream-test", "Hola ")
	PublishSentinelRunProgress("run-stream-test", "Generando respuesta...")

	select {
	case ev := <-ch:
		if ev.Type != "delta" || ev.Text != "Hola " {
			t.Fatalf("unexpected first event: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for delta event")
	}
	select {
	case ev := <-ch:
		if ev.Type != "progress" || ev.Progress != "Generando respuesta..." {
			t.Fatalf("unexpected progress event: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for progress event")
	}
	if got := getSentinelRunProgress("run-stream-test"); got != "Generando respuesta..." {
		t.Fatalf("progress map = %q", got)
	}
	setSentinelRunProgress("run-stream-test", "")
}
