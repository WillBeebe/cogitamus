package vinyl

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
)

// Take contains only committed audio and completed checks. The replay is an
// offline artifact; storing it is independent of the reader's working memory.
type Take struct {
	PCM    []byte   `json:"pcm"`
	Notes  []string `json:"notes"`
	Checks []Check  `json:"checks"`
	Score  Scores   `json:"score"`
}
type Demo struct {
	Lesson     Lesson   `json:"lesson"`
	Custom     bool     `json:"custom"`
	Lead       int      `json:"lead"`
	Truth      []byte   `json:"truth"`
	Notes      []string `json:"notes"`
	Frames     []byte   `json:"frames"`
	Centers    [][]byte `json:"centers"`
	Optical    Take     `json:"optical"`
	Unadjusted Take     `json:"unadjusted"`
	Covered    Take     `json:"covered"`
}

func wavData(x []float64) ([]byte, error) {
	var b bytes.Buffer
	err := WriteWAV(&b, x)
	return b.Bytes(), err
}

func Replay(src []float64, l Lesson, custom bool) (Demo, error) {
	blocks := len(src) / Block
	if blocks < 50 || blocks > 3000 {
		return Demo{}, errors.New("replay requires 1–60 seconds of audio")
	}
	src = src[:blocks*Block]
	d := Demo{Lesson: l, Custom: custom, Lead: (HalfTurn - 1) * Block * 1000 / Rate}
	var err error
	d.Truth, err = wavData(src)
	if err != nil {
		return Demo{}, err
	}
	camera := Cut(src, 141)
	camera.Offset = 3
	// Sample the actual observed frames at 10 fps for inspection. This JPEG
	// contact sheet is for display only. Input to Trace is lossless at 50 fps.
	sheet := image.NewGray(image.Rect(0, 0, 10*Width, ((blocks+49)/50)*Height))
	for _, take := range []*Take{&d.Optical, &d.Unadjusted, &d.Covered} {
		t := trial{camera: camera, blocks: blocks, mask: take == &d.Covered, shift: l.Shift}
		if take == &d.Unadjusted {
			t.shift = 0
		}
		pcm := make([]float64, 0, len(src))
		score, err := t.run(src, func(i int, r Reading, x []float64) {
			pcm = append(pcm, x...)
			take.Notes = append(take.Notes, Note(x))
			if take == &d.Optical && i%5 == 0 {
				frame := camera.Frame(i)
				off := sheet.PixOffset((i/5%10)*Width, (i/50)*Height)
				for y := range Height {
					copy(sheet.Pix[off+y*sheet.Stride:], frame.Pix[y*Width:(y+1)*Width])
				}
				ys := make([]byte, len(r.Trace.Y))
				for j, v := range r.Trace.Y {
					ys[j] = byte(min(255, max(0, v*4+.5)))
				}
				d.Centers = append(d.Centers, ys)
			}
		}, func(_ int, _ Reading, ref []float64, c Check) {
			take.Checks = append(take.Checks, c)
			if take == &d.Optical {
				d.Notes = append(d.Notes, Note(ref))
			}
		})
		if err != nil {
			return Demo{}, err
		}
		take.Score = score
		take.PCM, err = wavData(pcm)
		if err != nil {
			return Demo{}, err
		}
	}
	var frames bytes.Buffer
	if err = jpeg.Encode(&frames, sheet, &jpeg.Options{Quality: 73}); err != nil {
		return Demo{}, err
	}
	d.Frames = frames.Bytes()
	return d, nil
}
