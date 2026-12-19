// Command example replays three constructed inputs against the published
// neighbor-lateness-v1 room. It never writes to disk or sends a message.
package main

import (
	"fmt"
	"log"
	"os"

	reader "github.com/WillBeebe/cogitamus/base/neighborhood"
	n "github.com/WillBeebe/memoria/neighborhood"
	p "github.com/WillBeebe/memoria/neighborhood/partners"
)

const digest = "56bb98c89952caeb71c4b163e645f9be23fa56637c112d97018ded79e333ae76"

func main() {
	if len(os.Args) != 2 && len(os.Args) != 3 {
		log.Fatal("provide the path to neighborhood/results/room.json")
	}
	model, err := n.Load(os.Args[1], digest)
	if err != nil {
		log.Fatal(err)
	}
	if len(os.Args) == 3 {
		demonstrateContacts(model, os.Args[2])
		return
	}
	r, err := reader.New(model)
	if err != nil {
		log.Fatal(err)
	}
	for i, label := range []string{"planned", "isolated", "scattered"} {
		tick := uint64(i + 1)
		if err := r.Begin(tick); err != nil {
			log.Fatal(err)
		}
		for id := n.Leaves - 1; id >= 0; id-- {
			var late uint8
			switch {
			case i == 0 && id == 23:
				late = 6
			case i == 1 && id == 23:
				late = n.Nodes
			case i == 2 && id%8 == 0 && id < 512:
				late = n.Nodes
			}
			if ok, err := r.Offer(reader.Report{Tick: tick, Subject: id, Late: late}); err != nil || !ok {
				log.Fatal("receipt failure", err)
			}
		}
		result, err := r.Resolve(func(t uint64, a n.Address) (reader.Schedule, bool) {
			return reader.Schedule{Tick: t, Subject: a, Active: t == 1 && a.Level == 0 && a.Index == 23}, true
		}, nil)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("%s  explained=%d  peer checks=%d  promotions=%d  root=%t\n", label, result.ByLevel[0].Explained, result.PeerQuestions, result.Promotions, result.Root())
		if result.Root() != (i == 2) || i == 0 && result.ByLevel[0].Explained != 1 || i == 1 && result.PeerQuestions != 1 || i == 2 && result.Promotions != 64 {
			log.Fatal("unexpected decision from the published room")
		}
	}
}

// This constructed counterexample starts from the measured room. Only the
// initiating group reports a surprise, so every peer answer is negative.
func demonstrateContacts(model *n.Model, path string) {
	const pin = "3df513274790695422c4a9ab25b0e6363c35185e2fd8e1d4117246bb383150c8"
	mem, err := p.Load(model, path, pin, p.Bounded)
	if err != nil {
		log.Fatal(err)
	}
	r, err := reader.NewAdaptive(model, mem)
	if err != nil {
		log.Fatal(err)
	}
	initial, err := mem.Next(0)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("initial contact %d, confidence %d\n", initial.Peer, initial.Confidence)
	for i := 0; i <= 14; i++ {
		tick := uint64(10001 + i)
		if err := r.Begin(tick); err != nil {
			log.Fatal(err)
		}
		for g := range n.Leaves {
			var v uint8
			if g == 0 {
				v = n.Nodes
			}
			if _, err := r.Offer(reader.Report{Tick: tick, Subject: g, Late: v}); err != nil {
				log.Fatal(err)
			}
		}
		if i == 0 {
			if _, err := r.Resolve(nil, nil); err != nil || mem.Last() != 10000 {
				log.Fatal("prediction altered practice state")
			}
			continue
		}
		result, err := r.Practice(nil)
		if err != nil || result.PeerQuestions != 1 || result.Promotions != 0 {
			log.Fatal("unexpected practice result", err)
		}
		next, err := mem.Next(0)
		if err != nil {
			log.Fatal(err)
		}
		if next.Peer != initial.Peer {
			fmt.Printf("after %d negative replies, group 0 will ask group %d\n", i, next.Peer)
			return
		}
	}
	log.Fatal("persistent evidence failed to redirect questioning")
}
