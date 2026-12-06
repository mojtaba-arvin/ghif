package recordings

import "testing"

func TestMediaHintMismatchesTreatMissingDeclarationsAsUnknown(t *testing.T) {
	typeMismatch, durationMismatch := mediaHintMismatches("", "audio/wav", 0, 1200)
	if typeMismatch || durationMismatch {
		t.Fatalf("missing hints must not be mismatches: type=%v duration=%v", typeMismatch, durationMismatch)
	}
	typeMismatch, durationMismatch = mediaHintMismatches("audio/mpeg", "audio/wav", 1500, 1200)
	if !typeMismatch || !durationMismatch {
		t.Fatalf("declared mismatches were not detected: type=%v duration=%v", typeMismatch, durationMismatch)
	}
	typeMismatch, durationMismatch = mediaHintMismatches(" AUDIO/WAV ", "audio/wav", 1400, 1200)
	if typeMismatch || !durationMismatch {
		t.Fatalf("content type normalization or duration tolerance failed: type=%v duration=%v", typeMismatch, durationMismatch)
	}
}
