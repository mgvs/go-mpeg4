package m4v

import "image"

// Frame holds a decoded 4:2:0 picture (full coded planes); Display{Width,Height}
// give the visible crop.
type Frame struct {
	Y, Cb, Cr     []byte
	Width, Height int // coded (multiple of 16)
	DisplayWidth  int
	DisplayHeight int
}

func newFrame(vol *VOL) *Frame {
	cw, ch := vol.Width/2, vol.Height/2
	return &Frame{
		Y:             make([]byte, vol.Width*vol.Height),
		Cb:            make([]byte, cw*ch),
		Cr:            make([]byte, cw*ch),
		Width:         vol.Width,
		Height:        vol.Height,
		DisplayWidth:  vol.DisplayWidth,
		DisplayHeight: vol.DisplayHeight,
	}
}

// YCbCr returns the visible region as an image.YCbCr (4:2:0).
func (f *Frame) YCbCr() *image.YCbCr {
	w, h := f.DisplayWidth, f.DisplayHeight
	img := image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)
	cw := (w + 1) / 2
	for y := 0; y < h; y++ {
		copy(img.Y[y*img.YStride:y*img.YStride+w], f.Y[y*f.Width+0:y*f.Width+w])
	}
	fcw := f.Width / 2
	for y := 0; y < (h+1)/2; y++ {
		copy(img.Cb[y*img.CStride:y*img.CStride+cw], f.Cb[y*fcw:y*fcw+cw])
		copy(img.Cr[y*img.CStride:y*img.CStride+cw], f.Cr[y*fcw:y*fcw+cw])
	}
	return img
}
