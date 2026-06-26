package m4v

import "math"

// idct8x8 performs an 8×8 inverse DCT in place on a 64-element block (row-major),
// rounding to integers. A standard separable float IDCT — adequate for thumbnails
// (MPEG-4 does not mandate a bit-exact IDCT).
var idctCos [8][8]float64

func init() {
	for x := 0; x < 8; x++ {
		for u := 0; u < 8; u++ {
			cu := 1.0
			if u == 0 {
				cu = 1.0 / math.Sqrt2
			}
			idctCos[x][u] = cu * math.Cos((2*float64(x)+1)*float64(u)*math.Pi/16)
		}
	}
}

func idct8x8(block *[64]int32) {
	var tmp [64]float64
	// rows
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			var s float64
			for u := 0; u < 8; u++ {
				s += idctCos[x][u] * float64(block[y*8+u])
			}
			tmp[y*8+x] = s * 0.5
		}
	}
	// columns
	for x := 0; x < 8; x++ {
		for y := 0; y < 8; y++ {
			var s float64
			for v := 0; v < 8; v++ {
				s += idctCos[y][v] * tmp[v*8+x]
			}
			block[y*8+x] = int32(math.Round(s * 0.5))
		}
	}
}
