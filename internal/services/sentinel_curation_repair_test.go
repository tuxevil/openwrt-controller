package services

import (
	"errors"
	"testing"
)

// Regression coverage for the PolyStrata structured_output_failed failures
// seen in production (requests c5950c900a23, 24e549acefda duplicate JSON key,
// 97900e7fafe2 / d58e1dabc1fa "Expecting property name..."). PolyStrata on
// beast runs with constrained_decoding=false, so Sentinel must salvage the
// plain-text reply locally instead of letting the engine 502 the whole call.

func TestRepairSentinelCurationDuplicateKeys(t *testing.T) {
	raw := `{"memories":[{"statement":"first draft","statement":"final statement","confidence":0.8,"ttl_hours":168,"evidence_ids":["ev-1"]}],"skills":[]}`
	var envelope sentinelCurationEnvelope
	if err := repairAndDecodeSentinelCuration(raw, &envelope); err != nil {
		t.Fatal(err)
	}
	if len(envelope.Memories) != 1 || envelope.Memories[0].Statement != "final statement" {
		t.Fatalf("duplicate key must resolve last-wins: %+v", envelope.Memories)
	}
}

func TestRepairSentinelCurationFencesPreambleAndTrailingCommas(t *testing.T) {
	raw := "Here is the curation:\n```json\n{\"memories\":[{\"statement\":\"s\",\"confidence\":0.5,\"evidence_ids\":[],}],\"skills\":[],}\n```\n"
	var envelope sentinelCurationEnvelope
	if err := repairAndDecodeSentinelCuration(raw, &envelope); err != nil {
		t.Fatal(err)
	}
	if len(envelope.Memories) != 1 || envelope.Memories[0].Statement != "s" {
		t.Fatalf("unexpected envelope: %+v", envelope)
	}
}

func TestRepairSentinelCurationTruncatedDropsPartialTail(t *testing.T) {
	raw := `{"memories":[{"statement":"complete","confidence":0.9,"evidence_ids":["ev-1"]},{"statement":"partial cut off mid-key","conf`
	var envelope sentinelCurationEnvelope
	if err := repairAndDecodeSentinelCuration(raw, &envelope); err != nil {
		t.Fatal(err)
	}
	if len(envelope.Memories) != 1 || envelope.Memories[0].Statement != "complete" {
		t.Fatalf("truncated tail must be dropped, complete prefix kept: %+v", envelope.Memories)
	}
}

func TestRepairSentinelCurationIrreparableIsPermanent(t *testing.T) {
	var envelope sentinelCurationEnvelope
	err := repairAndDecodeSentinelCuration("not json at all {{{", &envelope)
	if !errors.Is(err, errSentinelCurationUnparseable) {
		t.Fatalf("err = %v, want errSentinelCurationUnparseable", err)
	}
	generic := errors.New("boom")
	if !sentinelOptionalTaskMustFailPermanently(err, 1) {
		t.Fatal("unparseable curation output must fail permanently on first attempt")
	}
	if sentinelOptionalTaskMustFailPermanently(generic, 1) {
		t.Fatal("generic errors below max attempts must stay retryable")
	}
	if !sentinelOptionalTaskMustFailPermanently(generic, 3) {
		t.Fatal("generic errors at max attempts must fail permanently")
	}
}
