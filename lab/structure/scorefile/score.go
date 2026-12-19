// Package scorefile stores the exact numeric payload of a model reply.
// A WAV contains no signature. Verify the signed transmission separately.
package scorefile

import (
	"io"

	s "github.com/WillBeebe/cogitamus/lab/structure"
	"github.com/WillBeebe/fari/wire/score"
)

func Write(w io.Writer, m s.Model) error {
	tokens, err := m.Tokens()
	if err != nil {
		return err
	}
	return score.WriteTokens(w, tokens)
}

func Read(r io.Reader) (s.Model, error) {
	tokens, err := score.ReadTokens(r)
	if err != nil {
		return s.Model{}, err
	}
	return s.Decode(tokens)
}
