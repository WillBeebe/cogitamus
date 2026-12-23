package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/WillBeebe/cogitamus/base"
	"github.com/WillBeebe/cogitamus/media/picture"
	"github.com/WillBeebe/cogitamus/media/spectral"
	"github.com/WillBeebe/fari/wire/million"
	video "github.com/WillBeebe/fari/wire/picture"
	audio "github.com/WillBeebe/fari/wire/spectral"
)

// The offline CLI emits tagged local observations. Host programs sending
// them to another process must instead use the signed, pinned endpoints.
type record struct {
	Profile  string      `json:"profile"`
	Bundle   string      `json:"bundle"`
	Lesson   string      `json:"lesson_sha256"`
	Index    uint64      `json:"index"`
	Words    []byte      `json:"words"`
	Controls *[9]float64 `json:"controls,omitempty"`
}

func media(mode, path string, r io.Reader, w io.Writer) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	packet, err := io.ReadAll(io.LimitReader(f, 65537))
	if err != nil {
		return err
	}
	if len(packet) > 65536 {
		return errors.New("media: expected a small Base lesson")
	}
	model, err := base.Receive(packet)
	if err != nil {
		return err
	}
	out := bufio.NewWriter(w)
	if err = processMedia(mode, model, fmt.Sprintf("%x", sha256.Sum256(packet)), r, out); err != nil {
		return err
	}
	return out.Flush()
}

func processMedia(mode string, model base.Model, lesson string, r io.Reader, w io.Writer) error {
	enc := json.NewEncoder(w)
	rec := record{Profile: million.Profile, Lesson: lesson}
	switch mode {
	case "spectral":
		s, err := spectral.NewListener(model)
		if err != nil {
			return err
		}
		rec.Bundle = audio.Bundle
		return spectral.Analyze(r, func(hop uint64, word million.Word) error {
			packed, err := word.Pack()
			if err != nil {
				return err
			}
			scores, err := s.Consume(hop, word)
			if err != nil {
				return err
			}
			rec.Index, rec.Words, rec.Controls = hop, packed[:], &scores
			return enc.Encode(rec)
		})
	case "picture", "picture-filter":
		rec.Bundle = video.Bundle
	default:
		return errors.New("media: unknown mode")
	}
	filter, err := picture.New(model)
	if err != nil {
		return err
	}
	frame := make([]byte, picture.FrameBytes)
	rec.Words = make([]byte, picture.Tiles*million.Size)
	for {
		last, err := readPicture(r, frame)
		if err == io.EOF && rec.Index > 0 {
			return nil
		}
		if err != nil {
			return fmt.Errorf("picture: reading frame %d: %w", rec.Index, err)
		}
		if mode == "picture-filter" {
			if _, err := filter.Apply(frame, frame); err != nil {
				return err
			}
			n, err := w.Write(frame)
			if err != nil {
				return err
			}
			if n != len(frame) {
				return io.ErrShortWrite
			}
		} else {
			words, err := filter.Analyze(frame)
			if err != nil {
				return err
			}
			for i, word := range words {
				data, err := word.Pack()
				if err != nil {
					return err
				}
				copy(rec.Words[i*million.Size:], data[:])
			}
			if err := enc.Encode(rec); err != nil {
				return err
			}
		}
		rec.Index++
		if last {
			return nil
		}
	}
}

// Keep a terminal source error even if it came with the last full frame.
// Clean EOF may accompany the last frame or arrive on the next read.
func readPicture(r io.Reader, frame []byte) (bool, error) {
	for n, stalls := 0, 0; n < len(frame); {
		count, err := r.Read(frame[n:])
		n += count
		if err == io.EOF {
			if n == 0 {
				return true, io.EOF
			}
			if n < len(frame) {
				return true, io.ErrUnexpectedEOF
			}
			return true, nil
		}
		if err != nil {
			return false, err
		}
		if count > 0 {
			stalls = 0
			continue
		}
		stalls++
		if stalls >= 100 {
			return false, io.ErrNoProgress
		}
	}
	return false, nil
}
