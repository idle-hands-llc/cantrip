package audio

import (
	"bytes"
	"encoding/binary"
	"slices"
	"testing"
)

func TestSplitRecordedWAVBoundsAndConservesSamples(t *testing.T) {
	const rate = 16000
	for _, tc := range []struct {
		name      string
		cap, rate int
		samples   int
		want      []int
	}{
		{"default below", 60, rate, 60*rate - 1, []int{60*rate - 1}},
		{"default at", 60, rate, 60 * rate, []int{60 * rate}},
		{"default above", 60, rate, 60*rate + 1, []int{55*rate + 1, 5 * rate}},
		{"override below", 30, rate, 30*rate - 1, []int{30*rate - 1}},
		{"override at", 30, rate, 30 * rate, []int{30 * rate}},
		{"override above", 30, rate, 30*rate + 1, []int{25*rate + 1, 5 * rate}},
		{"minimum", 10, rate, 10*rate + 1, []int{5*rate + 1, 5 * rate}},
		{"exact multiple", 30, rate, 90 * rate, []int{30 * rate, 30 * rate, 30 * rate}},
		{"141.52 seconds with fractional tail", 60, rate, 141*rate + 52*rate/100, []int{60 * rate, 60 * rate, 21*rate + 52*rate/100}},
		{"irregular end and rate", 30, 11025, 71*11025 + 17, []int{30 * 11025, 30 * 11025, 11*11025 + 17}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pcm := splitTestPCM(tc.samples)
			// A final sample outside the 20 ms grid must still make the trip.
			binary.LittleEndian.PutUint16(pcm[len(pcm)-2:], 3210)
			wav := EncodeWAV(pcm, tc.rate)
			if got := checkWAVChunks(t, wav, tc.cap, tc.rate); !slices.Equal(got, tc.want) {
				t.Fatalf("piece lengths in samples = %v; want %v", got, tc.want)
			}
		})
	}
}

func TestSplitRecordedWAVPrefersEligiblePauses(t *testing.T) {
	const rate = 16000
	for _, tc := range []struct {
		name    string
		ms      int
		pauses  [][2]int // Absolute milliseconds.
		wantCut int      // Absolute milliseconds.
		pieces  int
	}{
		{"latest eligible pause", 70000, [][2]int{{24600, 25000}, {28000, 28400}, {29000, 29100}}, 28200, 3},
		{"late pause violates tail", 31000, [][2]int{{24800, 25200}, {27400, 29400}}, 25000, 2},
		{"remainder just over cap", 55020, [][2]int{{24800, 25200}}, 25000, 3},
		{"pause takes precedence at exact multiple", 60000, [][2]int{{24800, 25200}}, 25000, 3},
		{"minimum eligible run", 40000, [][2]int{{28000, 28200}}, 28100, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pcm := splitTestPCM(tc.ms * rate / 1000)
			for _, pause := range tc.pauses {
				clear(pcm[pause[0]*rate/1000*2 : pause[1]*rate/1000*2])
			}
			got := checkWAVChunks(t, EncodeWAV(pcm, rate), 30, rate)
			if len(got) != tc.pieces || got[0] != tc.wantCut*rate/1000 {
				t.Fatalf("piece lengths in samples = %v; want %d pieces with first cut at %d ms", got, tc.pieces, tc.wantCut)
			}
		})
	}
}

func TestSplitRecordedWAVChoosesLowestEnergyWithoutAnEligiblePause(t *testing.T) {
	const rate = 8000
	pcm := splitTestPCM(45 * rate)
	clear(pcm[28*rate*2 : (28*rate+rate/20)*2]) // 50 ms, too brief to qualify as a run.
	got := checkWAVChunks(t, EncodeWAV(pcm, rate), 30, rate)
	if cut := got[0]; cut < 28*rate || cut > 28*rate+rate/20 {
		t.Fatalf("cut at %d samples; want the lowest-energy frame near 28 s", cut)
	}
}

func TestSplitRecordedWAVSharesDurationValidation(t *testing.T) {
	valid := EncodeWAV(make([]byte, 320), 16000)
	cases := map[string][]byte{
		"headerless": make([]byte, len(valid)),
		"empty PCM":  EncodeWAV(nil, 16000),
		"odd PCM":    EncodeWAV([]byte{0}, 16000),
		"zero rate":  EncodeWAV(make([]byte, 320), 0),
		"truncated":  valid[:len(valid)-2],
		"stereo":     bytes.Clone(valid),
	}
	cases["stereo"][22] = 2
	for name, wav := range cases {
		t.Run(name, func(t *testing.T) {
			if _, ok := RecordedWAVDuration(wav); ok {
				t.Error("invalid WAV reported a duration")
			}
			if _, err := SplitRecordedWAV(wav, 60, 0.012); err == nil {
				t.Error("invalid WAV was accepted for splitting")
			}
		})
	}
}

func splitTestPCM(samples int) []byte {
	pcm := make([]byte, samples*2)
	for i := range samples {
		// Vary sample bytes without producing energy differences between frames.
		v := int16(3000)
		if i%7 < 3 {
			v = -v
		}
		binary.LittleEndian.PutUint16(pcm[i*2:], uint16(v))
	}
	return pcm
}

func checkWAVChunks(t *testing.T, wav []byte, limit, rate int) []int {
	t.Helper()
	const header = 44
	pieces, err := SplitRecordedWAV(wav, limit, 0.012)
	if err != nil {
		t.Fatal(err)
	}
	var lengths []int
	for range 2 {
		var sizes []int
		off := header
		for piece := range pieces {
			_, valid := RecordedWAVDuration(piece)
			if !valid || int(binary.LittleEndian.Uint32(piece[24:28])) != rate {
				t.Fatal("piece has an invalid WAV header or a changed sample rate")
			}
			pcm := piece[header:]
			n := len(pcm) / 2
			if n > limit*rate || (len(wav)-header > limit*rate*2 && n < 5*rate) {
				t.Fatalf("piece length out of bounds: %d samples", n)
			}
			if off+len(pcm) > len(wav) || !bytes.Equal(pcm, wav[off:off+len(pcm)]) {
				t.Fatalf("piece changed samples at byte offset %d", off)
			}
			off += len(pcm)
			sizes = append(sizes, n)
			if len(wav)-header <= limit*rate*2 && !bytes.Equal(piece, wav) {
				t.Fatal("take at or below cap changed")
			}
		}
		if off != len(wav) {
			t.Fatalf("pieces ended at byte %d of %d", off, len(wav))
		}
		if lengths != nil && !slices.Equal(lengths, sizes) {
			t.Fatalf("pieces changed between iterations: %v then %v", lengths, sizes)
		}
		lengths = sizes
	}
	return lengths
}
