// m4vdec — MPEG-4 Part 2 decoder test utility.
//
//	m4vdec input.avi
//
// M0: prints the VOL + first I-VOP header (dimensions, quantizer, quant method).
package main

import (
	"fmt"
	"image/png"
	"os"

	mpeg4 "github.com/mgvs/go-mpeg4"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: m4vdec <input.avi>")
		os.Exit(2)
	}
	f, err := os.Open(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, "open:", err)
		os.Exit(1)
	}
	defer f.Close()

	h, err := mpeg4.ProbeAVI(f)
	if err != nil {
		fmt.Fprintln(os.Stderr, "probe:", err)
		os.Exit(1)
	}
	quant := "H.263 (method 1)"
	if h.VOL.QuantType == 1 {
		quant = "MPEG (method 2)"
	}
	short := ""
	if h.VOL.ShortHeader {
		short = " short-header"
	}
	fmt.Printf("codec=%s%s  I-VOP %dx%d (coded %dx%d)  QP=%d  quant=%s  MBs=%dx%d\n",
		h.FourCC, short, h.VOL.DisplayWidth, h.VOL.DisplayHeight,
		h.VOL.Width, h.VOL.Height, h.VOP.Quantizer, quant,
		h.VOL.NMBPerRow, h.VOL.NMBPerCol)

	if len(os.Args) >= 3 {
		if _, err := f.Seek(0, 0); err != nil {
			fmt.Fprintln(os.Stderr, "seek:", err)
			os.Exit(1)
		}
		img, err := mpeg4.DecodeAVIFirstFrame(f)
		if err != nil {
			fmt.Fprintln(os.Stderr, "decode:", err)
			os.Exit(1)
		}
		out, err := os.Create(os.Args[2])
		if err != nil {
			fmt.Fprintln(os.Stderr, "create:", err)
			os.Exit(1)
		}
		defer out.Close()
		if err := png.Encode(out, img); err != nil {
			fmt.Fprintln(os.Stderr, "png:", err)
			os.Exit(1)
		}
		fmt.Println("saved:", os.Args[2])
	}
}
