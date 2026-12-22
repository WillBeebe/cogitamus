package main

type previewFrame struct {
	pixels []byte
	trace  []float64
}
type noteFrame struct {
	row     blockReport
	samples []float64
}

// A sink has exactly one producer and one worker. Closing done publishes the
// worker's error and releases a producer blocked behind a failed writer.
type sink[T any] struct {
	pending chan T
	done    chan struct{}
	err     error
}

func startSink[T any](write func(T) error) *sink[T] {
	s := &sink[T]{pending: make(chan T, 2), done: make(chan struct{})}
	go func() {
		defer close(s.done)
		for v := range s.pending {
			if err := write(v); err != nil {
				s.err = err
				return
			}
		}
	}()
	return s
}
func (s *sink[T]) send(v T) {
	select {
	case s.pending <- v:
	case <-s.done:
	}
}
func (s *sink[T]) failed() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}
func (s *sink[T]) finish() error {
	close(s.pending)
	<-s.done
	return s.err
}
