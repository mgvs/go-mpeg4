# go-mpeg4 — implementation spec

Pure-Go MPEG-4 Part 2 (Visual) **intra-frame** decoder for video thumbnails.
Companion to `go-openh264` (H.264). Same philosophy: no cgo, no external binaries,
decode the **first keyframe** to an image.

## 1. Goal & scope

Produce an `image.Image` from the first **I-VOP** of an MPEG-4 Part 2 stream
(Xvid / DivX5 / MS-MPEG4), as found in `.avi` (and occasionally `.mp4`/`.mkv`)
files. Thumbnails only — no playback, no encoder.

**In scope (I-VOP only):**
- VOS / VO / VOL / VOP header parsing; short-header (H.263-compatible) variant.
- Intra macroblock layer: MCBPC/CBPY, DC/AC VLC coefficient decoding (TCOEF),
  inverse scan (zigzag / alternate-horizontal / alternate-vertical).
- Dequantization: H.263 method (method 1) and MPEG method (method 2, with
  quant matrices).
- 8×8 inverse DCT.
- Intra DC & AC prediction across neighbouring blocks (left / top, gradient).
- 4:2:0 YCbCr reconstruction → `image.Image`.

**Out of scope (not needed for a keyframe):** P/B-VOP, motion compensation, GMC,
half/quarter-pel, deblocking & post-filters (deringing/deblocking), interlace,
sprites, data-partitioned & reversible-VLC error resilience beyond what an I-VOP
needs, B-VOP.

## 2. Codec note (why a separate decoder)

MPEG-4 Part 2 is **not** H.264 (Part 10). Different entropy coding (VLC only, no
CABAC/CAVLC), **8×8 floating/integer DCT** (not the 4×4 integer transform),
block-based DC/AC prediction, H.263-style quantization. So this is its own module,
not an extension of `go-openh264`.

## 3. Package layout (mirrors go-openh264)

```
go-mpeg4/
  bitstream/   bit reader (MSB-first), start-code scan, byte align
  riff/        RIFF/AVI demux: strf (extradata = VOL config) + first video frame
  m4v/         the decoder: VOL/VOP headers, MB layer, VLC, dequant, IDCT, pred
  decoder.go   high-level: config + first-frame → *Frame (package mpeg4)
  cmd/m4vdec/  CLI test util: .avi/.m4v → PNG/YUV
```

`Frame` mirrors go-openh264's: Y/Cb/Cr planes, crop, `YCbCr()` → image.

## 4. I-VOP decode pipeline (mapped to the reference)

Reference: OpenCORE `codecs_v2/video/m4v_h263/dec/src` (Apache-2.0).

1. **Config (VOL)** — `vop.cpp:DecodeVOLHeader`. Width/height, time increment
   resolution, quant type (method 1/2), quant matrices, short_header flag,
   `complexity_estimation`, etc. In AVI the VOL bytes live in the stream before
   the first VOP (or in `strf` extradata); we scan for `VIDEO_OBJECT_LAYER_START`.
2. **VOP header** — `vop.cpp:DecodeVOPHeader` (or `DecodeShortHeader`). vop_coding_type
   (must be I), `vop_quant` (initial QP), rounding, etc.
3. **MB loop** — `combined_decode.cpp:DecodeFrameCombinedMode`:
   - `GetMBheader` — MCBPC (mb type + chroma CBP), `ac_pred_flag`, CBPY, dquant.
   - `GetMBData` — per 8×8 block: intra DC (VLC `vlc_decode.cpp` DC tables),
     AC coefficients (TCOEF VLC), inverse scan, dequant (`vlc_dequant.cpp`).
   - DC/AC prediction — `dcac_prediction.cpp` / `dec_pred_intra_dc.cpp`.
   - `BlockIDCT` (`idct.cpp` / `block_idct.cpp`) → add to reconstruction.
4. **Reconstruct** into Y (`yChan`), Cb (`uChan`), Cr (`vChan`) 4:2:0; crop to
   display size; convert to image.

Tables to port verbatim (values are from ISO/IEC 14496-2): `vlc_tab.cpp`
(coefficient VLCs), `zigzag_tab.cpp` (scan orders), default intra/inter quant
matrices, DC scaler tables (`cal_dc_scaler.cpp` / `scaling_tab.cpp`).

## 5. Reference → Go mapping

| OpenCORE source | Go target | Purpose |
|---|---|---|
| `bitstream.cpp` | `bitstream/` | bit reader, start codes, align |
| `vop.cpp` (VOL/VOP/short) | `m4v/headers.go` | sequence/layer/picture headers |
| `combined_decode.cpp`, `mb_utils.cpp` | `m4v/macroblock.go` | MB loop, GetMBheader/GetMBData |
| `vlc_decode.cpp`, `vlc_tab.cpp` | `m4v/vlc.go`, `m4v/vlc_tab.go` | DC/AC VLC decode + tables |
| `vlc_dequant.cpp` | `m4v/dequant.go` | H.263 & MPEG dequant |
| `idct.cpp`, `block_idct.cpp` | `m4v/idct.go` | 8×8 inverse DCT |
| `dcac_prediction.cpp`, `dec_pred_intra_dc.cpp` | `m4v/predict.go` | intra DC/AC prediction |
| `zigzag_tab.cpp` | `m4v/scan.go` | inverse scan tables |
| `cal_dc_scaler.cpp`, `scaling_tab.cpp` | `m4v/dcscaler.go` | DC scaler |
| `pvdec_api.cpp` (init/decode/dims) | `decoder.go` | high-level API |

Motion comp / post-filter / B-VOP files are **not** ported.

## 6. Phases

- **M0 — skeleton + headers. ✅ done.** Module, bitstream reader, RIFF/AVI demux,
  VOL+VOP header parse. All real Xvid/DivX AVIs report correct dimensions.
- **M1 — intra reconstruction. ✅ done, bit-exact.** VLC DC/AC (+3-mode escape),
  inverse scan, H.263/MPEG dequant, 8×8 IDCT, DC/AC prediction on a block grid,
  4:2:0 reconstruct. Verified against `ffmpeg -f rawvideo -pix_fmt yuv420p`: 5/5
  real AVIs (DownHouse/Island/Perelom/Q3movie/SuperPercy) match — 100 % exact
  bytes (DownHouse 99.99 %, ±1 IDCT rounding). **Compare raw YUV, not PNG** (PNG
  applies a studio→full range shift that hides equality).
- **M3 — integration into `cm`. ✅ done.** `thumb.VideoCover` routes `.avi`; codec
  `mpeg4` (Xvid/DivX5/DivX) → this decoder, others → icon fallback. AVI demux is
  in the module (`riff`).
- **M2 — variants. ⏳ not done (fallback to icon).** MS-MPEG4 v3 (DIV3) and v2
  (MP42) — different bitstream, a separate path. Short-header (H.263) intra.
  Resync markers (`resync_marker_disable=0`) — not handled; all sampled real
  files have them off, ffmpeg's own mpeg4 encoder turns them on by default.

## 7. Verification

Per phase, decode real user `.avi` files and compare the first frame against
`ffmpeg -i in.avi -frames:v 1 -f rawvideo -pix_fmt yuv420p ref.yuv`. Keep tiny
fixtures (`testdata/*.{avi,yuv}`) for regression, as in go-openh264.

Note: MPEG-4 IDCT is not bit-exact-specified the way H.264's integer transform is;
a conformant decoder may differ by ±1 from ffmpeg on some samples. Target visual
equality (thumbnail), with byte-exact where the stream/IDCT allow.

## 8. Licensing

Port of OpenCORE (PacketVideo) `m4v_h263/dec`, **Apache-2.0** → the module is
Apache-2.0 (`LICENSE`). `NOTICE` attributes PacketVideo/OpenCORE and ISO/IEC
14496-2. Comments cite the ISO/IEC 14496-2 standard for ported tables.
