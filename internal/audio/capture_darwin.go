//go:build darwin

package audio

import (
	"errors"
	"fmt"
	"os/exec"

	"github.com/idle-hands-llc/cantrip/internal/platform"
)

// StartCapture streams mono s16le PCM from the native Cantrip.app CoreAudio socket when running.
// If no host is listening (missing or stale socket / ECONNREFUSED), it falls back to sox/rec or
// ffmpeg (avfoundation) for headless CLI usage; post-connect/handshake errors are returned directly.
func StartCapture(sampleRate int) (CaptureStream, error) {
	if sampleRate <= 0 {
		sampleRate = 16000
	}

	sockPath, err := platform.RuntimeSocketPath("CANTRIP_AUDIO_SOCK", "cantrip-audio.sock")
	if err != nil {
		return nil, err
	}
	stream, sockErr := StartSocketCapture(sockPath, sampleRate)
	if sockErr == nil {
		return stream, nil
	}
	if !platform.IsHostAbsentErr(sockErr) {
		return nil, sockErr
	}

	if recBin, err := exec.LookPath("rec"); err == nil {
		cmd := exec.Command(recBin, "-q", "-t", "raw", "-r", fmt.Sprintf("%d", sampleRate), "-e", "signed", "-b", "16", "-c", "1", "-")
		if stream, err := startExecStream(cmd); err == nil {
			return stream, nil
		}
	}

	if ffBin, err := exec.LookPath("ffmpeg"); err == nil {
		cmd := exec.Command(
			ffBin, "-loglevel", "quiet",
			"-f", "avfoundation", "-i", ":default",
			"-ac", "1", "-ar", fmt.Sprintf("%d", sampleRate),
			"-f", "s16le", "-",
		)
		if stream, err := startExecStream(cmd); err == nil {
			return stream, nil
		}
	}

	return nil, errors.New("macOS audio capture unavailable: start Cantrip.app (or install sox/ffmpeg for headless CLI capture)")
}

func playWAVFile(path string) {
	cmd := exec.Command("afplay", "-v", "0.45", path)
	_ = cmd.Start()
	go func() { _ = cmd.Wait() }()
}
