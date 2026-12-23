package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"testing"

	"github.com/WillBeebe/cogitamus/base"
	"github.com/WillBeebe/cogitamus/media/picture"
	"github.com/WillBeebe/fari/wire/million"
	video "github.com/WillBeebe/fari/wire/picture"
	audio "github.com/WillBeebe/fari/wire/spectral"
)

func TestMediaCommands(t *testing.T) {
	if video.Bundle == audio.Bundle {
		t.Fatal("shared pin")
	}
	for _, test := range []struct {
		mode, bundle string
		count, bytes int
	}{
		{"spectral", audio.Bundle, 1, 512 * 8},
		{"picture", video.Bundle, picture.Tiles, 2 * picture.FrameBytes},
	} {
		t.Run(test.mode, func(t *testing.T) {
			var out bytes.Buffer
			data := make([]byte, test.bytes)
			if err := media(test.mode, "../../lab/base/lesson.json", bytes.NewReader(data), &out); err != nil {
				t.Fatal(err)
			}
			d := json.NewDecoder(&out)
			for i := 0; i < 2; i++ {
				var rec record
				if err := d.Decode(&rec); err != nil {
					t.Fatal(err)
				}
				if len(rec.Lesson) != 64 || rec.Index != uint64(i) || rec.Profile != million.Profile || rec.Bundle != test.bundle || len(rec.Words) != test.count*million.Size || (rec.Controls != nil) != (test.mode == "spectral") {
					t.Fatal("wrong metadata", i)
				}
				for j := 0; j < len(rec.Words); j += million.Size {
					if _, err := million.Unpack(rec.Words[j : j+million.Size]); err != nil {
						t.Fatal(err)
					}
				}
			}
			if d.Decode(new(record)) != io.EOF {
				t.Fatal("extra record")
			}
		})
	}
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestFilterAndFailures(t *testing.T) {
	src := bytes.Repeat([]byte{86, 95, 119, 184}, picture.FrameBytes/4)
	var dst bytes.Buffer
	if err := processMedia("picture-filter", base.Model{}, "", bytes.NewReader(src), &dst); err != nil {
		t.Fatal(err)
	}
	y := 1280 * 720
	if dst.Len() != len(src) || !bytes.Equal(dst.Bytes()[y:], src[y:]) || bytes.Equal(dst.Bytes()[:y], src[:y]) {
		t.Fatal("unexpected filter output")
	}
	for _, mode := range []string{"picture-filter", "spectral", "picture"} {
		for _, data := range [][]byte{nil, {1}} {
			if err := processMedia(mode, base.Model{}, "", bytes.NewReader(data), io.Discard); err == nil {
				t.Fatal("accepted partial input", mode)
			}
		}
		if err := processMedia(mode, base.Model{}, "", bytes.NewReader(src), brokenWriter{}); !errors.Is(err, io.ErrClosedPipe) {
			t.Fatal("lost write error", mode, err)
		}
	}
	if err := processMedia("wrong", base.Model{}, "", bytes.NewReader(src), io.Discard); err == nil {
		t.Fatal("accepted unknown mode")
	}
}

type frameReader struct {
	n   int
	err error
}

func (r frameReader) Read(p []byte) (int, error) { return min(r.n, len(p)), r.err }

func TestPictureTerminalRead(t *testing.T) {
	var b [16]byte
	for _, tc := range []struct {
		n         int
		err, want error
	}{
		{16, io.EOF, nil}, {15, io.EOF, io.ErrUnexpectedEOF}, {0, io.EOF, io.EOF},
		{16, io.ErrClosedPipe, io.ErrClosedPipe}, {0, nil, io.ErrNoProgress},
	} {
		last, err := readPicture(frameReader{tc.n, tc.err}, b[:])
		if err != tc.want || err == nil && !last {
			t.Fatal(tc, last, err)
		}
	}
}
