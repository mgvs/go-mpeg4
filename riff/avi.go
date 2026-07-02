// Package riff is a minimal RIFF/AVI demuxer: it locates the first video stream,
// its codec fourcc and extradata, and reads the first video data chunk (the
// keyframe sample) — enough to decode a thumbnail. It reads only the start of
// the file (header list + first movi chunk), not the whole movie.
package riff

import (
	"encoding/binary"
	"errors"
	"io"
)

// Video holds what a decoder needs from an AVI: the codec fourcc, optional
// codec extradata (bytes after BITMAPINFOHEADER in strf), and the first video
// sample bytes.
type Video struct {
	FourCC    string // e.g. "XVID", "DX50", "DIV3"
	Width     int
	Height    int
	Extradata []byte
	Sample    []byte // first video data chunk (keyframe)
}

var (
	ErrNotAVI   = errors.New("riff: not a RIFF/AVI file")
	ErrNoVideo  = errors.New("riff: no video stream found")
	ErrNoSample = errors.New("riff: no video sample found")
)

const maxChunk = 64 << 20 // sanity cap for a single chunk we buffer

// fourcc reads 4 bytes as a string.
func readFourCC(r io.Reader) (string, error) {
	var b [4]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return "", err
	}
	return string(b[:]), nil
}

// ExtractFirstFrame parses an AVI and returns the first video sample plus the
// codec fourcc / extradata of the first video stream.
func ExtractFirstFrame(rs io.ReadSeeker) (*Video, error) {
	return ExtractFrame(rs, 0)
}

// ExtractFrame demuxes the codec config + a keyframe sample near `fraction` of
// the video (0 = the first frame). The returned Sample is self-contained: the
// VOL/VOS header prefix from the first sample followed by the chosen keyframe.
func ExtractFrame(rs io.ReadSeeker, fraction float64) (*Video, error) {
	var hdr [12]byte
	if _, err := io.ReadFull(rs, hdr[:]); err != nil {
		return nil, ErrNotAVI
	}
	if string(hdr[0:4]) != "RIFF" || string(hdr[8:12]) != "AVI " {
		return nil, ErrNotAVI
	}

	v := &Video{}
	streamIdx := -1
	curStream := -1
	videoStream := -1
	var moviDataStart, moviSize int64

scan:
	for {
		fcc, size, err := readChunkHeader(rs)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch fcc {
		case "LIST":
			listType, err := readFourCC(rs)
			if err != nil {
				return nil, err
			}
			bodyEnd := int64(size - 4)
			switch listType {
			case "hdrl":
				if err := parseHdrl(rs, bodyEnd, v, &streamIdx, &curStream, &videoStream); err != nil {
					return nil, err
				}
			case "movi":
				// Record where movi data begins, then skip it to reach idx1.
				if moviDataStart, err = rs.Seek(0, io.SeekCurrent); err != nil {
					return nil, err
				}
				moviSize = bodyEnd
				if err := skip(rs, int64(pad(uint32(bodyEnd)))); err != nil {
					moviSize = -1 // truncated — no idx1 reachable
				}
			default:
				if err := skip(rs, int64(pad(uint32(bodyEnd)))); err != nil {
					return nil, err
				}
			}
		case "idx1":
			idx := make([]byte, size)
			if _, err := io.ReadFull(rs, idx); err != nil {
				return nil, err
			}
			if sample, ok := sampleFromIdx(rs, idx, moviDataStart, videoStream, fraction); ok {
				v.Sample = sample
				return v, nil
			}
			// idx1 is the last meaningful chunk and sampleFromIdx may have moved the
			// read position into movi; stop scanning and use the linear fallback
			// rather than reinterpreting movi bytes as chunk headers.
			break scan
		default:
			if err := skip(rs, int64(pad(size))); err != nil {
				return nil, err
			}
		}
	}
	// No usable idx1 — fall back to a linear scan over movi.
	if moviDataStart > 0 && moviSize > 0 {
		if _, err := rs.Seek(moviDataStart, io.SeekStart); err == nil {
			if sample, err := keyframeSample(rs, moviSize, videoStream, fraction); err == nil {
				v.Sample = sample
				return v, nil
			}
		}
	}
	return nil, ErrNoSample
}

// idxEntry is one idx1 record: chunk id, flags, offset, length.
type idxEntry struct {
	ckid  string
	flags uint32
	off   uint32
	size  uint32
}

const aviifKeyframe = 0x10

// sampleFromIdx uses the idx1 index to pick the keyframe near `fraction` and
// returns the VOL prefix (from the first frame) + that keyframe's bytes. Returns
// (nil,false) if the index is unusable (caller falls back to a linear scan).
func sampleFromIdx(rs io.ReadSeeker, idx []byte, moviDataStart int64, videoStream int, fraction float64) ([]byte, bool) {
	n := len(idx) / 16
	if n == 0 || moviDataStart == 0 {
		return nil, false
	}
	// Resolve the (movi-relative vs absolute) offset convention: the first index
	// entry is the first chunk, which sits at moviDataStart.
	base := moviDataStart - int64(leU32(idx[8:]))

	var keyframes []idxEntry
	for i := 0; i < n; i++ {
		e := idxEntry{
			ckid:  string(idx[i*16 : i*16+4]),
			flags: leU32(idx[i*16+4:]),
			off:   leU32(idx[i*16+8:]),
			size:  leU32(idx[i*16+12:]),
		}
		if isVideoChunk(e.ckid, videoStream) && e.flags&aviifKeyframe != 0 && e.size > 0 && e.size <= maxChunk {
			keyframes = append(keyframes, e)
		}
	}
	if len(keyframes) == 0 {
		return nil, false
	}

	read := func(e idxEntry) ([]byte, bool) {
		if _, err := rs.Seek(base+int64(e.off)+8, io.SeekStart); err != nil { // +8: skip ckid+size
			return nil, false
		}
		buf := make([]byte, e.size)
		if _, err := io.ReadFull(rs, buf); err != nil {
			return nil, false
		}
		return buf, true
	}

	firstData, ok := read(keyframes[0])
	if !ok || !isIVOP(firstData) { // base/convention wrong → fall back
		return nil, false
	}
	if fraction <= 0 || len(keyframes) == 1 {
		return firstData, true
	}
	prefix := volPrefix(firstData)
	ti := int(float64(len(keyframes)) * fraction)
	if ti < 1 {
		ti = 1
	} else if ti >= len(keyframes) {
		ti = len(keyframes) - 1
	}
	data, ok := read(keyframes[ti])
	if !ok || !isIVOP(data) {
		return firstData, true
	}
	return append(append([]byte(nil), prefix...), data...), true
}

func leU32(b []byte) uint32 { return binary.LittleEndian.Uint32(b) }

// chunkRef is the file offset and size of one video data chunk in movi.
type chunkRef struct {
	off  int64
	size uint32
}

// ExtractFrameWhere returns a video frame near `fraction` for which isKey(frame)
// is true. It scans the movi chunks linearly and ignores idx1, whose keyframe
// flags are unreliable for some codecs (e.g. Cinepak marks inter frames as
// keyframes). The returned Sample is the raw chunk, self-contained for intra-only
// codecs such as Cinepak.
func ExtractFrameWhere(rs io.ReadSeeker, fraction float64, isKey func([]byte) bool) (*Video, error) {
	var hdr [12]byte
	if _, err := io.ReadFull(rs, hdr[:]); err != nil {
		return nil, ErrNotAVI
	}
	if string(hdr[0:4]) != "RIFF" || string(hdr[8:12]) != "AVI " {
		return nil, ErrNotAVI
	}
	v := &Video{}
	streamIdx, curStream, videoStream := -1, -1, -1
	var moviDataStart, moviSize int64
	for moviDataStart == 0 {
		fcc, size, err := readChunkHeader(rs)
		if err != nil {
			break
		}
		if fcc != "LIST" {
			if err := skip(rs, int64(pad(size))); err != nil {
				break
			}
			continue
		}
		listType, err := readFourCC(rs)
		if err != nil {
			return nil, err
		}
		bodyEnd := int64(size - 4)
		switch listType {
		case "hdrl":
			if err := parseHdrl(rs, bodyEnd, v, &streamIdx, &curStream, &videoStream); err != nil {
				return nil, err
			}
		case "movi":
			if moviDataStart, err = rs.Seek(0, io.SeekCurrent); err != nil {
				return nil, err
			}
			moviSize = bodyEnd
		default:
			if err := skip(rs, int64(pad(uint32(bodyEnd)))); err != nil {
				return nil, err
			}
		}
	}
	if moviDataStart <= 0 || moviSize <= 0 {
		return nil, ErrNoSample
	}
	if _, err := rs.Seek(moviDataStart, io.SeekStart); err != nil {
		return nil, err
	}
	chunks, err := collectVideoChunks(rs, moviSize, videoStream)
	if err != nil || len(chunks) == 0 {
		return nil, ErrNoSample
	}
	target := int(float64(len(chunks)) * fraction)
	for _, order := range [2][2]int{{target, len(chunks)}, {0, target}} {
		for i := order[0]; i < order[1] && i < len(chunks); i++ {
			if i < 0 {
				continue
			}
			data, derr := readChunkAt(rs, chunks[i])
			if derr != nil {
				continue
			}
			if isKey(data) {
				v.Sample = data
				return v, nil
			}
		}
	}
	if first, derr := readChunkAt(rs, chunks[0]); derr == nil {
		v.Sample = first
		return v, nil
	}
	return nil, ErrNoSample
}

// keyframeSample collects video chunk offsets in movi, then returns the bytes of
// a keyframe (I-VOP) near `fraction`, prefixed with the VOL/VOS header from the
// first chunk so the result is independently decodable.
func keyframeSample(rs io.ReadSeeker, end int64, videoStream int, fraction float64) ([]byte, error) {
	chunks, err := collectVideoChunks(rs, end, videoStream)
	if err != nil || len(chunks) == 0 {
		return nil, ErrNoSample
	}
	first, err := readChunkAt(rs, chunks[0])
	if err != nil {
		return nil, err
	}
	if fraction <= 0 || len(chunks) == 1 {
		return first, nil
	}
	prefix := volPrefix(first) // VOL/VOS header bytes (before the first VOP)

	target := int(float64(len(chunks)) * fraction)
	if target < 1 {
		target = 1
	}
	for i := target; i < len(chunks); i++ {
		data, err := readChunkAt(rs, chunks[i])
		if err != nil {
			break
		}
		if isIVOP(data) {
			return append(append([]byte(nil), prefix...), data...), nil
		}
	}
	return first, nil // no later keyframe found — fall back to the first frame
}

// collectVideoChunks walks movi recording each video chunk's data offset/size
// without reading the payloads.
func collectVideoChunks(rs io.ReadSeeker, end int64, videoStream int) ([]chunkRef, error) {
	var out []chunkRef
	read := int64(0)
	for read < end {
		pos, err := rs.Seek(0, io.SeekCurrent)
		if err != nil {
			return out, err
		}
		fcc, size, err := readChunkHeader(rs)
		if err != nil {
			break
		}
		read += 8
		if fcc == "LIST" { // 'rec ' grouping — descend
			if _, err := readFourCC(rs); err != nil {
				return out, err
			}
			read += 4
			continue
		}
		if isVideoChunk(fcc, videoStream) && size > 0 && size <= maxChunk {
			out = append(out, chunkRef{off: pos + 8, size: size})
		}
		psize := int64(pad(size))
		if err := skip(rs, psize); err != nil {
			break
		}
		read += psize
	}
	return out, nil
}

func readChunkAt(rs io.ReadSeeker, c chunkRef) ([]byte, error) {
	if _, err := rs.Seek(c.off, io.SeekStart); err != nil {
		return nil, err
	}
	buf := make([]byte, c.size)
	if _, err := io.ReadFull(rs, buf); err != nil {
		return nil, err
	}
	return buf, nil
}

// volPrefix returns the bytes of data up to the first VOP start code (00 00 01 B6)
// — i.e. the VOS/VO/VOL headers — or nil if no VOP marker is found.
func volPrefix(data []byte) []byte {
	for i := 0; i+3 < len(data); i++ {
		if data[i] == 0 && data[i+1] == 0 && data[i+2] == 1 && data[i+3] == 0xB6 {
			return data[:i]
		}
	}
	return nil
}

// isIVOP reports whether the sample begins (at its first VOP) with an intra VOP
// (vop_coding_type == 0).
func isIVOP(data []byte) bool {
	for i := 0; i+4 < len(data); i++ {
		if data[i] == 0 && data[i+1] == 0 && data[i+2] == 1 && data[i+3] == 0xB6 {
			return data[i+4]&0xC0 == 0 // top 2 bits = vop_coding_type; 00 = I-VOP
		}
	}
	return false
}

// readChunkHeader reads a 4cc + uint32 LE size.
func readChunkHeader(r io.Reader) (string, uint32, error) {
	var b [8]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return "", 0, err
	}
	return string(b[0:4]), binary.LittleEndian.Uint32(b[4:8]), nil
}

func pad(n uint32) uint32 { return n + (n & 1) }

func skip(rs io.ReadSeeker, n int64) error {
	_, err := rs.Seek(n, io.SeekCurrent)
	return err
}

// parseHdrl walks the hdrl LIST: avih + per-stream strl (strh/strf).
func parseHdrl(rs io.ReadSeeker, end int64, v *Video, streamIdx, curStream, videoStream *int) error {
	read := int64(0)
	for read < end {
		fcc, size, err := readChunkHeader(rs)
		if err != nil {
			return err
		}
		read += 8
		if fcc == "LIST" {
			listType, err := readFourCC(rs)
			if err != nil {
				return err
			}
			read += 4
			if listType == "strl" {
				*curStream++
				if err := parseStrl(rs, int64(size-4), v, *curStream, streamIdx, videoStream); err != nil {
					return err
				}
			} else {
				if err := skip(rs, int64(size-4)); err != nil {
					return err
				}
			}
			read += int64(size - 4)
		} else {
			if err := skip(rs, int64(pad(size))); err != nil {
				return err
			}
			read += int64(pad(size))
		}
	}
	return nil
}

// parseStrl reads one stream's strh (kind) and strf (format + extradata).
func parseStrl(rs io.ReadSeeker, end int64, v *Video, streamNo int, streamIdx, videoStream *int) error {
	read := int64(0)
	isVideo := false
	for read < end {
		fcc, size, err := readChunkHeader(rs)
		if err != nil {
			return err
		}
		read += 8
		psize := int64(pad(size))
		switch fcc {
		case "strh":
			buf := make([]byte, size)
			if _, err := io.ReadFull(rs, buf); err != nil {
				return err
			}
			if len(buf) >= 4 && string(buf[0:4]) == "vids" {
				isVideo = true
				if *videoStream < 0 {
					*videoStream = streamNo - 1 // 0-based stream number used in movi tags
				}
			}
			if size&1 == 1 {
				skip(rs, 1)
			}
			read += psize
		case "strf":
			buf := make([]byte, size)
			if _, err := io.ReadFull(rs, buf); err != nil {
				return err
			}
			if isVideo && v.FourCC == "" && len(buf) >= 40 {
				// BITMAPINFOHEADER: biSize(4) biWidth(4) biHeight(4) ... biCompression@16
				v.Width = int(int32(binary.LittleEndian.Uint32(buf[4:8])))
				v.Height = int(int32(binary.LittleEndian.Uint32(buf[8:12])))
				v.FourCC = string(buf[16:20])
				biSize := binary.LittleEndian.Uint32(buf[0:4])
				if int(biSize) <= len(buf) && biSize >= 40 {
					v.Extradata = append([]byte(nil), buf[biSize:]...)
				}
			}
			if size&1 == 1 {
				skip(rs, 1)
			}
			read += psize
		default:
			if err := skip(rs, psize); err != nil {
				return err
			}
			read += psize
		}
	}
	return nil
}

// isVideoChunk reports whether a movi chunk id is video data for the stream
// (tags "NNdc"/"NNdb"; NN = two ASCII digits of the stream number).
func isVideoChunk(fcc string, videoStream int) bool {
	if len(fcc) != 4 {
		return false
	}
	suffix := fcc[2:]
	if suffix != "dc" && suffix != "db" {
		return false
	}
	if videoStream < 0 {
		return true // unknown — accept the first compressed chunk
	}
	want := string([]byte{byte('0' + videoStream/10), byte('0' + videoStream%10)})
	return fcc[0:2] == want
}
