// Atlas asks for an instrument's unlabeled self-test log before hearing
// either report. It derives the question weights locally, never over the wire.
package main

import (
	"slices"

	cal "github.com/WillBeebe/cogitamus/lab/calibration"
	"github.com/WillBeebe/fari/wire/stream"
	"github.com/WillBeebe/nexum/v3/nex"
)

const (
	askLog    = 473
	reportLog = 474
	maxPanels = 3 * cal.Window
)

func calibrationBundle() string {
	return nex.Hash([]string{"cogitamus/calibration/v1;473=request;474=chronological 1+6bit rows, low bit first, origins 1..6", investigationBundle()})
}

func sensorBundle(policy string) string {
	switch policy {
	case "":
		return investigationBundle()
	case "greedy", "humble", "fill", "humility-reference":
		return humilityBundle(policy)
	case "verify", "reference":
		return verificationBundle(policy)
	case "experiment", "passive":
		return interventionBundle(policy)
	case "calibration":
		return calibrationBundle()
	default:
		return sharedBundle(policy)
	}
}

func encodePanels(rows [][]int) (words, error) {
	if len(rows) > maxPanels {
		return nil, errInquiry
	}
	return packPanels(rows, cal.Count)
}

func packPanels(rows [][]int, width int) (words, error) {
	out := words{reportLog}
	for _, row := range rows {
		if len(row) != width {
			return nil, errInquiry
		}
		var mask uint16
		for j, bit := range row {
			if bit != 0 && bit != 1 {
				return nil, errInquiry
			}
			mask |= uint16(bit) << j
		}
		out = append(out, mask+1)
	}
	return out, nil
}

func (s *instrument) sendLog(f stream.Frame, out *investigationReply) error {
	if !slices.Equal(f.Tokens, words{askLog}) || s.log == nil {
		return errInquiry
	}
	if err := s.sign("refer", s.log, f.ID, &out.collectiveReply); err != nil {
		return err
	}
	s.log = nil
	out.Accepted, out.Root = &f, s.stream.Root()
	return nil
}

func (e experiment) fit(tokens words) ([cal.Count]int, error) {
	var ratings [cal.Count]int
	if len(tokens) < 1 || tokens[0] != reportLog || len(tokens) > maxPanels+1 {
		return ratings, errInquiry
	}
	// The photo and the seal share one channel. The constant serial-code
	// prediction has no channel and no information gain.
	for _, f := range e.Tests {
		if f.Origin > 0 && f.Origin <= len(ratings) {
			ratings[f.Origin-1] = f.Accuracy
		}
	}
	tracker, err := cal.New(ratings)
	if err != nil {
		return ratings, err
	}
	for _, token := range tokens[1:] {
		if token == 0 || token > 1<<cal.Count {
			return ratings, errInquiry
		}
		var row cal.Row
		for j := range row {
			row[j] = int((token - 1) >> j & 1)
		}
		if err := tracker.Observe(row); err != nil {
			return ratings, err
		}
	}
	return tracker.Ratings(), nil
}

func (p *investigator) calibrateFrom(packet []byte, out *investigationReply) error {
	if p.model.policy == "" || p.sensor == nil || p.awaiting == nil ||
		!slices.Equal(p.awaiting.Tokens, words{askLog}) || p.identityFact != 0 {
		return errInquiry
	}
	f, err := p.sensor.stream.Open(p.sensor.remote, packet)
	if err != nil {
		return err
	}
	if f.Kind != "refer" || f.ReplyTo != p.awaiting.ID {
		return errInquiry
	}
	if p.model.paired() {
		report, err := fitCaptures(f.Tokens)
		if err != nil {
			return err
		}
		p.model.report = &report
		out.Report = &report
	} else {
		ratings, err := p.model.fit(f.Tokens)
		if err != nil {
			return err
		}
		for i, f := range p.model.Tests {
			if f.Origin > 0 && f.Origin <= len(ratings) {
				p.model.Tests[i].Accuracy = ratings[f.Origin-1]
			}
		}
		out.Ratings = ratings[:]
	}
	p.awaiting = nil
	out.Accepted, out.Root = &f, p.sensor.stream.Root()
	return nil
}
