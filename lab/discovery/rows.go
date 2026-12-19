package discovery

import (
	"errors"

	inv "github.com/WillBeebe/cogitamus/lab/invention"
)

var errRows = errors.New("invalid instrument calibration rows")

// DecodeRows validates known masses, placements and readings shared by
// calibration and review messages. The caller checks the dialect, opcode and exact batch size first.
func DecodeRows(t []uint16) ([]Sample, error) {
	const width = 11
	if len(t) == 0 || len(t)%width != 0 {
		return nil, errRows
	}
	rows := make([]Sample, len(t)/width)
	for i := range rows {
		row := t[i*width:]
		s := &rows[i]
		for j := range s.Mass {
			m := int(row[j])
			if (j < 4 && (m < 8 || m > 24)) || (j == 4 && (m < 1 || m > 6)) {
				return nil, errRows
			}
			s.Mass[j], s.Action[j] = m, int(row[j+5])-2
		}
		s.Bit = int(row[10]) - 1
		if !inv.Valid(s.Action) || s.Bit < 0 || s.Bit > 1 {
			return nil, errRows
		}
	}
	return rows, nil
}
