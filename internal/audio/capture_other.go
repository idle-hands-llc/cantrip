//go:build !linux && !darwin

package audio

import "errors"

func StartCapture(int) (CaptureStream, error) {
	return nil, errors.New("audio capture unsupported on this OS")
}

func playWAVFile(string) {}
