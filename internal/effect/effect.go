// Package effect hosts playbackEffect modules without WASI or host imports.
package effect

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

// Samples is one hop of 1024 interleaved stereo frames.
const Samples = 2048

type Module struct {
	ID   string
	Code []byte
}

type Processor struct {
	ID             string
	runtime        wazero.Runtime
	mem            api.Memory
	ptr            uint32
	process, reset api.Function
	rate           uint64
}

func Open(m Module, rate int) (*Processor, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	rt := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfig().WithMemoryLimitPages(128).WithCloseOnContextDone(true))
	ok := false
	defer func() {
		if !ok {
			rt.Close(context.Background())
		}
	}()
	mod, err := rt.InstantiateWithConfig(ctx, m.Code, wazero.NewModuleConfig().WithStartFunctions())
	if err != nil {
		return nil, err
	}
	p := &Processor{ID: m.ID, runtime: rt, rate: uint64(rate), process: mod.ExportedFunction("process"), reset: mod.ExportedFunction("reset"), mem: mod.ExportedMemory("memory")}
	buf := mod.ExportedFunction("buffer")
	if buf == nil || p.process == nil || p.reset == nil || p.mem == nil {
		return nil, fmt.Errorf("missing effect ABI export")
	}
	i32 := []api.ValueType{api.ValueTypeI32}
	if len(buf.Definition().ParamTypes()) != 0 || !slices.Equal(buf.Definition().ResultTypes(), i32) ||
		!slices.Equal(p.reset.Definition().ParamTypes(), i32) || len(p.reset.Definition().ResultTypes()) != 0 ||
		len(p.process.Definition().ParamTypes()) != 0 || len(p.process.Definition().ResultTypes()) != 0 {
		return nil, fmt.Errorf("invalid effect ABI signature")
	}
	addr, err := buf.Call(ctx)
	if err != nil || len(addr) != 1 || addr[0] > math.MaxUint32 {
		return nil, fmt.Errorf("invalid effect buffer")
	}
	p.ptr = uint32(addr[0])
	if _, ok := p.mem.Read(p.ptr, Samples*8); !ok {
		return nil, fmt.Errorf("effect buffer out of bounds")
	}
	if err := p.Reset(); err != nil {
		return nil, err
	}
	ok = true
	return p, nil
}

func (p *Processor) Reset() error {
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_, err := p.reset.Call(ctx, p.rate)
	return err
}

// Apply processes the first hop with one hop of lookahead. A trap leaves input intact.
func (p *Processor) Apply(samples []float32) error {
	return p.ApplyMix(samples, 0, 0)
}

// ApplyMix blends the aligned input back into the output. Changes ramp across
// one hop with the same coefficient for both channels of a frame.
func (p *Processor) ApplyMix(samples []float32, from, to float32) error {
	b, ok := p.mem.Read(p.ptr, uint32(4*len(samples)))
	if !ok {
		return fmt.Errorf("invalid effect buffer")
	}
	for i, v := range samples {
		binary.LittleEndian.PutUint32(b[i*4:], math.Float32bits(v))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := p.process.Call(ctx); err != nil {
		return err
	}
	b, ok = p.mem.Read(p.ptr, Samples*4)
	if !ok {
		return fmt.Errorf("invalid output buffer")
	}
	for i := range Samples {
		bits := binary.LittleEndian.Uint32(b[i*4:])
		if bits&0x7f800000 == 0x7f800000 {
			return fmt.Errorf("non-finite effect output")
		}
	}
	if from == 1 && to == 1 {
		return nil
	}
	for i := range Samples {
		wet := math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
		dry := from + (to-from)*float32(i/2+1)/(Samples/2)
		samples[i] = wet*(1-dry) + samples[i]*dry
	}
	return nil
}

func (p *Processor) Close() { p.runtime.Close(context.Background()) }
