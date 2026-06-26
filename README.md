# go-mpeg4

An MPEG-4 Part 2 (Visual) decoder in **pure Go** — no cgo, no external binaries,
cross-platform. The goal is to produce a frame image from an MPEG-4 Part 2 stream
(Xvid / DivX 4+) using a single static pure-Go binary.

> "DivX" here means the **ISO MPEG-4 Part 2** codecs — DivX 4/5/6 (`DIVX`, `DX50`)
> and Xvid (`XVID`). It does **not** mean DivX ;-) 3.11 (`DIV3`/`MP43`), which is
> really MS-MPEG4 v3 and is handled by the separate **go-msmpeg4** package.

This is **not a full port** of any existing codec — it is a **decoder only** (no
encoder), and it implements just the subset needed to turn the first intra frame
(I-VOP) into an image, for video thumbnails. It cannot encode MPEG-4.

## Scope

- **In:** MPEG-4 Part 2 Simple / Advanced Simple Profile **I-VOP** (intra frame):
  VOL/VOP headers (long header), intra macroblocks, VLC DC/AC coefficients, 8×8
  inverse DCT, H.263 / MPEG dequantization, DC/AC intra prediction, 4:2:0
  reconstruction.
- **Out (not needed for a keyframe thumbnail):** P/B-VOP and motion compensation,
  GMC, quarter-pel, deblocking / post-filters, interlace, sprites. Short-header
  (H.263-compatible) streams are detected but not yet decoded (`ErrShortHeaderNYI`).
- **Not handled here:** the MS-MPEG4 family (v1/v2/v3 — DIV3, WMV1/WMV2) lives in
  the separate **go-msmpeg4** package, not in this decoder.

## Port references

- OpenCORE (PacketVideo, Apache-2.0) — `codecs_v2/video/m4v_h263/dec`
- The ISO/IEC 14496-2 (MPEG-4 Visual) specification

See [SPEC.md](SPEC.md) for the implementation plan and the reference-to-Go mapping.

## License

Apache-2.0 (see `LICENSE`, `NOTICE`).

## Tests

```sh
cd go-mpeg4 && go test ./...
```
