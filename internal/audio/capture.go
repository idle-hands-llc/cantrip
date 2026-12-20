package audio

import "io"

// CaptureStream yields raw mono 16-bit signed little-endian PCM bytes at the requested sample rate.
type CaptureStream interface {
	io.ReadCloser
	// Stop requests a clean shutdown of the underlying capture source.
	Stop()
}
