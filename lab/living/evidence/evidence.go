// Package evidence publishes a single immutable board of measured training
// outcomes from a public living-vocabulary fixture.
package evidence

import (
	"errors"

	"github.com/WillBeebe/cogitamus/base/memoria"
)

// Room isolates this instrument from unrelated counters.
const Room = "living-pool-v1"

// Save records an initial board in a fresh local pool via the trusted native
// Memoria executable. Supply complete groups of twelve measured events.
// Existing rooms are never advanced. The result pins the aggregate counts.
func Save(exe, pool string, events []memoria.Event) (string, error) {
	if pool == "" || exe == "" {
		return "", errors.New("living evidence: specify a publisher executable and a new local pool")
	}
	pin, _, err := memoria.PublishEvents(exe, pool, Room, "", 0, events)
	if err != nil {
		return "", err
	}
	if err := Verify(pool, pin, events); err != nil {
		return "", err
	}
	return pin, nil
}

// Verify compares the expected initial snapshot and every counter against
// the supplied pin. It needs no CLI, writer registry or current pointer.
// The board records totals. A pin cannot distinguish permutations of events.
func Verify(pool, pin string, events []memoria.Event) error {
	if pool == "" {
		return errors.New("living evidence: missing pool")
	}
	want, err := memoria.Events(events)
	if err != nil {
		return err
	}
	expected, err := memoria.PinEvents(Room, "", want)
	if err != nil {
		return err
	}
	if pin != expected {
		return errors.New("living evidence: unexpected initial snapshot pin")
	}
	counts, err := memoria.ReadEvents(pool, Room, pin)
	if err != nil {
		return err
	}
	if counts != want {
		return errors.New("living evidence: counters disagree with fixture")
	}
	return nil
}
