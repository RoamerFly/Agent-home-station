package companion

import (
	"encoding/json"
	"regexp"
	"strings"

	"wechat-bot/internal/mcptools"
)

// Match only a standalone request for spoken delivery. Mixed research,
// music, forwarding and separate-message requests retain their normal tools.
var spokenOnly = regexp.MustCompile(`^(请|麻烦你|你)?(给我|给我们|给大家)?(发|发送|回|来)(个|一条|一段|条|一个)?(微信)?语音(给我|回复|回答)?$|^(请|你)?(用|改用|直接用)?(微信)?语音(回复|回答|说|说话|回)(我|一下|给我听)?$|^(请)?(朗读这段话|读给我听|把这段话转成语音|把刚才的话转成语音)$`)

func DirectSpokenReply(text string) bool {
	text = strings.TrimSpace(UserRequestText(text))
	return spokenOnly.MatchString(strings.TrimRight(text, "。！!呀吧啊呢嘛 "))
}

func spokenReplyTools(all []mcptools.Tool) []mcptools.Tool {
	var out []mcptools.Tool
	station := false
	for _, t := range all {
		if t.Name == "station_speech_voices" {
			station = true
		}
	}
	for _, t := range all {
		switch t.Name {
		case "speech_synthesize", "station_speech_voices":
			out = append(out, t)
		case "voice_library_list", "voice_library_read":
			if !station {
				out = append(out, t)
			}
		}
	}
	return out
}

// Combine sibling calls only when every non-text option is identical.
// Different voices, controls or over-limit inputs keep their own calls.
func combineSpeechBatch(calls []string) []string {
	if len(calls) < 2 {
		return calls
	}
	var first string
	var parts []string
	var args map[string]json.RawMessage
	for i, raw := range calls {
		var call struct {
			Tool      string
			Arguments map[string]json.RawMessage
		}
		if json.Unmarshal([]byte(raw), &call) != nil || call.Tool != "speech_synthesize" {
			return calls
		}
		args = call.Arguments
		var text string
		if json.Unmarshal(args["text"], &text) != nil || strings.TrimSpace(text) == "" {
			return calls
		}
		delete(args, "text")
		options, _ := json.Marshal(args)
		if i > 0 && first != string(options) {
			return calls
		}
		first = string(options)
		parts = append(parts, strings.TrimSpace(text))
	}
	text := strings.Join(parts, "\n")
	if len(text) > 12000 {
		return calls
	}
	args["text"], _ = json.Marshal(text)
	body, _ := json.Marshal(args)
	if len(body) > 16<<10 {
		return calls
	}
	merged, _ := json.Marshal(map[string]any{"action": "tool", "tool": "speech_synthesize", "arguments": args})
	return []string{string(merged)}
}

const spokenPolicy = `
当前只需语音回复。根据本轮上下文把要说的短句合成一个 text，保留标点，一次调用 speech_synthesize。工作站默认声线省略 voice_id，指定声线时先核对授权目录，不能自行换声。长音频由微信适配器按时长分段。成功后直接在 reply.media_ids 中按顺序附上本次所有成品，不重复念文字。缺少工具或合成失败时如实简短说明，不联网找替代音频，不另起任务，不声称已送达。最终只输出 reply/silent JSON。`
