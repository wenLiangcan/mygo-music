package player

import (
	"io"
	"math"
	"os"
	"slices"
	"testing"

	"mygo-music/internal/effect"
	"mygo-music/internal/plugin"
)

type sliceDecoder struct {
	stream
	data []float32
	pos  int
}

func (s *sliceDecoder) Read(dst []float32) (int, error) {
	n := copy(dst[:min(len(dst), 246)], s.data[s.pos:])
	s.pos += n
	if s.pos == len(s.data) {
		return n, io.EOF
	}
	return n, nil
}
func (s *sliceDecoder) SetPosition(f int64) error { s.pos = int(f) * 2; return nil }
func (s *sliceDecoder) Close() error              { return nil }

// A real installed effect preserves the stereo difference and final partial hop,
// reduces a centered foreground, and gives a fresh result after seeking.
func TestKaraokeStream(t *testing.T) {
	plugin, err := plugin.Load("../../examples/karaoke", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := effect.Module{ID: "karaoke", Code: plugin.PlaybackEffect()}
	proc, err := effect.Open(m, 44100)
	if err != nil {
		t.Fatal(err)
	}
	data := make([]float32, 2*(44100+17))
	for i := 0; i < len(data)/2; i++ {
		mid := float32(0.3 * math.Sin(2*math.Pi*float64(i)*(420+float64(i)*0.005)/44100))
		side := float32(0.15 * math.Cos(2*math.Pi*float64(i)*200/44100))
		data[2*i], data[2*i+1] = mid+side, mid-side
	}
	s := &effectStream{stream: &sliceDecoder{data: data}, processor: proc}
	defer s.Close()
	read := func() []float32 {
		var got []float32
		var block [330]float32
		for {
			n, err := s.Read(block[:])
			got = append(got, block[:n]...)
			if err == io.EOF {
				break
			}
			if err != nil || n == 0 {
				t.Fatalf("read %d, %v", n, err)
			}
		}
		return got
	}
	got := read()
	if len(got) != len(data) {
		t.Fatalf("length %d want %d", len(got), len(data))
	}
	var dry, wet float64
	for i := 0; i < len(got); i += 2 {
		if math.Abs(float64((got[i]-got[i+1])-(data[i]-data[i+1]))) > 1e-6 {
			t.Fatalf("stereo difference changed at %d", i)
		}
		dry += math.Pow(float64(data[i]+data[i+1]), 2)
		wet += math.Pow(float64(got[i]+got[i+1]), 2)
	}
	if wet/dry > 0.25 {
		t.Fatalf("foreground power ratio %.3f", wet/dry)
	}
	if err := s.SetPosition(0); err != nil {
		t.Fatal(err)
	}
	if again := read(); !slices.Equal(got, again) {
		t.Fatal("seek retained previous model or buffered audio")
	}
}

// BenchmarkKaraoke measures the installed WASM model, PCM copies and call deadline.
func BenchmarkKaraoke(b *testing.B) {
	code, err := os.ReadFile("../../examples/karaoke/karaoke.wasm")
	if err != nil {
		b.Fatal(err)
	}
	p, err := effect.Open(effect.Module{ID: "karaoke", Code: code}, 44100)
	if err != nil {
		b.Fatal(err)
	}
	defer p.Close()
	input := make([]float32, effect.Samples*2)
	for i := range input {
		input[i] = float32(math.Cos(float64(i) * 0.25))
	}
	block := make([]float32, len(input))
	for i := 0; i < 512; i++ {
		copy(block, input)
		if err := p.Apply(block); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		copy(block, input)
		if err := p.Apply(block); err != nil {
			b.Fatal(err)
		}
	}
}
