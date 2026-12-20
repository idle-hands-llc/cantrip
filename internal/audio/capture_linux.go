//go:build linux

package audio

import (
	"fmt"
	"os/exec"
)

func StartCapture(sampleRate int) (CaptureStream, error) {
	if sampleRate <= 0 {
		sampleRate = 16000
	}
	cmd := exec.Command(
		"parec",
		"--format=s16le",
		fmt.Sprintf("--rate=%d", sampleRate),
		"--channels=1",
		"--latency-msec=20",
	)
	return startExecStream(cmd)
}

func playWAVFile(path string) {
	cmd := exec.Command("paplay", "--volume=28000", path)
	_ = cmd.Start()
	go func() { _ = cmd.Wait() }()
}
