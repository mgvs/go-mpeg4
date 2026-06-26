package m4v

import "github.com/mgvs/go-mpeg4/bitstream"

// tcoef is one decoded (run, level, last) texture coefficient event.
type tcoef struct {
	run   int
	level int // magnitude (sign applied separately)
	last  int
	sign  int
}

// dct3DLookup selects the intra DCT3D table entry for a 13-bit code.
func dct3DLookup(code int) *vlcTab2 {
	switch {
	case code >= 1024:
		return &dct3Dtab3[(code>>6)-16]
	case code >= 256:
		return &dct3Dtab4[(code>>3)-32]
	case code >= 16:
		return &dct3Dtab5[(code>>1)-8]
	}
	return nil
}

// decodeTCOEFIntra decodes one intra texture coefficient (run/level/last) with
// the 3-mode MPEG-4 escape. Ported from VlcDecTCOEFIntra.
func decodeTCOEFIntra(r *bitstream.Reader) (tcoef, bool) {
	var t tcoef
	code := int(r.PeekBits(13))
	tab := dct3DLookup(code)
	if tab == nil {
		return t, false
	}
	r.Skip(tab.length + 1)
	t.sign = (code >> (12 - tab.length)) & 1
	t.run = tab.run
	t.level = tab.level
	t.last = tab.last

	if tab.level != 0xFF { // not an escape
		return t, true
	}

	if t.sign == 0 {
		// escape mode 1: level offset
		code = int(r.PeekBits(13))
		tab = dct3DLookup(code)
		if tab == nil {
			return t, false
		}
		r.Skip(tab.length + 1)
		t.sign = (code >> (12 - tab.length)) & 1
		t.run = tab.run
		t.level = tab.level
		t.last = tab.last
		if (t.last == 0 && t.run > 14) || (t.last == 1 && t.run > 20) {
			return t, false
		}
		t.level += intraMaxLevel[t.last][t.run]
		return t, true
	}

	if r.ReadBit() == 0 {
		// escape mode 2: run offset
		code = int(r.PeekBits(13))
		tab = dct3DLookup(code)
		if tab == nil {
			return t, false
		}
		r.Skip(tab.length + 1)
		t.sign = (code >> (12 - tab.length)) & 1
		t.run = tab.run
		t.level = tab.level
		t.last = tab.last
		if t.last == 1 {
			if t.level > 8 {
				return t, false
			}
			t.run += intraMaxRun1[t.level] + 1
		} else {
			if t.level > 27 {
				return t, false
			}
			t.run += intraMaxRun0[t.level] + 1
		}
		return t, true
	}

	// escape mode 3: fixed-length code
	code = int(r.ReadBits(8))
	t.last = code >> 7
	t.run = (code >> 1) & 0x3F
	level := int(r.ReadBits(13)) >> 1
	if level >= 2048 {
		t.sign = 1
		t.level = 4096 - level
	} else {
		t.sign = 0
		t.level = level
	}
	return t, true
}
