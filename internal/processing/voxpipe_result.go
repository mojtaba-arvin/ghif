package processing

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

func (c *VoxPipeClient) GetResult(ctx context.Context, sessionID, transcriptID string, revision, limit, offset int) (IngestionResult, error) {
	if !validUUID(sessionID) || limit < 1 || limit > 100 || offset < 0 || offset > 10000 ||
		((transcriptID == "") != (revision == 0)) ||
		(transcriptID != "" && (!validUUID(transcriptID) || revision < 1)) {
		return IngestionResult{}, fmt.Errorf("%w: request_parameters", ErrInvalidProviderResponse)
	}
	query := url.Values{}
	query.Set("limit", strconv.Itoa(limit))
	query.Set("offset", strconv.Itoa(offset))
	if transcriptID != "" {
		query.Set("transcript_id", transcriptID)
		query.Set("revision", strconv.Itoa(revision))
	}
	path := "/v1/ingestions/" + sessionID + "/result?" + query.Encode()
	response, err := c.do(ctx, http.MethodGet, path, nil, "", "")
	if err != nil {
		return IngestionResult{}, err
	}
	defer response.Body.Close()
	var result IngestionResult
	if err = decodeBounded(response.Body, c.maxResponseBytes, &result); err != nil {
		return IngestionResult{}, fmt.Errorf("%w: result_json_decode", ErrInvalidProviderResponse)
	}
	if result.SessionID != sessionID {
		return IngestionResult{}, fmt.Errorf("%w: session_identity", ErrInvalidProviderResponse)
	}
	switch result.State {
	case "not_ready", "pending", "failed":
		if result.Result != nil {
			return IngestionResult{}, fmt.Errorf("%w: unexpected_state_payload", ErrInvalidProviderResponse)
		}
		if result.State == "failed" {
			result.ErrorCode = sanitizeCode(result.ErrorCode)
		}
		return result, nil
	case "completed":
		if result.Result == nil {
			return IngestionResult{}, fmt.Errorf("%w: missing_completed_result", ErrInvalidProviderResponse)
		}
	default:
		return IngestionResult{}, fmt.Errorf("%w: unknown_state", ErrInvalidProviderResponse)
	}

	value := result.Result
	if value.SchemaVersion != "1.0.0" || !validUUID(value.TranscriptID) || value.Revision < 1 ||
		!validUUID(value.AssetID) || value.Language == "" || value.Provider == "" || value.Model == "" ||
		!validDigest(value.AudioSHA256) || value.AudioSHA256 != strings.ToLower(value.AudioSHA256) ||
		value.GeneratedAt.IsZero() || value.Speakers == nil || value.Segments == nil ||
		value.TotalSegments < len(value.Segments) || value.Offset != offset || value.Limit != limit ||
		len(value.Speakers) > 100 || len(value.Segments) > limit ||
		offset+len(value.Segments) > value.TotalSegments {
		return IngestionResult{}, fmt.Errorf("%w: transcript_metadata", ErrInvalidProviderResponse)
	}
	if transcriptID != "" && (value.TranscriptID != transcriptID || value.Revision != revision) {
		return IngestionResult{}, fmt.Errorf("%w: pinned_transcript", ErrInvalidProviderResponse)
	}
	if value.NextOffset != nil {
		if *value.NextOffset != offset+len(value.Segments) || *value.NextOffset <= offset || *value.NextOffset > 10000 {
			return IngestionResult{}, fmt.Errorf("%w: pagination", ErrInvalidProviderResponse)
		}
	} else if offset+len(value.Segments) < value.TotalSegments {
		return IngestionResult{}, fmt.Errorf("%w: speaker_identity", ErrInvalidProviderResponse)
	}

	speakerIDs := make(map[string]struct{}, len(value.Speakers))
	for _, speaker := range value.Speakers {
		if !validUUID(speaker.SpeakerID) {
			return IngestionResult{}, fmt.Errorf("%w: speaker_confidence", ErrInvalidProviderResponse)
		}
		if speaker.Confidence != nil && (*speaker.Confidence < 0 || *speaker.Confidence > 1) {
			return IngestionResult{}, fmt.Errorf("%w: segment_metadata", ErrInvalidProviderResponse)
		}
		speakerIDs[speaker.SpeakerID] = struct{}{}
	}
	segmentIDs := make(map[string]struct{}, len(value.Segments))
	for _, segment := range value.Segments {
		if !validUUID(segment.SegmentID) || segment.StartMS < 0 || segment.EndMS <= segment.StartMS ||
			strings.TrimSpace(segment.Text) == "" || segment.Words == nil || len(segment.Words) > 1000 {
			return IngestionResult{}, fmt.Errorf("%w: duplicate_segment", ErrInvalidProviderResponse)
		}
		if _, exists := segmentIDs[segment.SegmentID]; exists {
			return IngestionResult{}, fmt.Errorf("%w: segment_confidence", ErrInvalidProviderResponse)
		}
		segmentIDs[segment.SegmentID] = struct{}{}
		if segment.Confidence != nil && (*segment.Confidence < 0 || *segment.Confidence > 1) {
			return IngestionResult{}, fmt.Errorf("%w: unknown_speaker", ErrInvalidProviderResponse)
		}
		if segment.SpeakerID != nil {
			if _, exists := speakerIDs[*segment.SpeakerID]; !exists {
				return IngestionResult{}, fmt.Errorf("%w: word_metadata", ErrInvalidProviderResponse)
			}
		}
		lastWordIndex := -1
		for _, word := range segment.Words {
			if word.WordIndex <= lastWordIndex || word.StartMS < segment.StartMS || word.EndMS > segment.EndMS ||
				word.EndMS <= word.StartMS || strings.TrimSpace(word.Text) == "" {
				return IngestionResult{}, fmt.Errorf("%w: word_confidence", ErrInvalidProviderResponse)
			}
			if word.Confidence != nil && (*word.Confidence < 0 || *word.Confidence > 1) {
				return IngestionResult{}, fmt.Errorf("%w: word_confidence", ErrInvalidProviderResponse)
			}
			lastWordIndex = word.WordIndex
		}
	}
	return result, nil
}
