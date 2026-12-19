package sound

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestChimeWAVFormatAndLevels(t *testing.T) {
	wav := renderChime()
	if len(wav) <= 44 {
		t.Fatalf("WAV too short: %d bytes", len(wav))
	}
	if string(wav[0:4]) != "RIFF" || string(wav[8:12]) != "WAVE" || string(wav[12:16]) != "fmt " || string(wav[36:40]) != "data" {
		t.Fatalf("unexpected WAV chunks")
	}
	if got := binary.LittleEndian.Uint32(wav[4:8]); int(got) != len(wav)-8 {
		t.Fatalf("RIFF size = %d, want %d", got, len(wav)-8)
	}
	if format := binary.LittleEndian.Uint16(wav[20:22]); format != 1 {
		t.Fatalf("format = %d, want PCM", format)
	}
	if channels := binary.LittleEndian.Uint16(wav[22:24]); channels != 1 {
		t.Fatalf("channels = %d, want mono", channels)
	}
	if rate := binary.LittleEndian.Uint32(wav[24:28]); rate != sampleRate {
		t.Fatalf("sample rate = %d, want %d", rate, sampleRate)
	}
	if bits := binary.LittleEndian.Uint16(wav[34:36]); bits != 16 {
		t.Fatalf("bits = %d, want 16", bits)
	}
	dataSize := int(binary.LittleEndian.Uint32(wav[40:44]))
	if dataSize != len(wav)-44 {
		t.Fatalf("data size = %d, want %d", dataSize, len(wav)-44)
	}
	samples := dataSize / 2
	duration := float64(samples) / sampleRate
	if duration < 0.6 || duration > 0.9 {
		t.Fatalf("duration = %.3fs, want a short chime", duration)
	}

	peak := 0
	at := func(index int) int {
		sample := int(int16(binary.LittleEndian.Uint16(wav[44+index*2:])))
		if sample < 0 {
			return -sample
		}
		return sample
	}
	for index := range samples {
		peak = max(peak, at(index))
	}
	if level := float64(peak) / math.MaxInt16; level < 0.2 || level > 0.4 {
		t.Fatalf("peak = %d (%.2f full scale), want a subtle non-clipping level", peak, level)
	}
	if at(0) > 1 || at(samples-1) > 1 {
		t.Fatalf("edges do not start and end at silence: first=%d last=%d", at(0), at(samples-1))
	}
}

func TestEnsureChimeCachesAndRepairsFile(t *testing.T) {
	dir := t.TempDir()
	path, err := ensureChime(dir)
	if err != nil {
		t.Fatalf("ensureChime: %v", err)
	}
	if filepath.Base(path) != chimeName {
		t.Fatalf("path = %q, want base %q", path, chimeName)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read chime: %v", err)
	}
	if !bytes.Equal(data, chimeWAV) {
		t.Fatalf("written chime differs from rendered WAV")
	}
	again, err := ensureChime(dir)
	if err != nil || again != path {
		t.Fatalf("second ensureChime = %q, %v; want %q", again, err, path)
	}
	if err := os.WriteFile(path, []byte("stale"), 0o600); err != nil {
		t.Fatalf("corrupt chime: %v", err)
	}
	if _, err := ensureChime(dir); err != nil {
		t.Fatalf("repair chime: %v", err)
	}
	data, err = os.ReadFile(path)
	if err != nil || !bytes.Equal(data, chimeWAV) {
		t.Fatalf("stale chime was not rewritten: %v", err)
	}
}
