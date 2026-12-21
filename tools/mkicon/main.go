// mkicon 把 PNG logo 转成多尺寸 ICO（PNG 载荷格式）。
// 自动裁掉透明/近白边缘，图标有效内容最大化。
// 用法: go run ./tools/mkicon <logo.png> <out.ico>
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"

	"golang.org/x/image/draw"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: mkicon <in.png> <out.ico>")
		os.Exit(1)
	}
	src, err := os.ReadFile(os.Args[1])
	if err != nil {
		panic(err)
	}
	img, err := png.Decode(bytes.NewReader(src))
	if err != nil {
		panic(err)
	}

	sq := squareify(trim(img))
	sizes := []int{16, 24, 32, 48, 64, 128, 256}
	var payloads [][]byte
	for _, s := range sizes {
		payloads = append(payloads, scaleTo(sq, s))
	}
	if err := os.WriteFile(os.Args[2], buildICO(payloads), 0644); err != nil {
		panic(err)
	}
	fmt.Printf("written %s (%d sizes, trimmed to %v)\n",
		os.Args[2], len(sizes), sq.Bounds().Dx())
}

// isBg 判断像素是否是背景：透明或近白。
func isBg(c color.Color) bool {
	r, g, b, a := c.RGBA()
	if a>>8 < 32 {
		return true // 透明（RGBA 返回 16 位 alpha）
	}
	return r>>8 > 242 && g>>8 > 242 && b>>8 > 242 // 近白
}

// trim 裁掉四周的背景边缘。
func trim(img image.Image) image.Image {
	b := img.Bounds()
	minX, minY := b.Max.X, b.Max.Y
	maxX, maxY := b.Min.X, b.Min.Y
	found := false
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if isBg(img.At(x, y)) {
				continue
			}
			found = true
			if x < minX {
				minX = x
			}
			if y < minY {
				minY = y
			}
			if x+1 > maxX {
				maxX = x + 1
			}
			if y+1 > maxY {
				maxY = y + 1
			}
		}
	}
	if !found {
		return img
	}
	return img.(interface {
		SubImage(image.Rectangle) image.Image
	}).SubImage(image.Rect(minX, minY, maxX, maxY))
}

// squareify 把内容居中放到正方形透明画布上，四周留 3% 边距。
func squareify(img image.Image) image.Image {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	side := max(w, h)
	margin := side * 3 / 100
	side += margin * 2
	dst := image.NewRGBA(image.Rect(0, 0, side, side))
	ox := (side - w) / 2
	oy := (side - h) / 2
	draw.Draw(dst, image.Rect(ox, oy, ox+w, oy+h), img, b.Min, draw.Over)
	return dst
}

func scaleTo(img image.Image, size int) []byte {
	dst := image.NewRGBA(image.Rect(0, 0, size, size))
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, img.Bounds(), draw.Over, nil)
	var buf bytes.Buffer
	png.Encode(&buf, dst)
	return buf.Bytes()
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// buildICO 生成 PNG 载荷的 ICO 文件（Vista+ 支持）。
func buildICO(payloads [][]byte) []byte {
	var out bytes.Buffer
	out.Write([]byte{0, 0}) // reserved
	out.Write([]byte{1, 0}) // type: icon
	binary.Write(&out, binary.LittleEndian, uint16(len(payloads)))
	offset := 6 + 16*len(payloads)
	for _, p := range payloads {
		img, _ := png.DecodeConfig(bytes.NewReader(p))
		w, h := byte(img.Width%256), byte(img.Height%256)
		out.Write([]byte{w, h, 0, 0}) // w,h(0=256), 色板, 保留
		out.Write([]byte{1, 0})       // planes
		out.Write([]byte{32, 0})      // bpp
		binary.Write(&out, binary.LittleEndian, uint32(len(p)))
		binary.Write(&out, binary.LittleEndian, uint32(offset))
		offset += len(p)
	}
	for _, p := range payloads {
		out.Write(p)
	}
	return out.Bytes()
}
