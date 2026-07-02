package m4v

import "github.com/mgvs/go-mpeg4/bitstream"

// DecodeIVOP decodes the intra picture into a Frame. r must be positioned just
// after the VOP start code (as returned by ParseHeaders).
func DecodeIVOP(r *bitstream.Reader, vol *VOL, vop *VOP) (*Frame, error) {
	f := newFrame(vol)
	d := &decoder{
		r: r, vol: vol, vop: vop, f: f,
		qp: vop.Quantizer,
	}
	d.lumaW = vol.NMBPerRow * 2
	d.lumaH = vol.NMBPerCol * 2
	d.luma = make([]blkPred, d.lumaW*d.lumaH)
	d.cb = make([]blkPred, vol.NMBPerRow*vol.NMBPerCol)
	d.cr = make([]blkPred, vol.NMBPerRow*vol.NMBPerCol)

	totalMB := vol.NMBPerRow * vol.NMBPerCol
	// Resync markers (video packets) are present when resync_marker_disable == 0.
	// Each packet after the first starts with a resync marker + video_packet_header
	// that re-establishes the macroblock number and quant, and breaks DC/AC
	// prediction (error resilience). Data-partitioned / reversible-VLC packets use
	// a different layout we don't decode.
	resync := vol.ErrorResDisable == 0 && vol.DataPartitioning == 0
	mbNum := 0
	for mbNum < totalMB {
		mbx, mby := mbNum%vol.NMBPerRow, mbNum/vol.NMBPerRow
		if err := d.decodeMB(mbx, mby); err != nil {
			return f, err // return partial frame on error
		}
		mbNum++
		// Video-packet boundary: a resync marker (≥16 zero bits + a 1) starts the
		// next packet — no valid macroblock VLC begins with 16 zeros.
		if resync && mbNum < totalMB && atResyncMarker(r) {
			next, ok := d.readVideoPacketHeader(totalMB)
			if !ok {
				return f, nil // best-effort: return what decoded so far
			}
			mbNum = next
			d.resetPrediction()
		}
	}
	return f, nil
}

// atResyncMarker reports whether the reader is positioned at a video-packet
// boundary: MPEG-4 stuffs a "0" then "1"s up to the next byte boundary
// (next_resync_marker), after which the resync marker is 16 zero bits + a 1.
func atResyncMarker(r *bitstream.Reader) bool {
	// Stuffing fills 1..8 bits to the next byte boundary (a full byte when already
	// aligned): a "0" followed by (pad-1) "1"s. Then the 16-zero resync marker + 1.
	pad := 8 - r.BitPos()&7
	need := pad + 17
	if r.BitsLeft() < need {
		return false
	}
	bits := r.PeekBits(need)
	if bits>>17 != uint32((1<<(pad-1))-1) { // stuffing = 0 then (pad-1) ones
		return false
	}
	return (bits>>1)&0xFFFF == 0 // the 16-bit resync marker is all zeros
}

// readVideoPacketHeader consumes the stuffing + resync marker + video_packet_header
// and returns the macroblock number the next packet starts at.
func (d *decoder) readVideoPacketHeader(totalMB int) (int, bool) {
	r := d.r
	r.Skip(8 - r.BitPos()&7)                     // skip stuffing (1..8 bits) to the byte-aligned marker
	for r.BitsLeft() > 0 && r.PeekBits(1) == 0 { // skip the 16 resync-marker zeros
		r.Skip(1)
	}
	if r.BitsLeft() < 1 {
		return 0, false
	}
	r.Skip(1) // the terminating 1 bit of the resync marker
	nbits := bitsForCount(totalMB)
	if r.BitsLeft() < nbits+6 {
		return 0, false
	}
	mbNum := int(r.ReadBits(nbits)) // macroblock_number
	d.qp = int(r.ReadBits(5))       // quant_scale
	if r.ReadBit() == 1 {           // header_extension_code
		for r.BitsLeft() > 0 && r.ReadBit() == 1 { // modulo_time_base (1s then 0)
		}
		r.Skip(1)                         // marker_bit
		r.ReadBits(d.vol.NbitsTimeIncRes) // vop_time_increment
		r.Skip(1)                         // marker_bit
		r.ReadBits(2)                     // vop_coding_type (I-VOP = 00)
		r.ReadBits(3)                     // intra_dc_vlc_thr
		if d.vol.Interlaced {
			r.ReadBits(2) // top_field_first + alternate_vertical_scan
		}
	}
	if mbNum < 0 || mbNum >= totalMB {
		return 0, false
	}
	return mbNum, true
}

// resetPrediction breaks DC/AC intra prediction at a video-packet boundary by
// marking every block unavailable (predictors fall back to the default).
func (d *decoder) resetPrediction() {
	for i := range d.luma {
		d.luma[i].avail = false
	}
	for i := range d.cb {
		d.cb[i].avail = false
	}
	for i := range d.cr {
		d.cr[i].avail = false
	}
}

// bitsForCount returns the number of bits to hold values 0..n-1.
func bitsForCount(n int) int {
	b := 1
	for (1 << b) < n {
		b++
	}
	return b
}

// blkPred stores per-8×8-block prediction data: dequantized DC and the quantized
// first AC row/column, plus the block's QP. avail=false → not coded intra.
type blkPred struct {
	dc    int
	acRow [7]int
	acCol [7]int
	qp    int
	avail bool
}

type decoder struct {
	r      *bitstream.Reader
	vol    *VOL
	vop    *VOP
	f      *Frame
	qp     int
	lumaW  int
	lumaH  int
	luma   []blkPred // 2*mbW × 2*mbH
	cb, cr []blkPred // mbW × mbH
}

func abs(a int) int {
	if a < 0 {
		return -a
	}
	return a
}

// decodeMB decodes one intra macroblock at (mbx, mby).
func (d *decoder) decodeMB(mbx, mby int) error {
	mcbpc := decodeMCBPCIntra(d.r)
	if mcbpc == vlcError {
		return ErrUnsupported
	}
	mode := mbTypeMode[mcbpc&7]
	cbpc := (mcbpc >> 4) & 3

	acPred := false
	if mode&intraMask != 0 {
		acPred = d.r.ReadBit() == 1
	}
	cbpy := decodeCBPY(d.r, true)
	if cbpy < 0 {
		return ErrUnsupported
	}
	if mode&qMask != 0 { // INTRA_Q: mb_qp_delta
		dq := [4]int{-1, -2, 1, 2}[d.r.ReadBits(2)]
		d.qp += dq
		if d.qp < 1 {
			d.qp = 1
		} else if d.qp > 31 {
			d.qp = 31
		}
	}
	dctType := false
	if d.vol.Interlaced { // dct_type: 1 = field DCT (люма-блоки разложены по полям)
		dctType = d.r.ReadBit() == 1
	}
	cbp := cbpy<<2 | cbpc // bit (5-comp) set → block has AC coefficients

	for comp := 0; comp < 6; comp++ {
		luma := comp < 4
		var coef [64]int32

		// 1. intra DC differential.
		coef[0] = int32(decodePredictedIntraDC(d.r, luma))

		// 2. DC/AC prediction (and direction selection).
		dcScaler := calcDCScaler(d.qp, luma)
		dir, pred := d.predict(mbx, mby, comp, acPred, dcScaler, &coef)

		// 3. AC coefficients (if this block is coded).
		coded := cbp&(1<<(5-comp)) != 0
		if coded {
			scan := selectScan(acPred, dir)
			i := 1
			for {
				t, ok := decodeTCOEFIntra(d.r)
				if !ok {
					return ErrUnsupported
				}
				i += t.run
				if i >= 64 {
					break
				}
				k := scan[i]
				if t.sign == 1 {
					coef[k] -= int32(t.level)
				} else {
					coef[k] += int32(t.level)
				}
				i++
				if t.last == 1 {
					break
				}
			}
		}

		// 4. store quantized AC row/col for future prediction (before dequant).
		d.storePred(pred, &coef)

		// 5. dequant.
		dequantIntra(&coef, d.qp, dcScaler)
		pred.dc = int(coef[0]) // dequantized DC for neighbour prediction
		pred.qp = d.qp
		pred.avail = true

		// 6. IDCT + write pixels.
		idct8x8(&coef)
		d.reconstruct(mbx, mby, comp, &coef, dctType)
	}
	return nil
}

// blockAt returns the prediction grid, stride and index for a component block.
func (d *decoder) blockAt(mbx, mby, comp int) (grid []blkPred, stride, idx int) {
	switch {
	case comp < 4:
		bx := mbx*2 + (comp & 1)
		by := mby*2 + (comp >> 1)
		return d.luma, d.lumaW, by*d.lumaW + bx
	case comp == 4:
		return d.cb, d.vol.NMBPerRow, mby*d.vol.NMBPerRow + mbx
	default:
		return d.cr, d.vol.NMBPerRow, mby*d.vol.NMBPerRow + mbx
	}
}

// predict applies DC/AC prediction to coef, returns the chosen direction
// (0=horizontal/left, 1=vertical/top) and the current block's pred slot.
func (d *decoder) predict(mbx, mby, comp int, acPred bool, dcScaler int, coef *[64]int32) (int, *blkPred) {
	grid, stride, idx := d.blockAt(mbx, mby, comp)
	cur := &grid[idx]
	bx := idx % stride
	by := idx / stride

	get := func(x, y int) *blkPred {
		if x < 0 || y < 0 || x >= stride || y*stride+x >= len(grid) {
			return nil
		}
		b := &grid[y*stride+x]
		if !b.avail {
			return nil
		}
		return b
	}
	dcOf := func(b *blkPred) int {
		if b == nil {
			return midGray
		}
		return b.dc
	}
	A := get(bx-1, by)   // left
	B := get(bx-1, by-1) // top-left
	C := get(bx, by-1)   // top
	dcA, dcB, dcC := dcOf(A), dcOf(B), dcOf(C)

	var dir int
	var predDC int
	if abs(dcA-dcB) < abs(dcB-dcC) {
		predDC, dir = dcC, 1
	} else {
		predDC, dir = dcA, 0
	}
	if !acPred {
		dir = 0
	}

	// DC prediction (rounded division by dc_scaler).
	coef[0] += int32(divRound(predDC, dcScaler))

	if acPred {
		if dir == 1 && C != nil { // from top row
			for i := 1; i < 8; i++ {
				coef[i] += int32(scaleAC(C.acRow[i-1], C.qp, d.qp))
			}
		} else if dir == 0 && A != nil { // from left column
			for i := 1; i < 8; i++ {
				coef[i<<3] += int32(scaleAC(A.acCol[i-1], A.qp, d.qp))
			}
		}
	}
	return dir, cur
}

// storePred records the quantized first AC row/column for future prediction.
func (d *decoder) storePred(p *blkPred, coef *[64]int32) {
	for i := 0; i < 7; i++ {
		p.acRow[i] = int(coef[i+1])      // raster positions 1..7
		p.acCol[i] = int(coef[(i+1)<<3]) // raster positions 8,16,..56
	}
}

// reconstruct clamps the IDCT output and writes it into the frame planes.
func (d *decoder) reconstruct(mbx, mby, comp int, coef *[64]int32, fieldDCT bool) {
	var plane []byte
	var stride, ox, oy int
	rowStep := 1
	switch {
	case comp < 4:
		plane, stride = d.f.Y, d.f.Width
		ox = mbx*16 + (comp&1)*8
		if fieldDCT {
			// field DCT: 16 строк MB разложены по полям — блоки 0,1 = верхнее поле
			// (чётные строки), 2,3 = нижнее (нечётные). Строки блока ложатся через одну.
			oy, rowStep = mby*16+(comp>>1), 2
		} else {
			oy = mby*16 + (comp>>1)*8
		}
	case comp == 4:
		plane, stride = d.f.Cb, d.f.Width/2
		ox, oy = mbx*8, mby*8
	default:
		plane, stride = d.f.Cr, d.f.Width/2
		ox, oy = mbx*8, mby*8
	}
	for y := 0; y < 8; y++ {
		row := (oy+y*rowStep)*stride + ox
		for x := 0; x < 8; x++ {
			v := coef[y*8+x]
			if v < 0 {
				v = 0
			} else if v > 255 {
				v = 255
			}
			plane[row+x] = byte(v)
		}
	}
}

const midGray = 1024

// divRound returns round(n / dWith) with .5 rounding away from zero handled like
// the reference ((n + d/2)/d for n>=0).
func divRound(n, dd int) int {
	if dd == 0 {
		return 0
	}
	if n < 0 {
		return -((-n + dd/2) / dd)
	}
	return (n + dd/2) / dd
}

// scaleAC scales a neighbour's quantized AC coefficient by neighbourQP/curQP.
func scaleAC(ac, nQP, curQP int) int {
	if ac == 0 || curQP == 0 {
		return ac
	}
	val := ac * nQP
	half := curQP >> 1
	if val < 0 {
		return (val - half) / curQP
	}
	return (val + half) / curQP
}

// selectScan picks the inverse-scan table: classic if no AC prediction; vertical
// if predicting from the left (dir 0); horizontal if from the top (dir 1).
func selectScan(acPred bool, dir int) *[64]int {
	if !acPred {
		return &zigzagInv
	}
	if dir == 0 {
		return &zigzagVInv
	}
	return &zigzagHInv
}

// dequantIntra dequantizes an intra block in place (H.263 method): DC via the DC
// scaler, AC via QP*(2*level+1) adjusted for QP parity, clipped to [-2048,2047].
func dequantIntra(coef *[64]int32, qp, dcScaler int) {
	coef[0] *= int32(dcScaler)
	for k := 1; k < 64; k++ {
		c := coef[k]
		if c == 0 {
			continue
		}
		var sgn int32 = 1
		if c < 0 {
			sgn = -1
		}
		t := int32(qp)*(2*c+sgn) - sgn + int32(qp&1)*sgn
		if t > 2047 {
			t = 2047
		} else if t < -2048 {
			t = -2048
		}
		coef[k] = t
	}
}

// calcDCScaler — cal_dc_scaler from the reference.
func calcDCScaler(qp int, luma bool) int {
	if luma {
		switch {
		case qp > 0 && qp < 5:
			return 8
		case qp > 4 && qp < 9:
			return 2 * qp
		case qp > 8 && qp < 25:
			return qp + 8
		default:
			return 2*qp - 16
		}
	}
	switch {
	case qp > 0 && qp < 5:
		return 8
	case qp > 4 && qp < 25:
		return (qp + 13) >> 1
	default:
		return qp - 6
	}
}
