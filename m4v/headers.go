// Package m4v decodes MPEG-4 Part 2 (Visual) intra frames (I-VOP) for thumbnails.
// Ported from OpenCORE m4v_h263/dec (Apache-2.0) and ISO/IEC 14496-2.
package m4v

import (
	"errors"

	"github.com/mgvs/go-mpeg4/bitstream"
)

// Start-code bytes (the value following the 00 00 01 prefix), and VOP types.
const (
	visualObjSeqStart = 0xB0
	visualObjSeqEnd   = 0xB1
	userDataStart     = 0xB2
	groupStart        = 0xB3
	visualObjStart    = 0xB5
	vopStart          = 0xB6
	// VOL start code is 0x20..0x2F (low nibble = vol_id); VO is 0x00..0x1F.
)

// VOP prediction (coding) types.
const (
	vopI = 0 // intra
	vopP = 1
	vopB = 2
	vopS = 3
)

const mbSize = 16

// Errors.
var (
	ErrNoVOL          = errors.New("mpeg4: no Video Object Layer header found")
	ErrNoVOP          = errors.New("mpeg4: no VOP header found")
	ErrUnsupported    = errors.New("mpeg4: unsupported stream feature")
	ErrNotIntra       = errors.New("mpeg4: first coded VOP is not intra")
	ErrShortHeaderNYI = errors.New("mpeg4: short header (H.263) not yet implemented")
)

// VOL holds the Video Object Layer parameters needed to decode a VOP.
type VOL struct {
	ID                   int
	Width, Height        int // coded size (multiple of 16)
	DisplayWidth         int
	DisplayHeight        int
	TimeIncResolution    int
	NbitsTimeIncRes      int
	QuantPrecision       int
	QuantType            int // 0: H.263 method, 1: MPEG method (quant matrices)
	IntraQuantMat        [64]int
	NonIntraQuantMat     [64]int
	ComplexityEstDisable int
	ComplexityEstMethod  int
	complexityText1      int
	complexityText2      int
	complexityMC         int
	ErrorResDisable      int
	DataPartitioning     int
	ReversibleVLC        int
	ShortHeader          bool
	Interlaced           bool // чересстрочный: на каждом MB читается dct_type (field/frame DCT)

	NMBPerRow int
	NMBPerCol int
	NTotalMB  int
}

// VOP holds the per-picture header parameters.
type VOP struct {
	PredictionType int
	Coded          bool
	RoundingType   int
	IntraDCVlcThr  int
	Quantizer      int
	FcodeForward   int
	AltVertScan    bool // alternate_vertical_scan_flag (interlaced)
}

// calcNumBits returns the number of bits needed to represent value (>=0).
func calcNumBits(value int) int {
	n := 0
	for value != 0 {
		n++
		value >>= 1
	}
	if n == 0 {
		return 1
	}
	return n
}

// ParseHeaders scans an elementary stream for the VOL header and the first coded
// VOP header, returning both. Short-header (H.263) streams are detected and
// reported via ErrShortHeaderNYI for now.
func ParseHeaders(data []byte) (*VOL, *VOP, *bitstream.Reader, error) {
	r := bitstream.New(data)
	vol := &VOL{}
	haveVOL := false

	for {
		code, ok := r.NextStartCode()
		if !ok {
			break
		}
		switch {
		case code >= 0x20 && code <= 0x2F: // video_object_layer_start_code
			vol.ID = int(code & 0x0F)
			if err := parseVOL(r, vol); err != nil {
				return nil, nil, nil, err
			}
			haveVOL = true
		case code == vopStart:
			if !haveVOL {
				return nil, nil, nil, ErrNoVOL
			}
			vop := &VOP{}
			if err := parseVOP(r, vol, vop); err != nil {
				return nil, nil, nil, err
			}
			if !vop.Coded {
				continue // skip not-coded VOPs, look for the next
			}
			if vop.PredictionType != vopI {
				return nil, nil, nil, ErrNotIntra
			}
			return vol, vop, r, nil
		case code == groupStart:
			// group_of_vop header — skip to next start code.
		case code == userDataStart, code == visualObjStart, code == visualObjSeqStart:
			// handled by scanning to the next start code
		}
	}
	if !haveVOL {
		return nil, nil, nil, ErrNoVOL
	}
	return nil, nil, nil, ErrNoVOP
}

// parseVOL parses the VOL body, positioned just after the 32-bit start code
// (so vol_id has already been consumed as the low nibble of the 4th byte).
func parseVOL(r *bitstream.Reader, vol *VOL) error {
	r.ReadBit()   // random_accessible_vol
	r.ReadBits(8) // video_object_type_indication (DivX/Xvid often 0 — don't validate)

	versionID := 1
	if r.ReadBit() == 1 { // is_object_layer_identifier
		versionID = int(r.ReadBits(4)) // video_object_layer_verid
		r.ReadBits(3)                  // priority
	}

	aspect := r.ReadBits(4) // aspect_ratio_info (DivX may set 0 — don't validate)
	if aspect == 0xF {      // extended_par
		r.ReadBits(8) // par_width
		r.ReadBits(8) // par_height
	}

	if r.ReadBit() == 1 { // vol_control_parameters
		if r.ReadBits(2) != 1 { // chroma_format (1 = 4:2:0)
			return ErrUnsupported
		}
		r.ReadBit()           // low_delay
		if r.ReadBit() == 1 { // vbv_parameters
			r.ReadBits(15)
			r.ReadBit()
			r.ReadBits(15)
			r.ReadBit()
			r.ReadBits(15)
			r.ReadBit()
			r.ReadBits(3)
			r.ReadBits(11)
			r.ReadBit()
			r.ReadBits(15)
			r.ReadBit()
		}
	}

	if r.ReadBits(2) != 0 { // video_object_layer_shape (0 = rectangular)
		return ErrUnsupported
	}
	if r.ReadBit() != 1 { // marker_bit
		return ErrUnsupported
	}

	vol.TimeIncResolution = int(r.ReadBits(16)) // vop_time_increment_resolution
	if vol.TimeIncResolution == 0 {
		return ErrUnsupported
	}
	vol.NbitsTimeIncRes = calcNumBits(vol.TimeIncResolution - 1)

	if r.ReadBit() != 1 { // marker_bit
		return ErrUnsupported
	}

	if r.ReadBit() == 1 { // fixed_vop_rate
		r.ReadBits(vol.NbitsTimeIncRes) // fixed_vop_time_increment
	}

	if r.ReadBit() != 1 { // marker_bit
		return ErrUnsupported
	}
	vol.DisplayWidth = int(r.ReadBits(13)) // video_object_layer_width
	vol.Width = (vol.DisplayWidth + 15) & -16
	if r.ReadBit() != 1 { // marker_bit
		return ErrUnsupported
	}
	vol.DisplayHeight = int(r.ReadBits(13)) // video_object_layer_height
	vol.Height = (vol.DisplayHeight + 15) & -16
	if r.ReadBit() != 1 { // marker_bit
		return ErrUnsupported
	}

	vol.Interlaced = r.ReadBit() == 1 // interlaced (field DCT на MB — см. decodeMB)
	r.ReadBit()                       // obmc_disable — OBMC affects only inter (P) frames; we decode intra

	// sprite_enable (1 бит в v1, 2 бита в v2): 1 = static sprite, 2 = GMC. Спрайт/GMC
	// затрагивают только S/P-кадры; для тамбнейла декодим I-VOP, поэтому достаточно
	// КОРРЕКТНО пропустить sprite-заголовок VOL и продолжить (а не падать).
	var spriteEnable int
	if versionID == 1 {
		spriteEnable = int(r.ReadBit())
	} else {
		spriteEnable = int(r.ReadBits(2))
	}
	if spriteEnable == 1 || (versionID != 1 && spriteEnable == 2) {
		if spriteEnable == 1 { // static sprite: размеры и координаты
			for i := 0; i < 4; i++ {
				r.ReadBits(13) // sprite_width/height/left/top
				r.ReadBit()    // marker_bit
			}
		}
		r.ReadBits(6) // no_of_sprite_warping_points
		r.ReadBits(2) // sprite_warping_accuracy
		r.ReadBit()   // sprite_brightness_change
		if spriteEnable == 1 {
			r.ReadBit() // low_latency_sprite_enable
		}
	}

	if r.ReadBit() != 0 { // not_8_bit
		return ErrUnsupported
	}
	vol.QuantPrecision = 5

	vol.QuantType = int(r.ReadBit()) // quant_type
	if vol.QuantType == 1 {
		loadQuantMatrix(r, &vol.IntraQuantMat, mpegIntraQuantDefault)
		loadQuantMatrix(r, &vol.NonIntraQuantMat, mpegNonIntraQuantDefault)
		vol.IntraQuantMat[0] = 0 // required for switched & MPEG quant
	}

	if versionID != 1 {
		r.ReadBit() // quarter_sample (qpel — затрагивает только inter MC; intra I-VOP не зависит)
	}

	vol.ComplexityEstDisable = int(r.ReadBit())
	if vol.ComplexityEstDisable == 0 {
		vol.ComplexityEstMethod = int(r.ReadBits(2))
		if vol.ComplexityEstMethod < 2 {
			if r.ReadBit() == 0 { // shape_complexity_estimation_disable
				return ErrUnsupported
			}
			if r.ReadBit() == 0 { // texture_complexity_estimation_set_1_disable
				vol.complexityText1 = int(r.ReadBits(4))
			}
			if r.ReadBit() != 1 { // marker_bit
				return ErrUnsupported
			}
			if r.ReadBit() == 0 { // texture_complexity_estimation_set_2_disable
				vol.complexityText2 = int(r.ReadBits(4))
			}
			if r.ReadBit() == 0 { // motion_compensation_complexity_disable
				vol.complexityMC = int(r.ReadBits(6))
			}
			if r.ReadBit() != 1 { // marker_bit
				return ErrUnsupported
			}
			if vol.ComplexityEstMethod == 1 {
				if r.ReadBit() == 0 { // version2_complexity_estimation_disable
					return ErrUnsupported
				}
			}
		}
	}

	vol.ErrorResDisable = int(r.ReadBit())  // resync_marker_disable
	vol.DataPartitioning = int(r.ReadBit()) // data_partitioned
	if vol.DataPartitioning == 1 {
		vol.ReversibleVLC = int(r.ReadBit())
		vol.ErrorResDisable = 0
	}

	if versionID != 1 {
		if r.ReadBit() != 0 { // newpred_enable
			return ErrUnsupported
		}
		if r.ReadBit() != 0 { // reduced_resolution_vop_enable
			return ErrUnsupported
		}
	}

	if r.ReadBit() != 0 { // scalability
		return ErrUnsupported
	}

	vol.NMBPerRow = vol.Width / mbSize
	vol.NMBPerCol = vol.Height / mbSize
	vol.NTotalMB = vol.NMBPerRow * vol.NMBPerCol
	return nil
}

// loadQuantMatrix reads load_quant_mat (1 bit); if set, reads up to 64 bytes in
// inverse-zigzag order (with the run-fill rule), else copies the default.
func loadQuantMatrix(r *bitstream.Reader, mat *[64]int, def [64]int) {
	if r.ReadBit() == 1 {
		i := 0
		var last int
		for i < 64 {
			v := int(r.ReadBits(8))
			mat[zigzagInv[i]] = v
			last = v
			i++
			if v == 0 {
				break
			}
		}
		for j := i; j < 64; j++ {
			mat[zigzagInv[j]] = last
		}
	} else {
		*mat = def
	}
}

// parseVOP parses the VOP header, positioned just after the 32-bit VOP start code.
func parseVOP(r *bitstream.Reader, vol *VOL, vop *VOP) error {
	vop.PredictionType = int(r.ReadBits(2)) // vop_coding_type

	for r.ReadBit() == 1 { // modulo_time_base
	}
	if r.ReadBit() != 1 { // marker_bit
		return ErrUnsupported
	}
	r.ReadBits(vol.NbitsTimeIncRes) // vop_time_increment
	if r.ReadBit() != 1 {           // marker_bit
		return ErrUnsupported
	}

	vop.Coded = r.ReadBit() == 1 // vop_coded
	if !vop.Coded {
		return nil
	}

	if vop.PredictionType == vopP || vop.PredictionType == vopS {
		vop.RoundingType = int(r.ReadBit()) // vop_rounding_type
	}

	if vol.ComplexityEstDisable == 0 && vol.ComplexityEstMethod < 2 {
		if (vol.complexityText1>>3)&1 == 1 {
			r.ReadBits(8) // intra
		}
		if vol.complexityText1&1 == 1 {
			r.ReadBits(8) // not_coded
		}
		if (vol.complexityText2>>3)&1 == 1 {
			r.ReadBits(8) // dct_coefs
		}
		if (vol.complexityText2>>2)&1 == 1 {
			r.ReadBits(8) // dct_lines
		}
		if (vol.complexityText2>>1)&1 == 1 {
			r.ReadBits(8) // vlc_symbols
		}
		if vol.complexityText2&1 == 1 {
			r.ReadBits(4) // vlc_bits
		}
		if vop.PredictionType != vopI {
			if (vol.complexityText1>>2)&1 == 1 {
				r.ReadBits(8)
			}
			if (vol.complexityText1>>1)&1 == 1 {
				r.ReadBits(8)
			}
			if (vol.complexityMC>>5)&1 == 1 {
				r.ReadBits(8)
			}
			if (vol.complexityMC>>4)&1 == 1 {
				r.ReadBits(8)
			}
			if (vol.complexityMC>>2)&1 == 1 {
				r.ReadBits(8)
			}
			if (vol.complexityMC>>1)&1 == 1 {
				r.ReadBits(8)
			}
			if vol.complexityMC&1 == 1 {
				r.ReadBits(8)
			}
		}
	}

	vop.IntraDCVlcThr = int(r.ReadBits(3)) // intra_dc_vlc_thr
	if vol.Interlaced {
		r.ReadBit()                        // top_field_first (для intra-кадра не используется)
		vop.AltVertScan = r.ReadBit() == 1 // alternate_vertical_scan_flag
	}
	vop.Quantizer = int(r.ReadBits(vol.QuantPrecision))
	if vop.Quantizer == 0 {
		return ErrUnsupported
	}

	if vop.PredictionType != vopI {
		fcode := int(r.ReadBits(3))
		if fcode < 1 {
			return ErrUnsupported
		}
		vop.FcodeForward = fcode
	}
	return nil
}
