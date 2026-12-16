package bilidesktop

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/draw"
	"image/gif"
	"image/jpeg"
	_ "image/png"
	"strings"

	"wechat-bot/internal/deepseek"
	"wechat-bot/internal/workbench/bilibili"
)

var errPicture = errors.New("附件无效、分辨率过大或格式暂不支持，未交给模型")

// Bound GIF allocation before DecodeAll. Each image descriptor may describe
// a subrectangle. Account for all of them, including disposal frames.
func boundedGIF(data []byte) bool {
	if len(data) < 13 {
		return false
	}
	table := func(b byte) int {
		if b&128 == 0 {
			return 0
		}
		return 3 << (1 + (b & 7))
	}
	n := 13 + table(data[10])
	frames, pixels := 0, 0
	for n < len(data) {
		tag := data[n]
		n++
		switch tag {
		case 0x3b:
			return frames > 0
		case 0x21:
			n++
		case 0x2c:
			if n+9 > len(data) {
				return false
			}
			frames++
			pixels += int(binary.LittleEndian.Uint16(data[n+4:])) * int(binary.LittleEndian.Uint16(data[n+6:]))
			if frames > 1024 || pixels > 48<<20 {
				return false
			}
			n += 10 + table(data[n+8])
		default:
			return false
		}
		for {
			if n >= len(data) {
				return false
			}
			size := int(data[n])
			n++
			if size == 0 {
				break
			}
			n += size
		}
	}
	return false
}

func sampleStill(src image.Image) (deepseek.Image, error) {
	bounds := src.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	longest := max(640, w, h)
	thumb := image.NewRGBA(image.Rect(0, 0, max(1, w*640/longest), max(1, h*640/longest)))
	draw.Draw(thumb, thumb.Bounds(), image.White, image.Point{}, draw.Src)
	if longest == 640 {
		draw.Draw(thumb, thumb.Bounds(), src, bounds.Min, draw.Over)
	} else {
		for y := 0; y < thumb.Rect.Dy(); y++ {
			for x := 0; x < thumb.Rect.Dx(); x++ {
				thumb.Set(x, y, src.At(bounds.Min.X+x*longest/640, bounds.Min.Y+y*longest/640))
			}
		}
	}
	var b bytes.Buffer
	if jpeg.Encode(&b, thumb, &jpeg.Options{Quality: 85}) != nil {
		return deepseek.Image{}, errPicture
	}
	return deepseek.Image{Data: b.Bytes(), MIME: "image/jpeg"}, nil
}

func sampleAttachment(ctx context.Context, a artwork) ([]deepseek.Image, error) {
	if a.MIME == "image/webp" {
		if len(a.Image) > 1<<20 {
			return nil, errPicture
		}
		return []deepseek.Image{{Data: a.Image, MIME: a.MIME}}, nil
	}
	cfg, kind, err := image.DecodeConfig(bytes.NewReader(a.Image))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 16000 || cfg.Height > 16000 || cfg.Width*cfg.Height > 16<<20 {
		return nil, errPicture
	}
	if kind != "gif" {
		src, _, e := image.Decode(bytes.NewReader(a.Image))
		if e != nil {
			return nil, errPicture
		}
		frame, e := sampleStill(src)
		return []deepseek.Image{frame}, e
	}
	if !boundedGIF(a.Image) {
		return nil, errPicture
	}
	g, e := gif.DecodeAll(bytes.NewReader(a.Image))
	if e != nil || len(g.Image) == 0 {
		return nil, errPicture
	}
	canvas := image.NewRGBA(image.Rect(0, 0, cfg.Width, cfg.Height))
	var result []deepseek.Image
	last := len(g.Image) - 1
	for i, frame := range g.Image {
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		r := frame.Bounds()
		var previous *image.RGBA
		if g.Disposal[i] == gif.DisposalPrevious {
			previous = image.NewRGBA(r)
			draw.Draw(previous, r, canvas, r.Min, draw.Src)
		}
		draw.Draw(canvas, r, frame, r.Min, draw.Over)
		if i == 0 || i == last/2 || i == last {
			sample, e := sampleStill(canvas)
			if e != nil {
				return nil, e
			}
			result = append(result, sample)
		}
		switch g.Disposal[i] {
		case gif.DisposalBackground:
			draw.Draw(canvas, r, image.Transparent, image.Point{}, draw.Src)
		case gif.DisposalPrevious:
			draw.Draw(canvas, r, previous, r.Min, draw.Src)
		}
	}
	return result, nil
}

// Only a saved, verified review target can select bytes, never a browser URL.
func (l *Library) PictureFrames(ctx context.Context, mid, login, id string, t bilibili.ReviewTarget, index int) ([]deepseek.Image, error) {
	keys := strings.Fields(t.Keys)
	if t.Missing || len(keys) != t.Pictures || index < 0 || index >= len(keys) || !l.CurrentLogin(mid, login) {
		return nil, errChanged
	}
	db, e := l.open(ctx)
	if e != nil {
		return nil, e
	}
	a, e := l.picture(ctx, db, account{MID: mid}, id, keys[index])
	db.Close()
	if e != nil {
		return nil, e
	}
	return sampleAttachment(ctx, a)
}
