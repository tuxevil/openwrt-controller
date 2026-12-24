package services

import (
	"encoding/json"
	"errors"
	"strings"
)

// errSentinelCurationUnparseable marks curation output that could not be
// salvaged locally. These failures are permanent for the task: requeuing the
// same ~100 KB prompt three times against the same engine only burns GPU
// minutes without changing the outcome.
var errSentinelCurationUnparseable = errors.New("curation output is not valid JSON after repair")

// sentinelOptionalTaskMustFailPermanently reports whether a failed optional
// task should be marked failed instead of requeued.
func sentinelOptionalTaskMustFailPermanently(err error, attempts int) bool {
	if errors.Is(err, errSentinelCurationUnparseable) {
		return true
	}
	return sentinelOptionalTaskShouldFailPermanently(attempts)
}

// repairAndDecodeSentinelCuration decodes a curation reply that may be
// fenced, preceded by commentary, contain trailing commas or duplicate keys,
// or be truncated mid-object. Duplicate keys resolve last-wins (Go's decoder
// semantics, unlike PolyStrata's strict pairs check). Truncated tails are
// salvaged by cutting back to the last complete element and dropping any
// item whose required fields never arrived.
func repairAndDecodeSentinelCuration(raw string, dst *sentinelCurationEnvelope) error {
	candidate := extractSentinelCurationObject(raw)
	if candidate == "" {
		return errSentinelCurationUnparseable
	}
	repaired := stripSentinelTrailingCommas(candidate)
	// Each attempt decodes into a FRESH envelope: reusing dst would let
	// fields absent from a truncated candidate inherit values from a
	// previous fuller attempt.
	attempts := []struct {
		text    string
		lenient bool
	}{
		{candidate, false},
		{repaired, false},
		// Lenient pass: the model sometimes adds annotation keys the strict
		// envelope does not declare (e.g. "skills_needed"). Downstream
		// candidate creation still validates evidence IDs and limits.
		{repaired, true},
		{closeSentinelTruncatedJSON(repaired), true},
		{closeSentinelTruncatedJSON(repaired), false},
	}
	for _, attempt := range attempts {
		if envelope, ok := decodeSentinelCurationAttempt(attempt.text, attempt.lenient); ok {
			*dst = *envelope
			sanitizeSentinelCurationEnvelope(dst)
			return nil
		}
	}
	// Truncation salvage: progressively cut back to each earlier element
	// separator and close again.
	for _, cut := range sentinelLastCommaPositions(repaired) {
		prefix := strings.TrimRight(repaired[:cut], " \t\r\n,")
		if prefix == "" || prefix == "{" {
			continue
		}
		closed := closeSentinelTruncatedJSON(prefix)
		for _, lenient := range []bool{true, false} {
			if envelope, ok := decodeSentinelCurationAttempt(closed, lenient); ok {
				*dst = *envelope
				sanitizeSentinelCurationEnvelope(dst)
				return nil
			}
		}
	}
	return errSentinelCurationUnparseable
}

func decodeSentinelCurationAttempt(text string, lenient bool) (*sentinelCurationEnvelope, bool) {
	var envelope sentinelCurationEnvelope
	var err error
	if lenient {
		err = json.Unmarshal([]byte(text), &envelope)
	} else {
		err = decodeStrictJSON([]byte(text), &envelope)
	}
	if err != nil {
		return nil, false
	}
	return &envelope, true
}

func sanitizeSentinelCurationEnvelope(envelope *sentinelCurationEnvelope) {
	if envelope == nil {
		return
	}
	memories := envelope.Memories[:0]
	for _, memory := range envelope.Memories {
		if strings.TrimSpace(memory.Statement) == "" || memory.Confidence <= 0 {
			continue
		}
		memories = append(memories, memory)
	}
	envelope.Memories = memories
	skills := envelope.Skills[:0]
	for _, skill := range envelope.Skills {
		if skill.Spec.SchemaVersion == 0 || strings.TrimSpace(skill.Spec.Name) == "" {
			continue
		}
		skills = append(skills, skill)
	}
	envelope.Skills = skills
}

// extractSentinelCurationObject returns the first JSON object in raw:
// the inside of a ``` fence when present, otherwise from the first '{'
// to its matching '}' (or to EOF when truncated).
func extractSentinelCurationObject(raw string) string {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "```") {
		if newline := strings.Index(s, "\n"); newline >= 0 {
			s = s[newline+1:]
		}
		if end := strings.Index(s, "```"); end >= 0 {
			s = s[:end]
		}
		s = strings.TrimSpace(s)
	}
	start := strings.Index(s, "{")
	if start < 0 {
		return ""
	}
	s = s[start:]
	depth := 0
	inString := false
	escaped := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if inString {
			switch {
			case escaped:
				escaped = false
			case ch == '\\':
				escaped = true
			case ch == '"':
				inString = false
			}
			continue
		}
		switch ch {
		case '"':
			inString = true
		case '{', '[':
			depth++
		case '}', ']':
			depth--
			if depth == 0 {
				return s[:i+1]
			}
			if depth < 0 {
				return s[:i]
			}
		}
	}
	return s
}

func stripSentinelTrailingCommas(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	inString := false
	escaped := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if inString {
			b.WriteByte(ch)
			switch {
			case escaped:
				escaped = false
			case ch == '\\':
				escaped = true
			case ch == '"':
				inString = false
			}
			continue
		}
		if ch == '"' {
			inString = true
			b.WriteByte(ch)
			continue
		}
		if ch == ',' {
			next := i + 1
			for next < len(s) && (s[next] == ' ' || s[next] == '\t' || s[next] == '\r' || s[next] == '\n') {
				next++
			}
			if next < len(s) && (s[next] == '}' || s[next] == ']') {
				continue
			}
		}
		b.WriteByte(ch)
	}
	return b.String()
}

// sentinelLastCommaPositions returns offsets of commas outside strings,
// from last to first.
func sentinelLastCommaPositions(s string) []int {
	var positions []int
	inString := false
	escaped := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if inString {
			switch {
			case escaped:
				escaped = false
			case ch == '\\':
				escaped = true
			case ch == '"':
				inString = false
			}
			continue
		}
		switch ch {
		case '"':
			inString = true
		case ',':
			positions = append(positions, i)
		}
	}
	for left, right := 0, len(positions)-1; left < right; left, right = left+1, right-1 {
		positions[left], positions[right] = positions[right], positions[left]
	}
	return positions
}

// closeSentinelTruncatedJSON closes an unterminated string and any open
// containers so a truncated object can be decoded for salvage.
func closeSentinelTruncatedJSON(s string) string {
	s = strings.TrimRight(s, " \t\r\n")
	var stack []byte
	inString := false
	escaped := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if inString {
			switch {
			case escaped:
				escaped = false
			case ch == '\\':
				escaped = true
			case ch == '"':
				inString = false
			}
			continue
		}
		switch ch {
		case '"':
			inString = true
		case '{', '[':
			stack = append(stack, ch)
		case '}', ']':
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		}
	}
	if inString {
		s = strings.TrimSuffix(s, "\\")
		s += `"`

	}
	// Trim dangling separators/partial keys left by the cut.
	s = strings.TrimRight(s, " \t\r\n,:")
	for i := len(stack) - 1; i >= 0; i-- {
		if stack[i] == '{' {
			s += "}"
		} else {
			s += "]"
		}
	}
	return s
}
