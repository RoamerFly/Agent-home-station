package stationbrowser

import (
	"encoding/json"
	"strings"
)

const douyinNoteFlightLimit = 1 << 20

// The public note page embeds data frames as JSON arguments to __pace_f.push.
// Read those arguments as data without executing the inline JavaScript.
func douyinNoteLivePhotos(scripts []string, workID string, imageCount int) ([]string, bool) {
	if !douyinCommentID.MatchString(workID) || imageCount < 1 {
		return nil, false
	}
	var frames strings.Builder
	for _, script := range scripts {
		body, ok := strings.CutPrefix(strings.TrimSpace(script), "self.__pace_f.push(")
		if !ok {
			continue
		}
		body, ok = strings.CutSuffix(strings.TrimSuffix(body, ";"), ")")
		if !ok {
			continue
		}
		var envelope []json.RawMessage
		var chunk string
		if json.Unmarshal([]byte(body), &envelope) != nil || len(envelope) != 2 ||
			string(envelope[0]) != "1" || json.Unmarshal(envelope[1], &chunk) != nil {
			continue
		}
		if len(chunk) > douyinNoteFlightLimit-frames.Len() {
			return nil, false
		}
		frames.WriteString(chunk)
	}
	var matched []string
	for line := range strings.SplitSeq(frames.String(), "\n") {
		if !strings.Contains(line, workID) {
			continue
		}
		_, payload, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		var node []json.RawMessage
		if json.Unmarshal([]byte(payload), &node) != nil || len(node) != 4 || string(node[0]) != `"$"` {
			continue
		}
		var post struct {
			AwemeID string `json:"awemeId"`
			Aweme   struct {
				StatusCode *int `json:"statusCode"`
				Detail     struct {
					AwemeID string `json:"awemeId"`
					Images  []struct {
						Video json.RawMessage `json:"video"`
					} `json:"images"`
				} `json:"detail"`
			} `json:"aweme"`
		}
		if json.Unmarshal(node[3], &post) != nil || post.AwemeID != workID || post.Aweme.Detail.AwemeID != workID ||
			post.Aweme.StatusCode == nil || *post.Aweme.StatusCode != 0 || len(post.Aweme.Detail.Images) != imageCount {
			continue
		}
		motion := make([]string, imageCount)
		for idx, photo := range post.Aweme.Detail.Images {
			var video struct {
				Duration int `json:"duration"`
				PlayAddr []struct {
					Source string `json:"src"`
				} `json:"playAddr"`
			}
			if json.Unmarshal(photo.Video, &video) != nil || video.Duration <= 0 {
				continue
			}
			for _, candidate := range video.PlayAddr {
				if validDouyinLivePhotoURL(candidate.Source) {
					motion[idx] = candidate.Source
					break
				}
			}
		}
		if matched != nil {
			return nil, false
		}
		matched = motion
	}
	return matched, matched != nil
}
