package media

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"time"
)

var (
	ErrMalformed        = errors.New("malformed media")
	ErrUnsupported      = errors.New("unsupported media")
	ErrTooLarge         = errors.New("media exceeds configured limit")
	ErrMetadataTooLarge = errors.New("media metadata exceeds configured limit")
	ErrDurationExceeded = errors.New("media duration exceeds configured limit")
)

type Limits struct {
	MaxBytes         int64
	MaxDuration      time.Duration
	MaxMetadataBytes int64
}

type Metadata struct {
	MIMEType      string        `json:"mime_type"`
	Container     string        `json:"container"`
	Codec         string        `json:"codec"`
	SampleRate    uint32        `json:"sample_rate"`
	Channels      uint16        `json:"channels"`
	BitsPerSample uint16        `json:"bits_per_sample"`
	Duration      time.Duration `json:"duration"`
	DataBytes     int64         `json:"data_bytes"`
	MetadataBytes int64         `json:"metadata_bytes"`
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

// ValidateWAV accepts only RIFF/WAVE containing integer PCM with 16, 24 or 32
// bits per sample, one or two channels, and a sample rate from 8 to 96 kHz.
// It streams over the complete object to detect truncation without retaining
// audio bytes in memory. Unknown RIFF chunks count against the metadata budget.
func ValidateWAV(ctx context.Context, source io.Reader, objectSize int64, limits Limits) (Metadata, error) {
	if source == nil || objectSize < 44 || limits.MaxBytes < 44 || limits.MaxDuration <= 0 || limits.MaxMetadataBytes < 16 {
		return Metadata{}, ErrMalformed
	}
	if objectSize > limits.MaxBytes {
		return Metadata{}, ErrTooLarge
	}
	reader := contextReader{ctx: ctx, r: source}
	var header [12]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return Metadata{}, fmt.Errorf("%w: header: %w", ErrMalformed, err)
	}
	if string(header[0:4]) != "RIFF" || string(header[8:12]) != "WAVE" {
		return Metadata{}, ErrUnsupported
	}
	riffSize := int64(binary.LittleEndian.Uint32(header[4:8]))
	if riffSize < 36 || riffSize+8 != objectSize {
		return Metadata{}, ErrMalformed
	}

	remaining := riffSize - 4 // WAVE form type was consumed with the header.
	var result Metadata
	var haveFormat, haveData bool
	var blockAlign uint16
	for remaining > 0 {
		if remaining < 8 {
			return Metadata{}, ErrMalformed
		}
		var chunkHeader [8]byte
		if _, err := io.ReadFull(reader, chunkHeader[:]); err != nil {
			return Metadata{}, fmt.Errorf("%w: chunk header: %w", ErrMalformed, err)
		}
		chunkSize := int64(binary.LittleEndian.Uint32(chunkHeader[4:8]))
		paddedSize := chunkSize + (chunkSize & 1)
		if chunkSize < 0 || paddedSize > remaining-8 {
			return Metadata{}, ErrMalformed
		}
		remaining -= 8 + paddedSize

		switch string(chunkHeader[:4]) {
		case "fmt ":
			if haveFormat || chunkSize != 16 {
				return Metadata{}, ErrUnsupported
			}
			var format [16]byte
			if _, err := io.ReadFull(reader, format[:]); err != nil {
				return Metadata{}, fmt.Errorf("%w: format chunk: %w", ErrMalformed, err)
			}
			if binary.LittleEndian.Uint16(format[0:2]) != 1 {
				return Metadata{}, ErrUnsupported
			}
			result.Channels = binary.LittleEndian.Uint16(format[2:4])
			result.SampleRate = binary.LittleEndian.Uint32(format[4:8])
			byteRate := binary.LittleEndian.Uint32(format[8:12])
			blockAlign = binary.LittleEndian.Uint16(format[12:14])
			result.BitsPerSample = binary.LittleEndian.Uint16(format[14:16])
			if result.Channels < 1 || result.Channels > 2 || result.SampleRate < 8000 || result.SampleRate > 96000 {
				return Metadata{}, ErrUnsupported
			}
			if result.BitsPerSample != 16 && result.BitsPerSample != 24 && result.BitsPerSample != 32 {
				return Metadata{}, ErrUnsupported
			}
			expectedAlign := result.Channels * (result.BitsPerSample / 8)
			if blockAlign != expectedAlign || byteRate != result.SampleRate*uint32(blockAlign) {
				return Metadata{}, ErrMalformed
			}
			haveFormat = true
			result.MetadataBytes += chunkSize
		case "data":
			if haveData || !haveFormat || chunkSize == 0 {
				return Metadata{}, ErrMalformed
			}
			if chunkSize%int64(blockAlign) != 0 {
				return Metadata{}, ErrMalformed
			}
			if _, err := io.CopyN(io.Discard, reader, chunkSize); err != nil {
				return Metadata{}, fmt.Errorf("%w: truncated audio data: %w", ErrMalformed, err)
			}
			haveData = true
			result.DataBytes = chunkSize
		default:
			result.MetadataBytes += chunkSize
			if result.MetadataBytes > limits.MaxMetadataBytes {
				return Metadata{}, ErrMetadataTooLarge
			}
			if _, err := io.CopyN(io.Discard, reader, chunkSize); err != nil {
				return Metadata{}, fmt.Errorf("%w: truncated metadata chunk: %w", ErrMalformed, err)
			}
		}
		if result.MetadataBytes > limits.MaxMetadataBytes {
			return Metadata{}, ErrMetadataTooLarge
		}
		if chunkSize&1 == 1 {
			var pad [1]byte
			if _, err := io.ReadFull(reader, pad[:]); err != nil {
				return Metadata{}, fmt.Errorf("%w: chunk padding: %w", ErrMalformed, err)
			}
		}
	}
	if !haveFormat || !haveData || remaining != 0 {
		return Metadata{}, ErrMalformed
	}
	samples := result.DataBytes / int64(blockAlign)
	result.Duration = time.Duration(samples) * time.Second / time.Duration(result.SampleRate)
	if result.Duration <= 0 {
		return Metadata{}, ErrMalformed
	}
	if result.Duration > limits.MaxDuration {
		return Metadata{}, ErrDurationExceeded
	}
	result.MIMEType = "audio/wav"
	result.Container = "riff-wav"
	switch result.BitsPerSample {
	case 16:
		result.Codec = "pcm_s16le"
	case 24:
		result.Codec = "pcm_s24le"
	case 32:
		result.Codec = "pcm_s32le"
	}
	return result, nil
}
