package main

import (
	"slices"
	"testing"

	inv "github.com/WillBeebe/cogitamus/lab/invention"
	"github.com/WillBeebe/nexum/v3/nex"
)

func inventionOp(op string) inventionCommand {
	return inventionCommand{collectiveCommand: collectiveCommand{Op: op}}
}

func tryInvention(t *testing.T, p *inventionPeer, c inventionCommand) *inventionReply {
	t.Helper()
	out := new(inventionReply)
	if err := p.handle(c, out); err != nil {
		t.Fatal(p.role, c.Op, err)
	}
	return out
}

func rejectInvention(t *testing.T, p *inventionPeer, c inventionCommand) {
	t.Helper()
	var out inventionReply
	if p.handle(c, &out) == nil || out.Frame != nil || out.Verdict != nil || (out.Question != nil && out.Question.Frame != nil) {
		t.Fatal(p.role, "unexpected response to", c.Op)
	}
}

// Only the scale receives the gross masses. All three reports are the
// same for every location, including the case where the witnesses are right.
func TestInventionSignedBranches(t *testing.T) {
	kit := inv.Kit{Tare: [4]int{9, 12, 13, 10}, Weight: 3, Claim: 1}
	var branches [2]inv.Action
	for key := range 4 {
		out := signedWeighing(t, "adaptive", kit, key, [2]int{}, false)
		if out.Verdict.Pick != key || out.Tree.Score != 12 {
			t.Fatal("the two observations should uniquely identify this key", key, out.Verdict)
		}
		bit := out.Bits[0]
		branches[bit] = out.Tree.Next[bit]
	}
	if !inv.Valid(branches[0]) || !inv.Valid(branches[1]) || branches[0] == branches[1] {
		t.Fatal("did not exercise both conditional actions")
	}
	signedWeighing(t, "adaptive", kit, 3, [2]int{}, true)
	// The sum of the first two tares plus key and offset is still
	// lighter. A flipped first bit contradicts every textbook world.
	kit.Tare = [4]int{8, 8, 18, 18}
	out := signedWeighing(t, "textbook", kit, 0, [2]int{1, 0}, false)
	if out.Verdict.Pick != -1 {
		t.Fatal("inconsistent measurements must be deferred")
	}
}

func signedWeighing(t *testing.T, mode string, kit inv.Kit, key int, flip [2]int, disagree bool) *inventionReply {
	t.Helper()
	atlas := &inventionPeer{core: inquiryIdentity(t), role: mode}
	sources := map[string]*inventionPeer{}
	masses := kit.Tare
	masses[key] += 6
	bias := 2
	start := inventionOp("start")
	rejectInvention(t, atlas, start)
	for _, role := range inventionRoles {
		p := &inventionPeer{core: inquiryIdentity(t), role: role}
		sources[role] = p
		c := inventionOp("join")
		c.Role, c.Call = role, "test-"+role
		c.Peers = [2]nex.Public{atlas.core.public, p.core.public}
		if tryInvention(t, atlas, c).Root != tryInvention(t, p, c).Root {
			t.Fatal("initial roots disagree")
		}
		rejectInvention(t, atlas, c)
		if role == "one" {
			c.Role = "two"
			rejectInvention(t, atlas, c)
			rejectInvention(t, p, c)
		}
		load := inventionOp("load")
		switch role {
		case "board":
			load.Tare, load.Weight = kit.Tare[:], &kit.Weight
		case "scale":
			load.Masses, load.Bias, load.Flip, load.Weight = slices.Clone(masses[:]), &bias, slices.Clone(flip[:]), &kit.Weight
		default:
			claim := kit.Claim
			if disagree && role == "three" {
				claim = (claim + 1) % 4
			}
			load.Claim = &claim
		}
		rejectInvention(t, atlas, load)
		bad := load
		bad.Claim, bad.Masses = &kit.Claim, masses[:]
		rejectInvention(t, p, bad)
		tryInvention(t, p, load)
		rejectInvention(t, p, load)
		if role == "scale" {
			clear(load.Masses)
			load.Flip[0] ^= 1 // no fixture mutation after load
		}
	}
	tree, err := inv.Design(kit, mode)
	if err != nil {
		t.Fatal(err)
	}
	var bits [2]int
	var decision inv.Verdict
	q := &tryInvention(t, atlas, start).verifierPacket
	for i, role := range []string{"board", "one", "two", "three", "scale", "scale", "board"} {
		if q == nil || q.Role != role {
			t.Fatal("wrong route", i, role)
		}
		rejectInvention(t, atlas, start)
		req := inventionOp("receive")
		req.Packet = q.Packet
		if i == 1 {
			rejectInvention(t, sources["two"], req)
		}
		reply := tryInvention(t, sources[role], req)
		rejectInvention(t, sources[role], req)
		request, answer := q.Frame.Tokens, reply.Frame.Tokens
		switch i {
		case 0:
			if !slices.Equal(request, words{501}) || !slices.Equal(answer, words{502, uint16(kit.Tare[0]), uint16(kit.Tare[1]), uint16(kit.Tare[2]), uint16(kit.Tare[3]), uint16(kit.Weight)}) {
				t.Fatal("incorrect board")
			}
		case 1, 2, 3:
			if !slices.Equal(request, words{503}) || len(answer) != 2 || answer[0] != 504 {
				t.Fatal("incorrect report")
			}
		case 4, 5:
			a := tree.First
			if i == 5 {
				a = tree.Next[bits[0]]
			}
			if !slices.Equal(request, placement(i-3, a)) {
				t.Fatal("wrong placement", request, a)
			}
			// Recompute independently with two pan totals.
			left, right := bias, 0
			items := [5]int{masses[0], masses[1], masses[2], masses[3], kit.Weight}
			for j, pos := range request[2:] {
				switch pos {
				case 3:
					left += items[j]
				case 1:
					right += items[j]
				}
			}
			bit := flip[i-4]
			if left > right {
				bit ^= 1
			}
			bits[i-4] = bit
			if !slices.Equal(answer, words{506, uint16(i - 3), uint16(bit + 1)}) {
				t.Fatal("wrong tilt", answer)
			}
		case 6:
			decision, err = inv.Evaluate(kit, tree, bits)
			if err != nil {
				t.Fatal(err)
			}
			pick := uint16(decision.Pick + 2)
			if !slices.Equal(request, words{507, pick}) || !slices.Equal(answer, words{508, pick}) {
				t.Fatal("wrong commitment", request, answer)
			}
		}
		response := inventionOp("receive")
		response.Packet = reply.Packet
		if disagree && i == 3 {
			rejectInvention(t, atlas, response)
			if sources["scale"].scale.used != 0 {
				t.Fatal("spent a bit despite conflicting reports")
			}
			return nil
		}
		ack := tryInvention(t, atlas, response)
		rejectInvention(t, atlas, response)
		if reply.Accepted.ID != q.Frame.ID || ack.Accepted.ID != reply.Frame.ID || reply.Root != ack.Root {
			t.Fatal("stream mismatch")
		}
		q = ack.Question
		if i < 6 {
			if ack.Verdict != nil || ack.Tree != nil || ack.Bits != nil || ack.Kit != nil {
				t.Fatal("published before board confirmation")
			}
			continue
		}
		if q != nil || *ack.Tree != tree || *ack.Verdict != decision || *ack.Bits != bits || *ack.Kit != kit || sources["scale"].scale.used != 2 {
			t.Fatal("invalid signed result")
		}
		rejectInvention(t, atlas, start)
		return ack
	}
	t.Fatal("missing commitment")
	return nil
}

func TestInventionBalanceLimits(t *testing.T) {
	b := balance{masses: [5]int{12, 10, 8, 9, 3}, bias: -2}
	reject := func(q words) {
		t.Helper()
		before := b
		if reply, err := b.measure(q); err == nil || reply != nil || before != b {
			t.Fatal("invalid request changed balance", q)
		}
	}
	for _, q := range []words{
		nil, {505}, {501, 1, 3, 1, 2, 2, 2}, {505, 2, 3, 1, 2, 2, 2}, {505, 1, 2, 2, 2, 2, 3},
		{505, 1, 3, 3, 1, 2, 2}, {505, 1, 3, 1, 2, 2, 4}, {505, 1, 3, 1, 2, 2, 0},
	} {
		reject(q)
	}
	if got, err := b.measure(words{505, 1, 3, 1, 2, 2, 2}); err != nil || !slices.Equal(got, words{506, 1, 1}) {
		t.Fatal("tie must return the right bit")
	}
	reject(words{505, 1, 3, 1, 2, 2, 3})
	reject(words{505, 2, 3, 1, 2, 2, 2})
	if got, err := b.measure(words{505, 2, 3, 1, 2, 2, 3}); err != nil || !slices.Equal(got, words{506, 2, 2}) {
		t.Fatal("left weight did not break the tie")
	}
	reject(words{505, 3, 3, 1, 2, 2, 1})
	reject(words{505, 2, 3, 1, 2, 2, 1})
}
