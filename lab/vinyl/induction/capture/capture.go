// Package capture accepts silent calibrated groove strips in time order.
package capture

import (
	"errors"
	"image"
	"io"

	"github.com/WillBeebe/cogitamus/lab/vinyl"
)

func Read(r io.Reader) ([]float64, error) {
	var reader vinyl.Reader
	var samples []float64
	img := image.NewGray(image.Rect(0, 0, vinyl.Width, vinyl.Height))
	for {
		_, err := io.ReadFull(r, img.Pix)
		if err == io.EOF && len(samples) > 0 {
			return samples, nil
		}
		if err != nil {
			return nil, err
		}
		if len(samples) >= 60*vinyl.Rate {
			return nil, errors.New("more than one minute of video")
		}
		got, err := reader.Push(img, 40)
		if err != nil {
			return nil, err
		}
		if !got.Valid {
			return nil, errors.New("lost groove")
		}
		samples = append(samples, got.Samples(0)...)
	}
}
