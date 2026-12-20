package audio

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"slices"
)

const WaveSamples = 32

var (
	voiceBandFreqs = [4]float64{180.0, 520.0, 1450.0, 3400.0}
	voiceBandGains = [4]float64{7.5, 9.2, 12.5, 16.0}
)

// Frame holds the normalized RMS level, 4 Goertzel voice-band energies [0..1],
// and a 32-sample rising-zero-crossing-triggered waveform in [-1..1].
type Frame struct {
	Level float64
	Bands [4]float64
	Wave  [WaveSamples]float64
}

// StreamAnalyzer tracks an adaptive speech loudness ceiling across consecutive
// audio chunks so conversational speech uses the full visual dynamic range.
type StreamAnalyzer struct {
	autoCeiling float64
}

func NewStreamAnalyzer() *StreamAnalyzer {
	return &StreamAnalyzer{autoCeiling: 0.095}
}

// Analyze computes level, 4 voice bands, and a zero-crossing-triggered waveform
// using an adaptive speech ceiling.
func (a *StreamAnalyzer) Analyze(chunk []byte, sampleRate int, noiseFloor float64) Frame {
	count := len(chunk) / 2
	if count == 0 || sampleRate <= 0 {
		return Frame{}
	}
	if a.autoCeiling <= 0 {
		a.autoCeiling = 0.095
	}
	dt := float64(count) / float64(sampleRate)

	rms := pcmRMS(chunk)
	if rms <= noiseFloor {
		// Gently relax back toward conversational default during pauses.
		a.autoCeiling += (0.095 - a.autoCeiling) * math.Min(1.0, dt*0.35)
		return Frame{}
	}

	targetCeil := math.Max(0.055, math.Min(0.20, rms*1.45))
	rate := 0.22
	if targetCeil > a.autoCeiling {
		rate = 2.5
	}
	a.autoCeiling += (targetCeil - a.autoCeiling) * math.Min(1.0, dt*rate)
	return voiceFrame(chunk, sampleRate, rms, noiseFloor, a.autoCeiling)
}

func voiceFrame(chunk []byte, sampleRate int, rms, noiseFloor, ceiling float64) Frame {
	count := len(chunk) / 2
	norm := make([]float64, count)
	for i := range norm {
		s := int16(binary.LittleEndian.Uint16(chunk[i*2 : i*2+2]))
		norm[i] = float64(s) / 32768.0
	}
	denom := math.Max(ceiling-noiseFloor, 0.01)
	scaled := math.Max(0, (rms-noiseFloor)/denom)
	level := math.Min(1.0, math.Pow(scaled, 0.58))

	var bands [4]float64
	invCount := 1.0 / float64(count)
	for b := 0; b < 4; b++ {
		omega := 2.0 * math.Pi * voiceBandFreqs[b] / float64(sampleRate)
		coeff := 2.0 * math.Cos(omega)
		var s0, s1, s2 float64
		for _, x := range norm {
			s0 = x + coeff*s1 - s2
			s2 = s1
			s1 = s0
		}
		power := math.Max(0, s1*s1+s2*s2-coeff*s1*s2)
		mag := math.Sqrt(power) * invCount
		val := math.Min(1.0, mag*voiceBandGains[b])
		bands[b] = math.Min(1.0, math.Pow(val, 0.62))
	}

	// Extract a rising zero-crossing-triggered ~11.5ms window into WaveSamples points.
	var wave [WaveSamples]float64
	winSamples := min(count, max(WaveSamples, sampleRate*115/10000))
	trig := 0
	for i := 1; i+winSamples <= count; i++ {
		if norm[i-1] <= 0 && norm[i] > 0 && norm[min(i+2, count-1)] > norm[i] {
			trig = i
			break
		}
	}
	waveGain := 0.85 / math.Max(ceiling, 0.04)
	stride := float64(winSamples) / float64(WaveSamples)
	for k := 0; k < WaveSamples; k++ {
		idx := min(count-1, trig+int(float64(k)*stride))
		wave[k] = math.Round(math.Tanh(norm[idx]*waveGain)*1000.0) / 1000.0
	}

	return Frame{
		Level: math.Round(level*10000.0) / 10000.0,
		Bands: bands,
		Wave:  wave,
	}
}

const speechFrameMS = 20

func pcmRMS(pcm []byte) float64 {
	n := len(pcm) / 2
	var sumSq float64
	for i := range n {
		s := int16(binary.LittleEndian.Uint16(pcm[i*2 : i*2+2]))
		v := float64(s) / 32768.0
		sumSq += v * v
	}
	return math.Sqrt(sumSq / float64(n))
}

func speechThreshold(noiseFloor float64) float64 {
	return math.Max(noiseFloor*1.35, 0.014)
}

// TrimSilence returns nil unless a 20 ms frame reaches the speech threshold
// max(noiseFloor*1.35, 0.014). It measures leadMs and tailMs from the first
// and last frames that reach the speech threshold or belong to a run of at
// least three consecutive frames reaching the edge threshold. The edge
// threshold is twice the take's 10th-percentile frame RMS, clamped between
// 0.004 and the speech threshold. Pads are rounded down to whole frames
// with a minimum of one frame.
func TrimSilence(pcm []byte, sampleRate int, noiseFloor float64, leadMs, tailMs int) []byte {
	frameBytes := max(1, sampleRate*speechFrameMS/1000) * 2
	nFrames := len(pcm) / frameBytes
	if nFrames == 0 {
		return nil
	}
	threshold := speechThreshold(noiseFloor)
	frameRMS := make([]float64, nFrames)
	hasSpeech := false
	for f := range frameRMS {
		rms := pcmRMS(pcm[f*frameBytes : (f+1)*frameBytes])
		frameRMS[f] = rms
		hasSpeech = hasSpeech || rms >= threshold
	}
	if !hasSpeech {
		return nil
	}

	sortedRMS := slices.Clone(frameRMS)
	slices.Sort(sortedRMS)
	p10 := sortedRMS[(nFrames-1)/10] // Zero-based nearest rank.
	edge := min(threshold, max(0.004, 2*p10))
	const minEdgeFrames = 3
	first, last := -1, -1
	runFrames := 0
	for f, rms := range frameRMS {
		if rms < edge {
			runFrames = 0
			continue
		}
		runFrames++
		start := f
		if runFrames >= minEdgeFrames {
			start = f - runFrames + 1
		} else if rms < threshold {
			continue
		}
		if first < 0 || start < first {
			first = start
		}
		last = f
	}
	startF := max(0, first-max(1, leadMs/speechFrameMS))
	endF := min(nFrames, last+max(1, tailMs/speechFrameMS)+1)
	out := make([]byte, (endF-startF)*frameBytes)
	copy(out, pcm[startF*frameBytes:endF*frameBytes])
	return out
}

// EncodeWAV wraps raw mono 16-bit signed little-endian PCM in a RIFF/WAVE container.
func EncodeWAV(pcm []byte, sampleRate int) []byte {
	buf := wavHeader(len(pcm), sampleRate)
	buf.Write(pcm)
	return buf.Bytes()
}

// RecordedWAVDuration checks for the exact format produced by EncodeWAV.
func RecordedWAVDuration(wav []byte) (seconds float64, ok bool) {
	pcm, rate, ok := recordedWAVPCM(wav)
	if !ok {
		return 0, false
	}
	return float64(len(pcm)/2) / float64(rate), true
}

func recordedWAVPCM(wav []byte) (pcm []byte, rate int, ok bool) {
	const headerLen = 44
	pcmLen := len(wav) - headerLen
	if pcmLen <= 0 || pcmLen%2 != 0 {
		return nil, 0, false
	}
	rate = int(binary.LittleEndian.Uint32(wav[24:28]))
	if rate <= 0 {
		return nil, 0, false
	}
	header := wavHeader(pcmLen, rate)
	if !bytes.Equal(wav[:headerLen], header.Bytes()) {
		return nil, 0, false
	}
	return wav[headerLen:], rate, true
}

func wavHeader(pcmLen, sampleRate int) *bytes.Buffer {
	buf := new(bytes.Buffer)
	dataLen := uint32(pcmLen)
	byteRate := uint32(sampleRate * 2)

	buf.WriteString("RIFF")
	_ = binary.Write(buf, binary.LittleEndian, uint32(36)+dataLen)
	buf.WriteString("WAVE")
	buf.WriteString("fmt ")
	_ = binary.Write(buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(buf, binary.LittleEndian, uint16(1)) // PCM
	_ = binary.Write(buf, binary.LittleEndian, uint16(1)) // mono
	_ = binary.Write(buf, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(buf, binary.LittleEndian, byteRate)
	_ = binary.Write(buf, binary.LittleEndian, uint16(2)) // block align
	_ = binary.Write(buf, binary.LittleEndian, uint16(16))
	buf.WriteString("data")
	_ = binary.Write(buf, binary.LittleEndian, dataLen)
	return buf
}

type cueNote struct {
	freq, start, dur, amp float64
}

// SynthCueWAV generates a start, stop, or error cue.
func SynthCueWAV(kind string) []byte {
	const sr = 24000
	var notes []cueNote
	switch kind {
	case "start":
		notes = []cueNote{{587.33, 0.0, 0.045, 0.18}, {880.00, 0.030, 0.060, 0.16}}
	case "stop":
		notes = []cueNote{{659.25, 0.0, 0.045, 0.15}, {493.88, 0.028, 0.055, 0.14}}
	case "error":
		notes = []cueNote{{240.00, 0.0, 0.075, 0.16}}
	default:
		return nil
	}
	totalSec := 0.05
	for _, n := range notes {
		if end := n.start + n.dur; end > totalSec {
			totalSec = end
		}
	}
	totalSec += 0.01
	nSamples := int(float64(sr) * totalSec)
	mix := make([]float64, nSamples)
	for _, note := range notes {
		i0 := int(note.start * sr)
		length := int(note.dur * sr)
		for k := 0; k < length; k++ {
			idx := i0 + k
			if idx >= nSamples {
				break
			}
			frac := float64(k) / float64(max(length-1, 1))
			env := math.Sin(math.Pi*math.Min(frac*2.2, 0.5)) * math.Exp(-3.2*frac)
			t := float64(k) / float64(sr)
			mix[idx] += note.amp * env * (math.Sin(2*math.Pi*note.freq*t) + 0.15*math.Sin(4*math.Pi*note.freq*t))
		}
	}
	pcm := make([]byte, nSamples*2)
	for i, v := range mix {
		s := int16(math.Max(-32767, math.Min(32767, v*32767)))
		binary.LittleEndian.PutUint16(pcm[i*2:i*2+2], uint16(s))
	}
	return EncodeWAV(pcm, sr)
}

func PlayCue(runtimeDir, kind string, enabled bool) {
	if !enabled {
		return
	}
	cueDir := filepath.Join(runtimeDir, "cantrip-cues")
	_ = os.MkdirAll(cueDir, 0o700)
	cuePath := filepath.Join(cueDir, kind+".wav")
	if _, err := os.Stat(cuePath); err != nil {
		if wav := SynthCueWAV(kind); len(wav) > 0 {
			_ = os.WriteFile(cuePath, wav, 0o600)
		}
	}
	playWAVFile(cuePath)
}
