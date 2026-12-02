# Media validation contract (Issue #35)

## Initial support policy

The first implementation deliberately accepts only RIFF/WAVE with uncompressed integer PCM:
- PCM signed little-endian 16, 24 or 32 bits per sample.
- One or two channels.
- Sample rates from 8 kHz through 96 kHz.
- Exactly one 16-byte PCM `fmt ` chunk and one non-empty `data` chunk.
- RIFF length must match the complete stored object; chunk lengths, padding and PCM frame alignment must be valid.

MP3, AAC, AMR, FLAC, Ogg, WebM, MP4/M4A, RF64, WAVE extensible, compressed WAV codecs and ambiguous variants are explicitly unsupported in this initial release. Add formats only with parser-specific bounded fixtures and independent truncation tests.

## Trust boundary

The parser selects the format from bytes, not from client MIME or duration. Client `content_type` and `duration_ms` remain untrusted declarations. They are retained as hints and compared with verified facts; mismatches are recorded rather than copied into verified fields. Public consumers must use the verified fields only.

## Resource limits

- Input is streamed; no full audio buffer or transcoding is created.
- The parser enforces the recording byte cap, a 1 MiB cumulative metadata/chunk budget, configured maximum duration, strict RIFF/chunk bounds and a fixed small PCM format header.
- The parser checks request cancellation between reads. The caller applies a deadline and the object-store Get uses the same context.
- The supported PCM parser performs bounded sequential I/O and constant-memory arithmetic; it does not spawn subprocesses or load codecs.

## Eligibility

A recording becomes `uploaded` only after object-store size/SHA verification and an `accepted` validation row commit. Malformed, truncated, unsupported or over-limit objects are marked `rejected`, the recording finalization fails and the final/staging objects enter the existing cleanup ledger. Processing must require `recording_media_validations.state='accepted'`; missing validation rows are not eligible.

## Verified metadata

`recording_media_validations` stores the observed MIME/container/codec, sample rate, channel count, bit depth, duration, audio-data bytes, metadata bytes, declaration mismatch flags and validation state separately from upload declarations. The legacy `recordings.duration_ms` remains a client-declared hint and is not authoritative.

No transcoding, speech recognition, forced alignment, paid model execution or VoxPipe dependency is part of validation.
