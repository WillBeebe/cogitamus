package replay_test

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/WillBeebe/cogitamus/base/channels"
	"github.com/WillBeebe/cogitamus/lab/living/engine"
	"github.com/WillBeebe/cogitamus/lab/living/transport"
)

// Exercise a real signed transcript in scheduler-selected order with
// synthetic descriptors. Do not import laboratory adapters into Base.
func TestAsyncSharedGatedTranscript(t *testing.T) {
	c := channels.Production()
	if c.Vocabulary.Reference != int(engine.PoolSharedGated) || c.Vocabulary.Slots != engine.PoolSlots {
		t.Fatal("profile mismatch")
	}
	tx, err := engine.NewPool(engine.PoolSharedGated)
	if err != nil {
		t.Fatal(err)
	}
	rx, err := engine.NewPool(engine.PoolSharedGated)
	if err != nil {
		t.Fatal(err)
	}
	wire, err := transport.New()
	if err != nil {
		t.Fatal(err)
	}
	var analyzers [channels.Count]channels.Analyze
	for d := range channels.Count {
		analyzers[d] = func(_ context.Context, f channels.Frame) ([]uint32, error) {
			word := []uint32{0, 799998, 799999, 800000, 999999, uint32(f.Domain), 877776, 42}
			return slices.Repeat(word, max(1, c.Sources[d].Words)), nil
		}
	}
	var n [channels.Count]uint64
	s, err := channels.Start(t.Context(), analyzers, func(_ context.Context, r channels.Result) error {
		if r.Err != nil || r.Seq != n[r.Domain] {
			return fmt.Errorf("source %d order or analysis error", r.Domain)
		}
		kind := c.Sources[r.Domain].Name
		b, err := tx.Offer(kind, r.IDs)
		if err != nil {
			return err
		}
		signed, err := wire.Sign(b)
		if err != nil {
			return err
		}
		opened, err := wire.Open(signed)
		if err != nil {
			return err
		}
		k, result, err := rx.Accept(opened)
		if err != nil || kind != k || !slices.Equal(result, r.IDs) {
			return errors.New("receiver mismatch")
		}
		k, result, err = tx.Accept(b)
		if err != nil || k != kind || !slices.Equal(result, r.IDs) || tx.Tag() != rx.Tag() {
			return errors.New("sender mismatch")
		}
		n[r.Domain]++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for i := range 2 {
		for d := range channels.Count {
			if err := s.Submit(channels.Frame{Domain: d, Seq: uint64(i), Data: []byte{1}}); err != nil {
				t.Fatal(err)
			}
		}
	}
	s.Close()
	if err = s.Wait(); err != nil {
		t.Fatal(err)
	}
	if _, err = wire.Seal(); err != nil {
		t.Fatal(err)
	}
	for _, count := range n {
		if count != 2 {
			t.Fatal(n)
		}
	}
	if !maps.Equal(tx.Stats(), rx.Stats()) || tx.Stats()["video"].Reused == 0 {
		t.Fatal("missing reuse or divergent ownership")
	}
}
