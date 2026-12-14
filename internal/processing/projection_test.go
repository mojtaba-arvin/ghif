package processing

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestProjectProcessingStatusHidesInternalStates(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name  string
		state string
		want  string
	}{
		{name: "queued", state: "queued", want: "pending"},
		{name: "dispatching", state: "dispatching", want: "pending"},
		{name: "processing", state: "processing", want: "pending"},
		{name: "retry", state: "retryable_failure", want: "pending"},
		{name: "success", state: "succeeded", want: "completed"},
		{name: "failure", state: "terminal_failure", want: "failed"},
		{name: "cancelled", state: "cancelled", want: "cancelled"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, updated, err := projectProcessingStatus([]ProcessingJobStatus{{State: test.state, UpdatedAt: now, Provider: "voxpipe"}})
			if err != nil || got != test.want || updated == nil || !updated.Equal(now) {
				t.Fatalf("state=%q updated=%v err=%v", got, updated, err)
			}
		})
	}
	got, updated, err := projectProcessingStatus(nil)
	if err != nil || got != "not_enqueued" || updated != nil {
		t.Fatalf("empty status projection=%q updated=%v err=%v", got, updated, err)
	}
	if _, _, err = projectProcessingStatus([]ProcessingJobStatus{{State: "unknown_internal_state"}}); err == nil {
		t.Fatal("unknown internal processing states must fail closed")
	}
}

func TestProjectTranscriptResultOmitsEngineIdentifiers(t *testing.T) {
	speakerID := "11111111-1111-4111-8111-111111111111"
	transcript, err := projectTranscriptResult(StoredTranscriptResult{
		SchemaVersion: "1.0.0", TranscriptID: "22222222-2222-4222-8222-222222222222",
		Revision: 7, AssetID: "33333333-3333-4333-8333-333333333333",
		Language: "en", Text: "hello world", Provider: "voxpipe-internal",
		Model: "private-model", ModelVersion: "private-version",
		AudioSHA256: strings.Repeat("a", 64), GeneratedAt: time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC),
		Speakers: []TranscriptSpeaker{{SpeakerID: speakerID, Confidence: projectionFloatPointer(0.9)}},
		Segments: []TranscriptSegment{{
			SegmentID: "44444444-4444-4444-8444-444444444444",
			StartMS:   0, EndMS: 1200, Text: "hello world", SpeakerID: &speakerID,
			Words: []TranscriptWord{{WordIndex: 0, StartMS: 0, EndMS: 500, Text: "hello"}},
		}},
		TotalSegments: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if transcript.Speakers[0].Label != "Speaker 1" || transcript.Segments[0].SpeakerLabel == nil ||
		*transcript.Segments[0].SpeakerLabel != "Speaker 1" {
		t.Fatalf("speaker labels were not projected: %+v", transcript)
	}
	encoded, err := json.Marshal(transcript)
	if err != nil {
		t.Fatal(err)
	}
	for _, privateField := range []string{
		"provider", "model", "model_version", "transcript_id", "asset_id",
		"speaker_id", "segment_id", "word_index", "audio_sha256", "schema_version",
	} {
		if strings.Contains(string(encoded), privateField) {
			t.Fatalf("public transcript contains internal field %q: %s", privateField, encoded)
		}
	}
}

func TestProjectTranscriptResultRejectsUnknownSpeakerReference(t *testing.T) {
	unknown := "99999999-9999-4999-8999-999999999999"
	_, err := projectTranscriptResult(StoredTranscriptResult{
		Speakers: []TranscriptSpeaker{{SpeakerID: "11111111-1111-4111-8111-111111111111"}},
		Segments: []TranscriptSegment{{SpeakerID: &unknown}},
	})
	if err == nil {
		t.Fatal("unknown speaker references must not enter the public projection")
	}
}

func projectionFloatPointer(value float64) *float64 { return &value }
