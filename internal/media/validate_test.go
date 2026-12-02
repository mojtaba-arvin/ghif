package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"testing"
	"time"
)

func waveFixture(sampleRate uint32, channels, bits uint16, data []byte) []byte {
	blockAlign := channels * (bits / 8)
	body := new(bytes.Buffer)
	body.WriteString("WAVE")
	body.WriteString("fmt ")
	_ = binary.Write(body, binary.LittleEndian, uint32(16))
	_ = binary.Write(body, binary.LittleEndian, uint16(1))
	_ = binary.Write(body, binary.LittleEndian, channels)
	_ = binary.Write(body, binary.LittleEndian, sampleRate)
	_ = binary.Write(body, binary.LittleEndian, sampleRate*uint32(blockAlign))
	_ = binary.Write(body, binary.LittleEndian, blockAlign)
	_ = binary.Write(body, binary.LittleEndian, bits)
	body.WriteString("data")
	_ = binary.Write(body, binary.LittleEndian, uint32(len(data)))
	body.Write(data)
	out := new(bytes.Buffer)
	out.WriteString("RIFF")
	_ = binary.Write(out, binary.LittleEndian, uint32(body.Len()))
	out.Write(body.Bytes())
	return out.Bytes()
}

func defaultLimits() Limits {
	return Limits{MaxBytes: 1024 * 1024, MaxDuration: time.Minute, MaxMetadataBytes: 1024}
}

func TestValidateWAVDerivesPCMMetadata(t *testing.T) {
	data := make([]byte, 16000*2*2) // one second, 16 kHz, stereo, s16le
	fixture := waveFixture(16000, 2, 16, data)
	got, err := ValidateWAV(context.Background(), bytes.NewReader(fixture), int64(len(fixture)), defaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	if got.MIMEType != "audio/wav" || got.Container != "riff-wav" || got.Codec != "pcm_s16le" ||
		got.SampleRate != 16000 || got.Channels != 2 || got.Duration != time.Second || got.DataBytes != int64(len(data)) {
		t.Fatalf("unexpected metadata: %+v", got)
	}
}

func TestValidateWAVSupportsDeclaredPCMDepths(t *testing.T) {
	for _, bits := range []uint16{16, 24, 32} {
		block := int(bits / 8)
		fixture := waveFixture(48000, 1, bits, make([]byte, block*480))
		got, err := ValidateWAV(context.Background(), bytes.NewReader(fixture), int64(len(fixture)), defaultLimits())
		if err != nil {
			t.Fatalf("bits %d: %v", bits, err)
		}
		if got.Duration != 10*time.Millisecond {
			t.Fatalf("bits %d: duration %s", bits, got.Duration)
		}
	}
}

func TestValidateWAVRejectsMalformedTruncatedAndUnsupported(t *testing.T) {
	valid := waveFixture(16000, 1, 16, make([]byte, 320))
	cases := []struct {
		name string
		data []byte
		want error
	}{
		{name: "truncated", data: valid[:len(valid)-1], want: ErrMalformed},
		{name: "wrong container", data: []byte("not audio"), want: ErrMalformed},
		{name: "unsupported format", data: waveFixture(16000, 1, 8, make([]byte, 160)), want: ErrUnsupported},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ValidateWAV(context.Background(), bytes.NewReader(tc.data), int64(len(tc.data)), defaultLimits())
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

func TestValidateWAVRejectsOversizeMetadataAndDuration(t *testing.T) {
	fixture := waveFixture(16000, 1, 16, make([]byte, 32000))
	limits := defaultLimits()
	limits.MaxBytes = int64(len(fixture) - 1)
	if _, err := ValidateWAV(context.Background(), bytes.NewReader(fixture), int64(len(fixture)), limits); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("got %v, want ErrTooLarge", err)
	}
	limits = defaultLimits()
	limits.MaxMetadataBytes = 15
	if _, err := ValidateWAV(context.Background(), bytes.NewReader(fixture), int64(len(fixture)), limits); !errors.Is(err, ErrMetadataTooLarge) {
		t.Fatalf("got %v, want ErrMetadataTooLarge", err)
	}
	limits = defaultLimits()
	limits.MaxDuration = 500 * time.Millisecond
	if _, err := ValidateWAV(context.Background(), bytes.NewReader(fixture), int64(len(fixture)), limits); !errors.Is(err, ErrDurationExceeded) {
		t.Fatalf("got %v, want ErrDurationExceeded", err)
	}
}

func TestValidateWAVHonorsCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	fixture := waveFixture(16000, 1, 16, make([]byte, 320))
	if _, err := ValidateWAV(ctx, bytes.NewReader(fixture), int64(len(fixture)), defaultLimits()); err == nil {
		t.Fatal("expected cancelled context")
	}
}
