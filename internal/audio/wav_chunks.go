package audio

import (
	"errors"
	"iter"
	"math"
)

const minSplitSeconds = 5

// SplitRecordedWAV plans cuts once and returns a repeatable sequence that encodes
// one piece at a time. A recording that fits the limit is yielded unchanged.
func SplitRecordedWAV(wav []byte, chunkSeconds int, noiseFloor float64) (iter.Seq[[]byte], error) {
	pcm, rate, ok := recordedWAVPCM(wav)
	if !ok {
		return nil, errors.New("invalid recording WAV")
	}
	if chunkSeconds < 2*minSplitSeconds {
		return nil, errors.New("invalid recognition chunk limit")
	}
	samples := len(pcm) / 2
	if (samples-1)/rate < chunkSeconds {
		return func(yield func([]byte) bool) { yield(wav) }, nil
	}

	limit := chunkSeconds * rate // Safe: the recording has more samples than the limit.
	threshold := speechThreshold(noiseFloor)
	var ends []int
	for start := 0; samples-start > limit; {
		cut := recordingCutSample(pcm[start*2:], rate, limit, threshold)
		start += cut
		ends = append(ends, start)
	}
	ends = append(ends, samples)
	return func(yield func([]byte) bool) {
		start := 0
		for _, end := range ends {
			if !yield(EncodeWAV(pcm[start*2:end*2], rate)) {
				return
			}
			start = end
		}
	}, nil
}

func recordingCutSample(pcm []byte, rate, limit int, threshold float64) int {
	const searchSeconds = 6
	minPiece := minSplitSeconds * rate
	lower := max(minPiece, limit-searchSeconds*rate)
	upper := min(limit, len(pcm)/2-minPiece)
	// Work backwards from the latest allowed cut. Anchor full frames at that
	// bound so equal energy can cut exactly at the cap (or minimum tail).
	best, lowest := upper, math.Inf(1)
	quietEnd, end := 0, upper
	const quietMS = 200
	minQuiet := (quietMS*int64(rate) + 999) / 1000
	for frame := 1; ; frame++ {
		distance := max(int64(frame), int64(frame)*int64(rate)*speechFrameMS/1000)
		if distance > int64(upper-lower) {
			break
		}
		start := upper - int(distance)
		rms := pcmRMS(pcm[start*2 : end*2])
		if rms < lowest {
			best, lowest = end, rms
		}
		if rms < threshold {
			if quietEnd == 0 {
				quietEnd = end
			}
		} else if quietEnd != 0 {
			if int64(quietEnd-end) >= minQuiet {
				break
			}
			quietEnd = 0
		}
		end = start
	}
	if quietEnd != 0 && int64(quietEnd-end) >= minQuiet {
		return end + (quietEnd-end)/2
	}
	return best
}
