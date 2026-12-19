// Package checkpoint persists the numeric contents of a discovery model
// reply as a Fari score. This file alone has no signature. For provenance
// verify the original stream and compare the re-export byte for byte.
package checkpoint

import (
	"errors"
	"io"

	d "github.com/WillBeebe/cogitamus/lab/discovery"
	"github.com/WillBeebe/fari/wire/score"
)

const Opcode = 514

func Write(w io.Writer, m d.Model) error {
	tokens, err := m.Tokens()
	if err != nil {
		return err
	}
	return score.WriteTokens(w, append([]uint16{Opcode}, tokens...))
}

func Read(r io.Reader) (d.Model, error) {
	tokens, err := score.ReadTokens(r)
	if err != nil {
		return d.Model{}, err
	}
	return FromReply(tokens)
}

func FromReply(tokens []uint16) (d.Model, error) {
	if len(tokens) == 0 || tokens[0] != Opcode {
		return d.Model{}, errors.New("expected a discovery model reply")
	}
	return d.Decode(tokens[1:])
}
