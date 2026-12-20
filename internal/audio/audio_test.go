package audio

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"
)

func synthSinePCM(freq float64, n, sr int, amp float64) []byte {
	pcm := make([]byte, n*2)
	for i := 0; i < n; i++ {
		s := int16(amp * math.Sin(2*math.Pi*freq*float64(i)/float64(sr)))
		binary.LittleEndian.PutUint16(pcm[i*2:i*2+2], uint16(s))
	}
	return pcm
}

func TestStreamAnalyzerSeparatesBands(t *testing.T) {
	low := NewStreamAnalyzer().Analyze(synthSinePCM(180, 512, 16000, 12000), 16000, 0.012)
	high := NewStreamAnalyzer().Analyze(synthSinePCM(3400, 512, 16000, 12000), 16000, 0.012)
	if low.Level < 0.5 || high.Level < 0.5 {
		t.Fatalf("expected strong levels, got low=%v high=%v", low.Level, high.Level)
	}
	if argmax(low.Bands) != 0 {
		t.Fatalf("expected low sine to peak band 0, got %v", low.Bands)
	}
	if argmax(high.Bands) != 3 {
		t.Fatalf("expected high sine to peak band 3, got %v", high.Bands)
	}
}

func TestStreamAnalyzerProducesTriggeredWaveAndConversationalRange(t *testing.T) {
	a := NewStreamAnalyzer()
	silence := make([]byte, 512*2)
	if f := a.Analyze(silence, 16000, 0.012); f != (Frame{}) {
		t.Fatalf("expected zero frame for silence, got level=%v", f.Level)
	}

	// Normal conversational speech RMS (~0.045 -> amp ~2100) should reach strong visual range
	// and lock the waveform start to a rising zero-crossing.
	speech := synthSinePCM(220, 512, 16000, 2100)
	f := a.Analyze(speech, 16000, 0.012)
	if f.Level < 0.45 {
		t.Fatalf("expected conversational speech level >= 0.45, got %v", f.Level)
	}
	if f.Wave[0] <= 0 || f.Wave[1] <= f.Wave[0] {
		t.Fatalf("expected rising zero-crossing trigger at wave start, got w[0]=%v w[1]=%v", f.Wave[0], f.Wave[1])
	}
	var maxAbs float64
	for _, v := range f.Wave {
		if v < -1 || v > 1 {
			t.Fatalf("wave sample out of [-1..1]: %v", v)
		}
		if math.Abs(v) > maxAbs {
			maxAbs = math.Abs(v)
		}
	}
	if maxAbs < 0.3 {
		t.Fatalf("expected visible waveform deflection for conversational speech, got peak=%v", maxAbs)
	}
}

func TestStreamAnalyzerTriggersAtLastFullWaveWindow(t *testing.T) {
	const rate = 16000
	pcm := make([]byte, 512*2)
	// The first positive sample is at 328, leaving exactly the 184 samples
	// needed for an 11.5 ms waveform window.
	copy(pcm[328*2:], synthSinePCM(220, 185, rate, 6000)[2:])
	f := NewStreamAnalyzer().Analyze(pcm, rate, 0.012)
	if f.Level <= 0 || f.Wave[0] <= 0 || f.Wave[1] <= f.Wave[0] {
		t.Fatalf("expected the late rising trigger, got level=%v wave start=%v", f.Level, f.Wave[:2])
	}
}

func TestTrimSilenceAndWAV(t *testing.T) {
	silFrame := make([]byte, 320*2)
	voiceFrame := synthSinePCM(440, 320, 16000, 6000)
	quietFrame := synthSinePCM(440, 320, 16000, 100) // below the speech threshold

	allSil := bytes.Repeat(silFrame, 25)
	if trimmed := TrimSilence(allSil, 16000, 0.012, 120, 400); len(trimmed) != 0 {
		t.Fatalf("expected nil for pure silence, got %d bytes", len(trimmed))
	}

	var clip bytes.Buffer
	clip.Write(bytes.Repeat(silFrame, 20))
	clip.Write(bytes.Repeat(voiceFrame, 5))
	clip.Write(bytes.Repeat(silFrame, 15)) // 300 ms between the last loud frame and the quiet one
	clip.Write(quietFrame)
	clip.Write(bytes.Repeat(silFrame, 9))

	trimmed := TrimSilence(clip.Bytes(), 16000, 0.012, 120, 400)
	want := clip.Bytes()[(20-6)*len(silFrame) : (20+5+20)*len(silFrame)]
	if !bytes.Equal(trimmed, want) {
		t.Fatalf("expected 120 ms of leading silence and a 400 ms tail including the quiet frame; got %d bytes, want %d", len(trimmed), len(want))
	}

	wav := EncodeWAV(trimmed, 16000)
	if string(wav[:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
		t.Fatal("invalid WAV header")
	}
	if len(wav) != 44+len(trimmed) {
		t.Fatalf("unexpected wav len %d != %d", len(wav), 44+len(trimmed))
	}
}

func TestTrimSilenceSpeechEdges(t *testing.T) {
	const (
		rate         = 16000
		frameSamples = 320
		frameBytes   = frameSamples * 2
	)
	silence := make([]byte, frameBytes)
	loud := synthSinePCM(400, frameSamples, rate, 6000)
	soft := synthSinePCM(400, frameSamples, rate, 370)       // RMS ~0.008
	background := synthSinePCM(400, frameSamples, rate, 420) // RMS ~0.009

	t.Run("keeps soft final speech and its tail", func(t *testing.T) {
		pcm := bytes.Join([][]byte{
			bytes.Repeat(silence, 20),
			bytes.Repeat(loud, 5),
			bytes.Repeat(silence, 5),
			bytes.Repeat(soft, 30), // 600 ms
			bytes.Repeat(silence, 30),
		}, nil)
		want := pcm[(20-6)*frameBytes : (20+5+5+30+20)*frameBytes]
		if got := TrimSilence(pcm, rate, 0.012, 120, 400); !bytes.Equal(got, want) {
			t.Fatalf("trimmed to %d frames, want %d with soft speech and 400 ms of tail", len(got)/frameBytes, len(want)/frameBytes)
		}
	})

	t.Run("rejects faint-only takes", func(t *testing.T) {
		pcm := bytes.Join([][]byte{bytes.Repeat(silence, 20), bytes.Repeat(soft, 30), bytes.Repeat(silence, 30)}, nil)
		if got := TrimSilence(pcm, rate, 0.012, 120, 400); got != nil {
			t.Fatalf("expected nil for faint-only take, got %d bytes", len(got))
		}
	})

	t.Run("ignores a lone click after speech", func(t *testing.T) {
		pcm := bytes.Join([][]byte{
			bytes.Repeat(silence, 20),
			bytes.Repeat(loud, 5),
			bytes.Repeat(silence, 100), // 2 s
			bytes.Repeat(soft, 2),      // 40 ms click
			bytes.Repeat(silence, 30),
		}, nil)
		want := pcm[(20-6)*frameBytes : (20+5+20)*frameBytes]
		if got := TrimSilence(pcm, rate, 0.012, 120, 400); !bytes.Equal(got, want) {
			t.Fatalf("trimmed to %d frames, want %d with pads around only the loud speech", len(got)/frameBytes, len(want)/frameBytes)
		}
	})

	t.Run("ignores steady background", func(t *testing.T) {
		pcm := bytes.Join([][]byte{bytes.Repeat(background, 20), bytes.Repeat(loud, 5), bytes.Repeat(background, 30)}, nil)
		want := pcm[(20-6)*frameBytes : (20+5+20)*frameBytes]
		if got := TrimSilence(pcm, rate, 0.012, 120, 400); !bytes.Equal(got, want) {
			t.Fatalf("trimmed to %d frames, want %d with edges around only the loud burst", len(got)/frameBytes, len(want)/frameBytes)
		}
	})
}

func TestSynthCueWAV(t *testing.T) {
	for _, kind := range []string{"start", "stop", "error"} {
		wav := SynthCueWAV(kind)
		if len(wav) < 1000 || string(wav[:4]) != "RIFF" {
			t.Fatalf("invalid cue wav for %q: len=%d", kind, len(wav))
		}
	}
}

func argmax(b [4]float64) int {
	best := 0
	for i := 1; i < 4; i++ {
		if b[i] > b[best] {
			best = i
		}
	}
	return best
}
