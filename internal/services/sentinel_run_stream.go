package services

import "sync"

type SentinelRunStreamEvent struct {
	Type     string          `json:"type"`
	Text     string          `json:"text,omitempty"`
	Progress string          `json:"progress,omitempty"`
	Status   string          `json:"status,omitempty"`
	Run      *SentinelRunView `json:"run,omitempty"`
}

var (
	sentinelRunStreamMu   sync.Mutex
	sentinelRunSubscribers = map[string]map[chan SentinelRunStreamEvent]struct{}{}
)

func SubscribeSentinelRun(runID string) (<-chan SentinelRunStreamEvent, func()) {
	ch := make(chan SentinelRunStreamEvent, 256)
	sentinelRunStreamMu.Lock()
	subs, ok := sentinelRunSubscribers[runID]
	if !ok {
		subs = map[chan SentinelRunStreamEvent]struct{}{}
		sentinelRunSubscribers[runID] = subs
	}
	subs[ch] = struct{}{}
	sentinelRunStreamMu.Unlock()

	unsubscribe := func() {
		sentinelRunStreamMu.Lock()
		defer sentinelRunStreamMu.Unlock()
		if current, exists := sentinelRunSubscribers[runID]; exists {
			delete(current, ch)
			if len(current) == 0 {
				delete(sentinelRunSubscribers, runID)
			}
		}
	}
	return ch, unsubscribe
}

func PublishSentinelRunEvent(runID string, event SentinelRunStreamEvent) {
	if runID == "" {
		return
	}
	sentinelRunStreamMu.Lock()
	subs := sentinelRunSubscribers[runID]
	sentinelRunStreamMu.Unlock()
	for ch := range subs {
		select {
		case ch <- event:
		default:
			// Drop deltas for slow consumers rather than blocking the investigation.
		}
	}
}

func PublishSentinelRunDelta(runID, text string) {
	if text == "" {
		return
	}
	PublishSentinelRunEvent(runID, SentinelRunStreamEvent{Type: "delta", Text: text})
}

func PublishSentinelRunProgress(runID, stage string) {
	setSentinelRunProgress(runID, stage)
	PublishSentinelRunEvent(runID, SentinelRunStreamEvent{Type: "progress", Progress: stage})
}
