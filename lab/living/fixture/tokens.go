package fixture

import (
	"encoding/json"
	"errors"
	"io"
)

// Tokens substitutes one unpadded ID sequence for each synthetic text
// message. It includes the original token count in the first lane, so
// neither 0 nor any other literal ID needs to be reserved for padding.
// The caller must verify its tokenizer and the source-to-ID round trip.
func Tokens(windows []Window, r io.Reader) ([]Window, error) {
	var data map[string][][]uint32
	dec := json.NewDecoder(r)
	if err := dec.Decode(&data); err != nil {
		return nil, err
	}
	bad := errors.New("fixture: token source or sequence mismatch")
	if len(data) != 3 || dec.Decode(new(any)) != io.EOF {
		return nil, bad
	}
	for _, k := range []string{"dialogue", "routing", "captions"} {
		if _, ok := data[k]; !ok {
			return nil, bad
		}
	}
	result := make([]Window, len(windows))
	for i, w := range windows {
		if rows, ok := data[w.Kind]; ok {
			if len(rows) == 0 || len(rows[0]) == 0 || len(rows[0]) >= 1152 {
				return nil, bad
			}
			ids := rows[0]
			for _, x := range ids {
				if x >= 1000000 {
					return nil, bad
				}
			}
			w.IDs = make([]uint32, (len(ids)+8)/8*8)
			w.IDs[0] = uint32(len(ids))
			copy(w.IDs[1:], ids)
			data[w.Kind] = rows[1:]
		}
		result[i] = w
	}
	for _, rows := range data {
		if len(rows) != 0 {
			return nil, bad
		}
	}
	return result, nil
}
