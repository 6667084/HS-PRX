//go:build ignore

// gen-win-ico converts a square PNG icon (e.g. assets/icon-1024.png) into a standard
// multi-resolution Windows .ico file containing crisp bilinear-downsampled PNG entries
// (16, 24, 32, 48, 64, 128, 256 px) using only the Go standard library.
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintf(os.Stderr, "usage: go run scripts/gen-win-ico.go <input.png> <output.ico>\n")
		os.Exit(2)
	}
	inPath, outPath := os.Args[1], os.Args[2]
	f, err := os.Open(inPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "open %s: %v\n", inPath, err)
		os.Exit(1)
	}
	defer f.Close()

	src, err := png.Decode(f)
	if err != nil {
		fmt.Fprintf(os.Stderr, "decode png %s: %v\n", inPath, err)
		os.Exit(1)
	}

	sizes := []int{16, 24, 32, 48, 64, 128, 256}
	pngEntries := make([][]byte, 0, len(sizes))
	for _, sz := range sizes {
		dst := resizeBox(src, sz, sz)
		var buf bytes.Buffer
		if err := png.Encode(&buf, dst); err != nil {
			fmt.Fprintf(os.Stderr, "encode %dpx: %v\n", sz, err)
			os.Exit(1)
		}
		pngEntries = append(pngEntries, buf.Bytes())
	}

	var ico bytes.Buffer
	// ICONDIR header (6 bytes): reserved=0, type=1 (ICO), count=len(sizes)
	_ = binary.Write(&ico, binary.LittleEndian, uint16(0))
	_ = binary.Write(&ico, binary.LittleEndian, uint16(1))
	_ = binary.Write(&ico, binary.LittleEndian, uint16(len(sizes)))

	offset := uint32(6 + 16*len(sizes))
	for i, sz := range sizes {
		w := byte(sz)
		h := byte(sz)
		if sz == 256 {
			w, h = 0, 0
		}
		// ICONDIRENTRY (16 bytes)
		ico.WriteByte(w)
		ico.WriteByte(h)
		ico.WriteByte(0) // color count
		ico.WriteByte(0) // reserved
		_ = binary.Write(&ico, binary.LittleEndian, uint16(1))                    // planes
		_ = binary.Write(&ico, binary.LittleEndian, uint16(32))                   // bit count
		_ = binary.Write(&ico, binary.LittleEndian, uint32(len(pngEntries[i])))   // bytes in res
		_ = binary.Write(&ico, binary.LittleEndian, offset)                       // image offset
		offset += uint32(len(pngEntries[i]))
	}
	for _, entry := range pngEntries {
		ico.Write(entry)
	}

	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "mkdir: %v\n", err)
		os.Exit(1)
	}
	if err := os.WriteFile(outPath, ico.Bytes(), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "write %s: %v\n", outPath, err)
		os.Exit(1)
	}
}

// resizeBox performs area-averaging downsampling for clean, anti-aliased icons at small sizes.
func resizeBox(src image.Image, dstW, dstH int) *image.NRGBA {
	sb := src.Bounds()
	srcW := sb.Dx()
	srcH := sb.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	for y := 0; y < dstH; y++ {
		y0 := sb.Min.Y + (y*srcH)/dstH
		y1 := sb.Min.Y + ((y+1)*srcH+dstH-1)/dstH
		if y1 <= y0 {
			y1 = y0 + 1
		}
		if y1 > sb.Max.Y {
			y1 = sb.Max.Y
		}
		for x := 0; x < dstW; x++ {
			x0 := sb.Min.X + (x*srcW)/dstW
			x1 := sb.Min.X + ((x+1)*srcW+dstW-1)/dstW
			if x1 <= x0 {
				x1 = x0 + 1
			}
			if x1 > sb.Max.X {
				x1 = sb.Max.X
			}
			var rSum, gSum, bSum, aSum, count uint64
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					c := color.NRGBAModel.Convert(src.At(sx, sy)).(color.NRGBA)
					a := uint64(c.A)
					rSum += uint64(c.R) * a
					gSum += uint64(c.G) * a
					bSum += uint64(c.B) * a
					aSum += a
					count++
				}
			}
			if count == 0 || aSum == 0 {
				dst.SetNRGBA(x, y, color.NRGBA{})
				continue
			}
			avgA := uint8(aSum / count)
			dst.SetNRGBA(x, y, color.NRGBA{
				R: uint8(rSum / aSum),
				G: uint8(gSum / aSum),
				B: uint8(bSum / aSum),
				A: avgA,
			})
		}
	}
	return dst
}
