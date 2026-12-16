package workbenchlink

import (
	"bytes"
	"image"
	"image/jpeg"
	"math"
	"testing"

	"wechat-bot/internal/deepseek"
)

func TestVideoObservationScope(t *testing.T) {
	var raw bytes.Buffer
	if e := jpeg.Encode(&raw, image.NewGray(image.Rect(0, 0, 24, 16)), nil); e != nil {
		t.Fatal(e)
	}
	v := VideoOverview{Duration: 12}
	var frames []deepseek.Image
	for i := 0; i < OverviewFrames; i++ {
		v.Times = append(v.Times, float64(i)+.5)
		frames = append(frames, deepseek.Image{Data: raw.Bytes()})
	}
	if _, e := v.Prompt(frames); e != nil {
		t.Fatal(e)
	}
	if _, e := v.Prompt(frames[:11]); e == nil {
		t.Fatal("incomplete overview")
	}
	for _, at := range []float64{-1, 1.5, math.NaN(), 12} {
		v.Times[0] = at
		if _, e := v.Prompt(frames); e == nil {
			t.Fatal("invalid sample time", at)
		}
	}
	v.Times[0] = .5
	for _, bad := range [][]byte{nil, raw.Bytes()[:raw.Len()/2], append(raw.Bytes(), make([]byte, OverviewFrameBytes)...)} {
		frames[5].Data = bad
		if _, e := v.Prompt(frames); e == nil {
			t.Fatal("malformed frame accepted")
		}
	}
	items := []InterestWork{{ID: "BV1DEMO00001", Observation: "可见画面", AID: "internal-only"}}
	if InterestMessages(items, false) != nil {
		t.Fatal("unauthorized video context")
	}
	if text := InterestMessages(items, true); len(text) != 1 || bytes.Contains([]byte(text[0]["content"]), []byte("internal-only")) {
		t.Fatal(text)
	}
}
