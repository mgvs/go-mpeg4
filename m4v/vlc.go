package m4v

import "github.com/mgvs/go-mpeg4/bitstream"

// Variable-length code tables and decoders, ported from OpenCORE m4v_h263/dec
// (vlc_decode.cpp, vlc_tab.cpp; Apache-2.0) — values per ISO/IEC 14496-2.

// vlcShort is one {value, length} VLC entry.
type vlcShort struct {
	val    int
	length int
}

const vlcError = -1

// Macroblock modes (ISO/IEC 14496-2 / mp4def.h).
const (
	modeInter   = 0x16
	modeInterQ  = 0x17
	modeInter4V = 0x14
	modeIntra   = 0x08
	modeIntraQ  = 0x09
	modeSkipped = 0x3F
)

const (
	intraMask = 0x08
	qMask     = 0x01
)

// mbTypeMode maps (MCBPC & 7) → macroblock mode.
var mbTypeMode = [...]int{modeInter, modeInterQ, modeInter4V, modeIntra, modeIntraQ, modeSkipped}

// mcbpcIntra — intra MCBPC table, indexed by the 6-bit code (peek 9 bits >> 3).
var mcbpcIntra = []vlcShort{
	{vlcError, 0},
	{20, 6}, {36, 6}, {52, 6}, {4, 4}, {4, 4}, {4, 4},
	{4, 4}, {19, 3}, {19, 3}, {19, 3}, {19, 3}, {19, 3},
	{19, 3}, {19, 3}, {19, 3}, {35, 3}, {35, 3}, {35, 3},
	{35, 3}, {35, 3}, {35, 3}, {35, 3}, {35, 3}, {51, 3},
	{51, 3}, {51, 3}, {51, 3}, {51, 3}, {51, 3}, {51, 3},
	{51, 3},
}

// cbpyTab — CBPY table, indexed by the 6-bit peek.
var cbpyTab = [48]vlcShort{
	{vlcError, 0}, {vlcError, 0}, {6, 6}, {9, 6}, {8, 5}, {8, 5}, {4, 5}, {4, 5},
	{2, 5}, {2, 5}, {1, 5}, {1, 5}, {0, 4}, {0, 4}, {0, 4}, {0, 4},
	{12, 4}, {12, 4}, {12, 4}, {12, 4}, {10, 4}, {10, 4}, {10, 4}, {10, 4},
	{14, 4}, {14, 4}, {14, 4}, {14, 4}, {5, 4}, {5, 4}, {5, 4}, {5, 4},
	{13, 4}, {13, 4}, {13, 4}, {13, 4}, {3, 4}, {3, 4}, {3, 4}, {3, 4},
	{11, 4}, {11, 4}, {11, 4}, {11, 4}, {7, 4}, {7, 4}, {7, 4}, {7, 4},
}

// decodeMCBPCIntra returns the intra MCBPC value, or vlcError.
func decodeMCBPCIntra(r *bitstream.Reader) int {
	code := int(r.PeekBits(9))
	if code < 8 {
		return vlcError
	}
	code >>= 3
	if code >= 32 {
		r.Skip(1)
		return 3 // most common: INTRA, cbpc=0
	}
	r.Skip(mcbpcIntra[code].length)
	return mcbpcIntra[code].val
}

// decodeCBPY returns the 4-bit luma coded-block-pattern (intra=1 for intra MBs).
func decodeCBPY(r *bitstream.Reader, intra bool) int {
	code := int(r.PeekBits(6))
	var cbpy int
	if code < 2 {
		return -1
	} else if code >= 48 {
		r.Skip(2)
		cbpy = 15
	} else {
		r.Skip(cbpyTab[code].length)
		cbpy = cbpyTab[code].val
	}
	if !intra {
		cbpy = 15 - cbpy
	}
	return cbpy & 15
}

// decodeLumaDCSize implements the exact if-ladder for luminance dct_dc_size.
func decodeLumaDCSize(r *bitstream.Reader) int {
	code := int(r.PeekBits(11))
	if code == 1 {
		r.Skip(11)
		return 12
	}
	code >>= 1
	if code == 1 {
		r.Skip(10)
		return 11
	}
	code >>= 1
	if code == 1 {
		r.Skip(9)
		return 10
	}
	code >>= 1
	if code == 1 {
		r.Skip(8)
		return 9
	}
	code >>= 1
	if code == 1 {
		r.Skip(7)
		return 8
	}
	code >>= 1
	if code == 1 {
		r.Skip(6)
		return 7
	}
	code >>= 1
	if code == 1 {
		r.Skip(5)
		return 6
	}
	code >>= 1
	if code == 1 {
		r.Skip(4)
		return 5
	}
	code >>= 1
	switch code {
	case 1:
		r.Skip(3)
		return 4
	case 2:
		r.Skip(3)
		return 3
	case 3:
		r.Skip(3)
		return 0
	}
	code >>= 1
	switch code {
	case 2:
		r.Skip(2)
		return 2
	case 3:
		r.Skip(2)
		return 1
	}
	return 0
}

// decodeChromaDCSize implements the if-ladder for chrominance dct_dc_size.
func decodeChromaDCSize(r *bitstream.Reader) int {
	code := int(r.PeekBits(13))
	code >>= 1
	for n := 12; n >= 4; n-- { // sizes 12..4: unary 0..01 of length n
		if code == 1 {
			r.Skip(n)
			return n
		}
		code >>= 1
	}
	if code == 1 { // size 3
		r.Skip(3)
		return 3
	}
	code >>= 1
	// remaining: size = 3 - code over 2 bits → sizes 0/1/2
	r.Skip(2)
	return 3 - code
}

// decodePredictedIntraDC reads dct_dc_size + the DC differential (the residual
// before prediction). Returns the signed delta. Ported from
// PV_DecodePredictedIntraDC.
func decodePredictedIntraDC(r *bitstream.Reader, luma bool) int {
	var dcSize int
	if luma {
		dcSize = decodeLumaDCSize(r)
	} else {
		dcSize = decodeChromaDCSize(r)
	}
	if dcSize == 0 {
		return 0
	}
	code := int(r.ReadBits(dcSize))
	firstBit := code >> (dcSize - 1)
	var delta int
	if firstBit == 0 { // negative
		delta = -(code ^ ((1 << dcSize) - 1))
	} else {
		delta = code
	}
	if dcSize > 8 {
		r.ReadBit() // marker bit
	}
	return delta
}
