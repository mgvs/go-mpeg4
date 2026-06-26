// Package mpeg4 is a high-level pure-Go MPEG-4 Part 2 (Visual) intra-frame
// decoder: AVI/elementary stream → first I-VOP → image. Thumbnail use only.
package mpeg4

import (
	"image"
	"io"

	"github.com/mgvs/go-mpeg4/m4v"
	"github.com/mgvs/go-mpeg4/riff"
)

// Headers is the parsed VOL + first I-VOP header (M0 milestone output).
type Headers struct {
	FourCC string
	VOL    *m4v.VOL
	VOP    *m4v.VOP
}

// ProbeAVI demuxes the first video frame of an AVI and parses its MPEG-4 Part 2
// VOL + first I-VOP headers. (M0: dimensions / quantizer / quant method.)
func ProbeAVI(rs io.ReadSeeker) (*Headers, error) {
	vid, err := riff.ExtractFrame(rs, 0.10)
	if err != nil {
		return nil, err
	}
	// VOL config may live in strf extradata and/or inline before the first VOP;
	// scan extradata followed by the sample.
	stream := append(append([]byte(nil), vid.Extradata...), vid.Sample...)
	vol, vop, _, err := m4v.ParseHeaders(stream)
	if err != nil {
		return nil, err
	}
	return &Headers{FourCC: vid.FourCC, VOL: vol, VOP: vop}, nil
}

// DecodeAVIFrame demuxes and decodes the first I-VOP of an AVI to a Frame.
func DecodeAVIFrame(rs io.ReadSeeker) (*m4v.Frame, error) {
	vid, err := riff.ExtractFrame(rs, 0.10)
	if err != nil {
		return nil, err
	}
	stream := append(append([]byte(nil), vid.Extradata...), vid.Sample...)
	vol, vop, r, err := m4v.ParseHeaders(stream)
	if err != nil {
		return nil, err
	}
	frame, err := m4v.DecodeIVOP(r, vol, vop)
	if frame != nil {
		return frame, nil // best-effort: return partial frame even on error
	}
	return nil, err
}

// DecodeAVIFirstFrame demuxes and decodes the first I-VOP of an AVI to an image.
func DecodeAVIFirstFrame(rs io.ReadSeeker) (image.Image, error) {
	frame, err := DecodeAVIFrame(rs)
	if err != nil {
		return nil, err
	}
	return frame.YCbCr(), nil
}
