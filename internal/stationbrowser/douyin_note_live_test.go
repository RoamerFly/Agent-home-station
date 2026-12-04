package stationbrowser

import (
	"encoding/json"
	"testing"
)

func TestDouyinNoteLivePhotosBindsMotionToSamePostAndPhoto(t *testing.T) {
	const work = "7391234567890123456"
	const unrelated = "7391234567890123457"
	const first = "https://v26-web.douyinvod.com/live-original.mp4"
	frames := `7:["$","$L9",null,{"awemeId":"` + unrelated + `","aweme":{"statusCode":0,"detail":{"awemeId":"` + unrelated + `","images":[{"video":{"duration":4000,"playAddr":[{"src":"https://v26-web.douyinvod.com/unrelated.mp4"}]}},{}]}}}]
8:["$","$L9",null,{"awemeId":"` + work + `","aweme":{"statusCode":0,"detail":{"awemeId":"` + work + `","video":{"duration":7000,"playAddr":[{"src":"https://v26-web.douyinvod.com/bgm.mp4"}]},"images":[{"video":{"duration":4343,"playAddr":[{"src":"https://invalid.example/wrong.mp4"},{"src":"` + first + `"}]}},{"video":"$undefined"}]}}}]
`
	chunk := func(raw string) string {
		payload, err := json.Marshal([]any{1, raw})
		if err != nil {
			t.Fatal(err)
		}
		return "self.__pace_f.push(" + string(payload) + ");"
	}
	middle := len(frames) - 20
	scripts := []string{chunk(frames[:middle]), chunk(frames[middle:])}
	got, valid := douyinNoteLivePhotos(scripts, work, 2)
	if !valid || len(got) != 2 || got[0] != first || got[1] != "" {
		t.Fatalf("public note motion: valid=%t photos=%v", valid, got)
	}
	if _, valid := douyinNoteLivePhotos(scripts, work, 3); valid {
		t.Fatal("different photo count accepted")
	}
	if _, valid := douyinNoteLivePhotos(append(scripts, chunk(frames)), work, 2); valid {
		t.Fatal("ambiguous duplicated post accepted")
	}
}
