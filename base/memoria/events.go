package memoria

import (
	"errors"
	"iter"
)

// Event is a single measured bit at a pair of independent board inputs.
// Each instrument gets its own room. Held-out cells stay with the evaluator.
type Event struct {
	X   int `json:"x"`
	Y   int `json:"y"`
	Bit int `json:"bit"`
}

func boardCells(events []Event) (iter.Seq[int], error) {
	if len(events) == 0 || len(events) > maxEvents || len(events)%perWriter != 0 {
		return nil, errors.New("memoria: expected complete twelve-event packets")
	}
	for _, e := range events {
		if uint(e.X) >= 3 || uint(e.Y) >= 3 || uint(e.Bit) > 1 {
			return nil, errors.New("memoria: invalid board input or observation")
		}
	}
	return func(yield func(int) bool) {
		for _, e := range events {
			if !yield(9*e.X + 3*e.Y + e.Bit) {
				return
			}
		}
	}, nil
}

// Events counts every measurement once, including repeated observations at
// the same coordinates. Adjacent measurements never form a history.
func Events(events []Event) (Counts, error) {
	cells, err := boardCells(events)
	if err != nil {
		return Counts{}, err
	}
	return count(cells), nil
}

// PinEvents computes the board snapshot ID from the previous ID and
// cumulative counts. The first snapshot has an empty parent.
func PinEvents(room, parent string, counts Counts) (string, error) {
	return boardFormat.pin(room, parent, counts)
}

// ReadEvents verifies a pinned board snapshot offline.
func ReadEvents(pool, room, id string) (Counts, error) {
	return boardFormat.read(pool, room, id)
}

// PublishEvents appends complete board packets through the native Memoria
// publisher. first is the total number of events already in the parent.
func PublishEvents(executable, pool, room, parent string, first int, events []Event) (string, Counts, error) {
	if first < 0 || first > maxEvents-len(events) {
		return "", Counts{}, errors.New("memoria: invalid board offset")
	}
	cells, err := boardCells(events)
	if err != nil {
		return "", Counts{}, err
	}
	return boardFormat.publish(executable, pool, room, parent, first, cells)
}
