package companion

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"wechat-bot/internal/mcptools"
)

type spokenFixture struct {
	fail   error
	calls  int
	tools  []mcptools.Tool
	system string
	args   string
}

func (f *spokenFixture) List(context.Context) ([]mcptools.Tool, error) { panic("broad discovery") }
func (f *spokenFixture) ListSpokenReply(context.Context) ([]mcptools.Tool, error) {
	var tools []mcptools.Tool
	for _, name := range []string{"speech_synthesize", "station_speech_voices", "web_search", "server_windows_process", "music_local_start", "voice_library_list"} {
		tools = append(tools, mcptools.Tool{Name: name, InputSchema: json.RawMessage(`{"type":"object"}`)})
	}
	return tools, nil
}
func (f *spokenFixture) Call(_ context.Context, name string, args json.RawMessage) (string, error) {
	if name != "speech_synthesize" {
		panic(name)
	}
	f.calls++
	f.args = string(args)
	return "prepared", f.fail
}
func (f *spokenFixture) Chat(context.Context, string, []map[string]string) (string, error) {
	return `{"action":"reply","messages":["没有合成成功。"]}`, nil
}
func (f *spokenFixture) ChatFunctions(_ context.Context, system string, _ []map[string]string, tools []mcptools.Tool) (string, error) {
	f.tools = tools
	f.system = system
	if f.calls > 0 && f.fail == nil {
		return `{"action":"reply","messages":["收到"]}`, nil
	}
	if f.calls > 2 {
		return "", errors.New("unbounded speech loop")
	}
	return `{"action":"tool_batch","calls":[{"action":"tool","tool":"speech_synthesize","arguments":{"text":"早上好。"}},{"action":"tool","tool":"speech_synthesize","arguments":{"text":"今天晴。"}}]}`, nil
}
func TestSpokenReplyBounded(t *testing.T) {
	for _, tc := range []struct {
		failure error
		calls   int
	}{{nil, 1}, {errors.New("backend unavailable"), 1}, {errors.New("argument missing"), 1}} {
		f := &spokenFixture{fail: tc.failure}
		e, err := NewPreview(enabledConfig(), f, "policy")
		if err != nil {
			t.Fatal(err)
		}
		e.Tools = f
		e.MaxToolCalls = 6
		_, err = e.decide(t.Context(), "policy", []map[string]string{{"role": "user", "content": `{"kind":"current_message","text":"发语音","is_group":true}`}})
		if err != nil || f.calls != tc.calls || len(f.tools) != 2 || strings.Contains(f.system, "music_library_search") || !strings.Contains(f.args, `早上好。\n今天晴。`) {
			t.Fatalf("err=%v calls=%d tools=%v args=%s", err, f.calls, f.tools, f.args)
		}
	}
}
func TestSpokenReplyScope(t *testing.T) {
	for _, text := range []string{"用语音回复我", "给我发条语音！", "发语音", "读给我听"} {
		if !DirectSpokenReply(text) {
			t.Error(text)
		}
	}
	for _, text := range []string{"不要发语音", "支持发语音吗", "把歌转成语音", "转发语音", "发语音给他", "查天气用语音回复", "分三条发语音", "发语音 https://example.org"} {
		if DirectSpokenReply(text) {
			t.Error(text)
		}
	}
	a := `{"tool":"speech_synthesize","arguments":{"voice_id":"a","text":"一"}}`
	b := strings.Replace(a, `"a"`, `"b"`, 1)
	for _, other := range []string{b, strings.Replace(a, "一", strings.Repeat("话", 4000), 1), strings.Replace(a, "speech_synthesize", "another", 1)} {
		if len(combineSpeechBatch([]string{a, other})) != 2 {
			t.Fatal("merged incompatible calls")
		}
	}
}
