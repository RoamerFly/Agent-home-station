package webresearch

import (
	"bytes"
	"context"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"math"
	"sort"
	"strings"
	"time"

	_ "golang.org/x/image/webp"
)

// A small CPU nearest-neighbour model. Region histograms, foreground occupancy,
// gradient orientations and local binary patterns share a normalized 64x64 crop.
type signature struct {
	Hue     [28]float64
	Shape   [64]float64
	HOG     [128]float64
	Texture [16]float64
	Radial  [8]float64
}
type pixel struct {
	r, g, b, y float64
	fg         bool
}

func pixelAt(img image.Image, x, y int) pixel {
	r, g, b, a := img.At(img.Bounds().Min.X+x, img.Bounds().Min.Y+y).RGBA()
	f := func(c uint32) float64 { return float64(c+65535-a) / 65535 }
	p := pixel{r: f(r), g: f(g), b: f(b)}
	p.y = .299*p.r + .587*p.g + .114*p.b
	p.fg = p.y < .90 || max(p.r, p.g, p.b)-min(p.r, p.g, p.b) > .12
	return p
}
func (p pixel) bin() int {
	hi, lo := max(p.r, p.g, p.b), min(p.r, p.g, p.b)
	d := hi - lo
	if d < .09 {
		return 24 + min(3, int(p.y*4))
	}
	var h float64
	switch hi {
	case p.r:
		h = (p.g - p.b) / d
	case p.g:
		h = 2 + (p.b-p.r)/d
	default:
		h = 4 + (p.r-p.g)/d
	}
	k := int(math.Floor(h*2+12.5)) % 12
	if hi < .56 {
		k += 12
	}
	return k
}
func describe(b []byte) (signature, bool) {
	var s signature
	cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > 16000000/cfg.Height {
		return s, false
	}
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return s, false
	}
	sample := func(x, y int) pixel { return pixelAt(img, x*cfg.Width/128, y*cfg.Height/128) }
	var xs, ys [128]int
	total := 0
	for y := 0; y < 128; y++ {
		for x := 0; x < 128; x++ {
			if sample(x, y).fg {
				xs[x]++
				ys[y]++
				total++
			}
		}
	}
	bounds := func(hist [128]int) (int, int) {
		a, b := 0, 127
		for a < 127 && hist[a] < 4 {
			a++
		}
		for b > 0 && hist[b] < 4 {
			b--
		}
		if b <= a || total < 24 {
			return 0, 128
		}
		return a, b + 1 - a
	}
	x0, w := bounds(xs)
	y0, h := bounds(ys)
	var grid [64][64]pixel
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			p := sample(x0+x*w/64, y0+y*h/64)
			grid[y][x] = p
			if p.fg || total < 24 {
				s.Hue[p.bin()]++
				s.Shape[y/8*8+x/8]++
				s.Radial[min(7, int(math.Hypot(float64(x)-31.5, float64(y)-31.5)/5.66))]++
			}
		}
	}
	for y := 1; y < 63; y++ {
		for x := 1; x < 63; x++ {
			p := grid[y][x]
			l, r, t, b := grid[y][x-1].y, grid[y][x+1].y, grid[y-1][x].y, grid[y+1][x].y
			dx, dy := r-l, b-t
			mag := math.Hypot(dx, dy)
			if mag > .04 {
				k := int((math.Atan2(dy, dx)/math.Pi+1)*8+.5) % 8
				s.HOG[(y/16*4+x/16)*8+k] += mag
			}
			if p.fg {
				mask := 0
				for i, v := range []float64{l, r, t, b} {
					if v > p.y+.04 {
						mask |= 1 << i
					}
				}
				s.Texture[mask]++
			}
		}
	}
	for _, v := range [][]float64{s.Hue[:], s.Shape[:], s.HOG[:], s.Texture[:], s.Radial[:]} {
		sum := 0.0
		for _, x := range v {
			sum += x
		}
		if sum > 0 {
			for i := range v {
				v[i] /= sum
			}
		}
	}
	return s, true
}
func similarity(a, b *signature) int {
	overlap := func(x, y []float64) float64 {
		d := 0.0
		for i, v := range x {
			d += math.Abs(v - y[i])
		}
		return max(0, 1-d*.5)
	}
	color := overlap(a.Hue[:], b.Hue[:])
	shape := overlap(a.Shape[:], b.Shape[:])
	edge := overlap(a.HOG[:], b.HOG[:])
	texture := overlap(a.Texture[:], b.Texture[:])
	radial := overlap(a.Radial[:], b.Radial[:])
	// Squared affinity penalizes weak matches. This is not a probability.
	f := .32*color + .24*shape + .24*edge + .1*texture + .1*radial
	return int(math.Round(100 * f * f))
}

var decodeSlot = make(chan struct{}, 1)
var downloads = make(chan struct{}, 3)

func (e Engine) signatureFor(ctx context.Context, q Request, src string, data []byte) (*signature, string) {
	if len(data) == 0 {
		select {
		case downloads <- struct{}{}:
		case <-ctx.Done():
			return nil, "cancelled_or_timeout"
		}
		child, cancel := context.WithTimeout(ctx, time.Duration(q.SourceTimeout)*time.Second)
		p, _, code := e.readResource(child, src, q.Refresh, true)
		cancel()
		<-downloads
		if code != "" {
			return nil, code
		}
		data = p.body
	}
	select {
	case decodeSlot <- struct{}{}:
		defer func() { <-decodeSlot }()
	case <-ctx.Done():
		return nil, "cancelled_or_timeout"
	}
	if ctx.Err() != nil {
		return nil, "cancelled_or_timeout"
	}
	s, ok := describe(data)
	if !ok {
		return nil, "image_invalid_or_too_large"
	}
	return &s, ""
}
func (e Engine) compare(ctx context.Context, q Request, items []Item, r *Result) string {
	var ref *signature
	if q.Reference != "" || len(e.ReferenceBytes) > 0 {
		var code string
		ref, code = e.signatureFor(ctx, q, q.Reference, e.ReferenceBytes)
		if code != "" {
			return code
		}
	}
	unique := map[string]int{}
	var jobs []int
	for i, it := range items {
		if it.Image == "" || it.descriptor != nil {
			continue
		}
		if _, ok := unique[it.Image]; !ok {
			unique[it.Image] = i
			jobs = append(jobs, i)
		}
	}
	parallel(ctx, len(jobs), func(j int) {
		i := jobs[j]
		items[i].descriptor, _ = e.signatureFor(ctx, q, items[i].Image, nil)
	})
	scanned, missing := 0, 0
	for i := range items {
		it := &items[i]
		if it.Image == "" {
			continue
		}
		if j, ok := unique[it.Image]; ok {
			it.descriptor = items[j].descriptor
		}
		if it.descriptor == nil {
			if missing == 0 && ctx.Err() != nil {
				resume := q.ScanOffset + i
				r.NextScan = &resume
			}
			missing++
			r.Partial = true
			continue
		}
		if ref != nil {
			score := similarity(ref, it.descriptor)
			it.Similarity = &score
		}
		scanned++
	}
	if ref != nil {
		r.Stats.Compared = scanned
	}
	status := Outcome{Source: "image_comparison", Count: scanned}
	if ref == nil {
		status.Source = "image_index"
	}
	if scanned == 0 {
		r.Partial = true
		status.Error = "no_comparable_images"
	} else if missing > 0 {
		status.Error = "some_images_unavailable"
	}
	r.Sources = append(r.Sources, status)
	if len(jobs) > 0 && ctx.Err() == nil {
		e.remember(items)
	}
	intent := strings.Join(append([]string{q.Query}, q.Queries...), " ")
	sort.SliceStable(items, func(i, j int) bool {
		if q.Mode == "products" && fitsIntent(intent, items[i]) != fitsIntent(intent, items[j]) {
			return fitsIntent(intent, items[i])
		}
		if q.Mode == "products" && items[i].Size != items[j].Size && (items[i].Size == "listed_size" || items[j].Size == "listed_size") {
			return items[i].Size == "listed_size"
		}
		a, b := items[i].Similarity, items[j].Similarity
		return a != nil && (b == nil || *a > *b)
	})
	return ""
}
