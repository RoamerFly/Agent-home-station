package bilidesktop

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/gif"
	"strings"
	"testing"

	"wechat-bot/internal/workbench/bilibili"
)

func TestPicturesInThread(t *testing.T) {
	row := func(raw string) map[string]any {
		var r map[string]any
		dec := json.NewDecoder(strings.NewReader(raw))
		dec.UseNumber()
		if e := dec.Decode(&r); e != nil {
			t.Fatal(e)
		}
		return comment(r)
	}
	r := row(`{"rpid":101,"mid":101,"content":{"pictures":[{"img_src":"//cover.hdslb.com/bfs/img.png?signature=private"},{"img_src":"https://cover.hdslb.com/bfs/img.png"}]}}`)
	child := row(`{"rpid":106,"mid":302,"root":101,"parent":101,"content":{"message":"[动画]","emote":{"[动画]":{"gif_url":"//cover.hdslb.com/bfs/a.gif"},"[未使用]":{"gif_url":"//cover.hdslb.com/bfs/b.gif"}}}}`)
	if pictureContent(r)["image_sources"] != "https://cover.hdslb.com/bfs/img.png" {
		t.Fatal("unstable sources")
	}
	pictureContent(r)["image_keys"] = "root"
	pictureContent(child)["image_keys"] = "child"
	s := bilibili.Snapshot{Checked: 1, Roots: []map[string]any{r}, Threads: map[string][]map[string]any{"101": {child}}}
	review := func() bilibili.ReviewTarget {
		set, e := s.Review("101")
		if e != nil || len(set.Items) != 1 {
			t.Fatal(e, set)
		}
		return set.Items[0]
	}
	first := review()
	if first.Pictures != 2 || first.RootPictures != 1 || first.Keys != "root\nchild\n" || first.Missing {
		t.Fatal(first)
	}
	file, e := s.Export("BV1DEMO00001")
	data, _ := json.Marshal(file)
	if e != nil || bytes.Contains(data, []byte("hdslb")) || bytes.Count(data, []byte("离线文件未包含评论图片")) != 2 {
		t.Fatal(string(data), e)
	}
	pictureContent(r)["missing_image"] = true
	if !review().Missing {
		t.Fatal("hidden missing parent")
	}
	pictureContent(r)["image_sources"] = "https://cover.hdslb.com/bfs/changed.png"
	if review().Identity == first.Identity {
		t.Fatal("same text, different root image")
	}
}

func TestPictureSamplingGuards(t *testing.T) {
	var encoded bytes.Buffer
	img := image.NewPaletted(image.Rect(0, 0, 40, 40), color.Palette{color.Black, color.White})
	if e := gif.Encode(&encoded, img, nil); e != nil {
		t.Fatal(e)
	}
	data := encoded.Bytes()
	for i := 0; i < len(data); i++ {
		if boundedGIF(data[:i]) {
			t.Fatal("truncated", i)
		}
	}
	if !boundedGIF(data) {
		t.Fatal("complete")
	}
	data[6], data[7] = 255, 255
	for _, a := range []artwork{{Image: data, MIME: "image/gif"}, {Image: []byte(strings.Repeat("x", 1<<20+1)), MIME: "image/webp"}} {
		if _, e := sampleAttachment(t.Context(), a); e == nil {
			t.Fatal("unbounded picture")
		}
	}
}
