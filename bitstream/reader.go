// Package bitstream is an MSB-first bit reader over an MPEG-4 Part 2 / H.263
// elementary stream, with byte alignment and start-code scanning.
package bitstream

// Reader reads bits most-significant-first from a byte slice.
type Reader struct {
	data []byte
	pos  int // bit position from the start
}

// New returns a Reader over data.
func New(data []byte) *Reader { return &Reader{data: data} }

// BitPos returns the current bit offset from the start of the stream.
func (r *Reader) BitPos() int { return r.pos }

// BytePos returns the current byte offset (rounded down).
func (r *Reader) BytePos() int { return r.pos >> 3 }

// Len returns the total number of bits in the stream.
func (r *Reader) Len() int { return len(r.data) * 8 }

// BitsLeft returns how many bits remain.
func (r *Reader) BitsLeft() int { return len(r.data)*8 - r.pos }

// ReadBit reads one bit (0 or 1). Past the end it returns 0.
func (r *Reader) ReadBit() uint32 {
	if r.pos >= len(r.data)*8 {
		r.pos++
		return 0
	}
	b := r.data[r.pos>>3]
	bit := uint32(b>>(7-uint(r.pos&7))) & 1
	r.pos++
	return bit
}

// ReadBits reads n bits (0..32) MSB-first.
func (r *Reader) ReadBits(n int) uint32 {
	var v uint32
	for i := 0; i < n; i++ {
		v = v<<1 | r.ReadBit()
	}
	return v
}

// PeekBits returns the next n bits without consuming them.
func (r *Reader) PeekBits(n int) uint32 {
	save := r.pos
	v := r.ReadBits(n)
	r.pos = save
	return v
}

// Skip advances by n bits.
func (r *Reader) Skip(n int) { r.pos += n }

// ByteAligned reports whether the position is on a byte boundary.
func (r *Reader) ByteAligned() bool { return r.pos&7 == 0 }

// Align advances to the next byte boundary.
func (r *Reader) Align() {
	if r.pos&7 != 0 {
		r.pos = (r.pos + 7) &^ 7
	}
}

// NextStartCode advances to the byte after the next 00 00 01 prefix and returns
// the start-code value byte (the byte following the prefix) and true. Search
// begins at the next byte boundary. Returns (0,false) if none is found.
func (r *Reader) NextStartCode() (uint8, bool) {
	r.Align()
	i := r.pos >> 3
	for i+3 < len(r.data) {
		if r.data[i] == 0 && r.data[i+1] == 0 && r.data[i+2] == 1 {
			code := r.data[i+3]
			r.pos = (i + 4) << 3 // positioned just after the start-code byte
			return code, true
		}
		i++
	}
	return 0, false
}

// FindStartCodePrefix advances to the start of the next 00 00 01 prefix (so the
// next 32 bits are 00 00 01 xx). Returns false if not found.
func (r *Reader) FindStartCodePrefix() bool {
	r.Align()
	i := r.pos >> 3
	for i+2 < len(r.data) {
		if r.data[i] == 0 && r.data[i+1] == 0 && r.data[i+2] == 1 {
			r.pos = i << 3
			return true
		}
		i++
	}
	return false
}
