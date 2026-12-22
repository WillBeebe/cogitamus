package score

import "github.com/WillBeebe/cogitamus/base/memoria"

// The composer and publisher have the score. Load uses only pinned rooms.
// Each line is a bar. Events 2–4 recur exactly as events 14–16.
func original() [Slots]event {
	return [Slots]event{
		{0, 0, 2, 7}, {2, 4, 1, 3}, {4, 0, 5, 6}, {5, 3, 3, 5},
		{4, 2, 4, 5}, {2, 0, 6, 4}, {1, 4, 7, 5}, {6, 4, 2, 3},
		{5, 5, 0, 7}, {4, 1, 7, 4}, {3, 1, 4, 5}, {2, 2, 3, 3},
		{1, 1, 3, 6}, {3, 5, 4, 4}, {4, 0, 5, 6}, {5, 3, 3, 5},
		{4, 2, 4, 5}, {6, 1, 0, 4}, {7, 0, 5, 7}, {5, 0, 1, 4},
		{4, 4, 2, 5}, {3, 3, 4, 4}, {1, 6, 6, 3}, {0, 4, 1, 6},
	}
}

func Original() []float64 { return render(original()) }

// Publish creates one immutable snapshot per beat in a fresh Memoria pool.
func Publish(cli, pool string) ([]string, error) {
	var pins []string
	for i, e := range original() {
		pin, _, err := memoria.PublishEvents(cli, pool, room(i), "", 0, measure(e))
		if err != nil {
			return nil, err
		}
		pins = append(pins, pin)
	}
	return pins, nil
}

// Events returns a copy of the composer's four observations per beat for
// alternate enrollment routes. Playback uses only the pinned room reader.
func Events() [Slots][4]int {
	var observations [Slots][4]int
	for i, e := range original() {
		observations[i] = e
	}
	return observations
}
