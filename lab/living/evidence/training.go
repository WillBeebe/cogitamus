package evidence

import (
	"errors"
	"slices"

	"github.com/WillBeebe/cogitamus/base/memoria"
	"github.com/WillBeebe/cogitamus/lab/living/engine"
	"github.com/WillBeebe/cogitamus/lab/living/inputs"
)

// Training measures 36 messages per source on a separate seeded fixture.
// X is the source, Y the twelve-message block, Bit a strict payload saving
// against adaptive packing alone. Neither profile sees evaluation state.
func Training() ([]memoria.Event, error) {
	var events []memoria.Event
	for x, kind := range []string{"dialogue", "routing", "captions"} {
		var pools [2]*engine.Pool
		for j, profile := range []uint8{engine.PoolPacked, engine.PoolSharedGated} {
			p, err := engine.NewPool(profile)
			if err != nil {
				return nil, err
			}
			pools[j] = p
		}
		for i, message := range inputs.Messages(kind, uint64(121+x), 36) {
			plain := inputs.Literal(message)
			var size [2]int
			for j, p := range pools {
				frame, err := p.Offer(kind, plain)
				if err != nil {
					return nil, err
				}
				name, got, err := p.Accept(frame)
				if err != nil || name != kind || !slices.Equal(plain, got) {
					return nil, errors.New("inexact training observation")
				}
				size[j] = len(frame)
			}
			e := memoria.Event{X: x, Y: i / 12}
			if size[1] < size[0] {
				e.Bit = 1
			}
			events = append(events, e)
		}
	}
	return events, nil
}
