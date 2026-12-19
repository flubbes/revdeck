// Package sound plays a subtle chime when a new pull request appears.
package sound

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

const (
	sampleRate   = 44100
	chimeVersion = "v1"
	chimePeak    = 0.30
	chimeName    = "new-pr-" + chimeVersion + ".wav"
)

// The two notes form an ascending perfect fifth (E5, B5). Short attacks,
// decaying harmonics and low gain keep the chime soft and unobtrusive.
var chimeNotes = []struct {
	freq, start, gain float64
}{
	{freq: 659.255, start: 0, gain: 1},        // E5
	{freq: 987.767, start: 0.135, gain: 0.86}, // B5
}

var chimePartials = []struct {
	multiple, gain, decay float64
}{
	{multiple: 1, gain: 1, decay: 0.115},
	{multiple: 2, gain: 0.18, decay: 0.075},
	{multiple: 3, gain: 0.05, decay: 0.045},
}

var chimeWAV = renderChime()

func renderChime() []byte {
	const (
		duration = 0.72
		attack   = 0.005
		release  = 0.025
	)
	total := int(duration * sampleRate)
	samples := make([]float64, total)
	for index := range samples {
		t := float64(index) / sampleRate
		for _, note := range chimeNotes {
			local := t - note.start
			if local < 0 {
				continue
			}
			envelope := 1.0
			if local < attack {
				envelope = 0.5 - 0.5*math.Cos(math.Pi*local/attack)
			}
			if remaining := duration - t; remaining < release {
				envelope *= 0.5 - 0.5*math.Cos(math.Pi*remaining/release)
			}
			var tone float64
			for _, partial := range chimePartials {
				tone += partial.gain * math.Exp(-local/partial.decay) * math.Sin(2*math.Pi*note.freq*partial.multiple*local)
			}
			samples[index] += note.gain * envelope * tone
		}
	}
	peak := 0.0
	for _, sample := range samples {
		peak = max(peak, math.Abs(sample))
	}
	pcm := make([]int16, total)
	for index, sample := range samples {
		pcm[index] = int16(math.Round(sample / peak * chimePeak * math.MaxInt16))
	}
	return encodeWAV(pcm)
}

func encodeWAV(pcm []int16) []byte {
	dataSize := len(pcm) * 2
	out := make([]byte, 44+dataSize)
	copy(out[0:4], "RIFF")
	binary.LittleEndian.PutUint32(out[4:8], uint32(36+dataSize))
	copy(out[8:12], "WAVE")
	copy(out[12:16], "fmt ")
	binary.LittleEndian.PutUint32(out[16:20], 16)
	binary.LittleEndian.PutUint16(out[20:22], 1)
	binary.LittleEndian.PutUint16(out[22:24], 1)
	binary.LittleEndian.PutUint32(out[24:28], sampleRate)
	binary.LittleEndian.PutUint32(out[28:32], sampleRate*2)
	binary.LittleEndian.PutUint16(out[32:34], 2)
	binary.LittleEndian.PutUint16(out[34:36], 16)
	copy(out[36:40], "data")
	binary.LittleEndian.PutUint32(out[40:44], uint32(dataSize))
	for index, sample := range pcm {
		binary.LittleEndian.PutUint16(out[44+index*2:], uint16(sample))
	}
	return out
}

// Play starts the chime asynchronously. Setup errors are returned so the
// board can show them; a failed player process must not interrupt the board.
func Play() error {
	path, err := chimeFile()
	if err != nil {
		return fmt.Errorf("write chime: %w", err)
	}
	player, ok := findPlayer(path)
	if !ok {
		return errors.New("no audio player found")
	}
	cmd := exec.Command(player.program, player.args...)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start %s: %w", filepath.Base(player.program), err)
	}
	go func() {
		_ = cmd.Wait()
	}()
	return nil
}

func chimeFile() (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return ensureChime(filepath.Join(dir, "revdeck"))
}

func ensureChime(dir string) (string, error) {
	path := filepath.Join(dir, chimeName)
	if info, err := os.Stat(path); err == nil && info.Size() == int64(len(chimeWAV)) {
		return path, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, "new-pr-*.wav")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(chimeWAV); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return "", err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return "", err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return "", err
	}
	return path, nil
}

type playerCommand struct {
	program string
	args    []string
}

func findPlayer(path string) (playerCommand, bool) {
	switch runtime.GOOS {
	case "darwin":
		if program, err := exec.LookPath("afplay"); err == nil {
			return playerCommand{program: program, args: []string{path}}, true
		}
	case "linux":
		for _, candidate := range []struct {
			name string
			args []string
		}{
			{name: "paplay", args: []string{path}},
			{name: "pw-play", args: []string{path}},
			{name: "aplay", args: []string{"-q", path}},
		} {
			if program, err := exec.LookPath(candidate.name); err == nil {
				return playerCommand{program: program, args: candidate.args}, true
			}
		}
	}
	return playerCommand{}, false
}
