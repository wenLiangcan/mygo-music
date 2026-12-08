package player

import (
	"log"
	"sync/atomic"

	"mygo-music/internal/effect"
)

// effectStream stages two hops so every output sample stays on the decoder's
// timeline, including the first and last partial windows of a track.
type effectStream struct {
	stream
	processor               *effect.Processor
	vocalPercent            *atomic.Int32
	previousDry             float32
	failed                  atomic.Bool
	buf                     [2 * effect.Samples]float32
	filled, consumed, ready int
	end                     error
}

func (s *effectStream) disable(err error) {
	log.Printf("bypassing playback effect %s: %v", s.processor.ID, err)
	s.processor.Close()
	s.processor = nil
	s.failed.Store(true)
}

func (s *effectStream) Read(dst []float32) (int, error) {
	if len(dst) == 0 {
		return 0, nil
	}
	if s.consumed == s.ready {
		s.filled = copy(s.buf[:], s.buf[s.ready:s.filled])
		s.consumed, s.ready = 0, 0
		if s.processor == nil && s.filled == 0 && s.end == nil {
			return s.stream.Read(dst)
		}
		for s.filled < len(s.buf) && s.end == nil {
			n, err := s.stream.Read(s.buf[s.filled:])
			s.filled += n
			s.end = err
			if n == 0 && err == nil {
				return 0, nil
			}
		}
		if s.filled == 0 {
			return 0, s.end
		}
		clear(s.buf[s.filled:])
		if s.processor != nil {
			var dry float32
			if s.vocalPercent != nil {
				dry = float32(s.vocalPercent.Load()) / 100
			}
			err := s.processor.ApplyMix(s.buf[:], s.previousDry, dry)
			s.previousDry = dry
			if err != nil {
				s.disable(err)
			}
		}
		s.ready = min(effect.Samples, s.filled)
	}
	n := copy(dst, s.buf[s.consumed:s.ready])
	s.consumed += n
	return n, nil
}

func (s *effectStream) SetPosition(frame int64) error {
	if err := s.stream.SetPosition(frame); err != nil {
		return err
	}
	s.filled, s.consumed, s.ready, s.end = 0, 0, 0, nil
	if s.processor != nil {
		if err := s.processor.Reset(); err != nil {
			s.disable(err)
		}
	}
	return nil
}

func (s *effectStream) Close() error {
	if s.processor != nil {
		s.processor.Close()
	}
	return s.stream.Close()
}
