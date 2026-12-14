package assistant

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"wechat-bot/internal/deepseek"
	"wechat-bot/internal/obslaunch"
	"wechat-bot/internal/workbench/bilibili"
	"wechat-bot/internal/workbench/projectbridge"
	"wechat-bot/internal/workbenchlink"
)

type Options struct {
	Revision string `json:"revision"`
	Source   string `json:"source"`
	Inherit  bool   `json:"inherit"`
	Role     string `json:"role"`
	Provider string `json:"provider"`
	Base     string `json:"base_url"`
	Model    string `json:"model"`
	Thinking string `json:"thinking"`
}

type settings struct {
	PreviousInheritance bool `json:"previous_inheritance,omitempty"`
	Options
	Key    string `json:"key"`
	LinkID string `json:"link_id,omitempty"`
}

type view struct {
	PreviousInheritance bool `json:"previous_inheritance,omitempty"`
	Options
	StationModel string `json:"station_model,omitempty"`
	Notice       string `json:"notice,omitempty"`
	HasKey       bool   `json:"has_key"`
	Ready        bool   `json:"ready"`
}

func (v settings) client() (*deepseek.Client, error) {
	if v.Source != "independent" || v.Inherit {
		return nil, errors.New("独立 AI 无法继承工作站人格")
	}
	u, err := url.Parse(v.Base)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(v.Base, "\\?#\r\n") || strings.HasSuffix(u.Path, "/chat/completions") || v.Model == "" {
		return nil, errors.New("请填写模型名称和服务基础地址，不要包含密钥、查询参数或 /chat/completions")
	}
	cfg := deepseek.Config{BaseURL: v.Base, Model: v.Model}
	switch v.Provider {
	case "deepseek":
		if v.Base != "https://api.deepseek.com" || !slices.Contains([]string{"off", "low", "high", "max"}, v.Thinking) {
			return nil, errors.New("请核对 DeepSeek 地址和思考设置")
		}
		enabled := v.Thinking != "off"
		cfg.ThinkingEnabled = &enabled
		if enabled {
			cfg.ReasoningEffort = v.Thinking
		}
	case "compatible":
		if v.Thinking != "off" {
			return nil, errors.New("兼容接口的思考参数由服务端控制")
		}
		cfg.Compatible = true
		cfg.AllowLoopbackHTTP = true
	default:
		return nil, errors.New("请选择服务商")
	}
	if v.Key == "" {
		if cfg.Compatible {
			c, e := deepseek.NewLocalCompatible(cfg)
			if e == nil {
				return c, nil
			}
		}
		return nil, errors.New("请填写密钥。免密服务仅支持 http://127.0.0.1:端口 或本机 IPv6 回环地址")
	}
	if strings.Contains(v.Base, v.Key) || strings.Contains(v.Model, v.Key) || strings.Contains(v.Role, v.Key) {
		return nil, errors.New("请只在密钥栏填写凭据")
	}
	c, e := deepseek.NewWithAPIKey(cfg, v.Key)
	if e != nil {
		return nil, errors.New("请检查模型、密钥格式和服务地址。远程服务须使用 HTTPS")
	}
	return c, nil
}

func (v settings) public() view {
	result := view{Options: v.Options, HasKey: v.Key != "", PreviousInheritance: v.PreviousInheritance}
	if result.Provider == "" {
		result.Provider = "compatible"
		result.Thinking = "off"
	}
	if v.Revision == "" {
		return result
	}
	if c, err := v.client(); err == nil {
		result.Ready = true
		c.CloseIdleConnections()
	}
	return result
}

func (s *Store) station(ctx context.Context, v settings, req workbenchlink.Request) (workbenchlink.Reply, error) {
	grant, err := workbenchlink.LoadFor(s.base, s.app)
	if err != nil || grant.ID != v.LinkID || !workbenchlink.CurrentFor(s.base, s.app, v.Revision) {
		return workbenchlink.Reply{}, workbenchlink.ErrOffline
	}
	return grant.Call(ctx, req)
}

func (s *Store) inspect(ctx context.Context, v settings) view {
	out := v.public()
	if v.Source == "station" {
		reply, err := s.station(ctx, v, workbenchlink.Request{Operation: "status"})
		if err != nil {
			out.Notice = err.Error()
		} else {
			out.StationModel = reply.Model
			out.Ready = true
		}
	}
	return out
}

func (s *Store) connect(ctx context.Context, in settings, probe bool) (view, error) {
	if in.Key != "" || in.Provider != "" || in.Base != "" || in.Model != "" || in.Thinking != "" || in.LinkID != "" {
		return view{}, errors.New("连接工作站时无需填写独立服务参数")
	}
	grant, err := workbenchlink.LoadFor(s.base, s.app)
	if err != nil {
		return view{}, err
	}
	reply, err := grant.Call(ctx, workbenchlink.Request{Operation: "status"})
	if err != nil {
		return view{}, err
	}
	if probe {
		return view{StationModel: reply.Model, Ready: true}, nil
	}
	var v settings
	err = s.record("model.bin", &v, func() error {
		if v.Revision != in.Revision {
			return errChanged
		}
		if v.Key != "" && strings.Contains(in.Role, v.Key) {
			return errors.New("请移除角色中包含的密钥")
		}
		v.Revision = rand.Text()
		v.PreviousInheritance = in.Inherit
		v.Source, v.LinkID, v.Inherit, v.Role = "station", grant.ID, in.Inherit, in.Role
		return nil
	})
	if err != nil {
		return view{}, err
	}
	out := v.public()
	out.StationModel, out.Ready = reply.Model, true
	return out, nil
}

func (s *Store) read() (settings, error) {
	var v settings
	err := s.record("model.bin", &v, nil)
	return v, err
}

func (s *Store) configure(input settings, probe bool) (settings, error) {
	var prev settings
	apply := func() error {
		if prev.Revision != input.Revision {
			return errChanged
		}
		input.Base = strings.TrimRight(strings.TrimSpace(input.Base), "/")
		input.Model = strings.TrimSpace(input.Model)
		input.Key = strings.TrimSpace(input.Key)
		if input.Key == "" && prev.Key != "" {
			if prev.Base != input.Base || prev.Provider != input.Provider {
				return errors.New("更换服务地址或服务商时，请重新填写密钥或先清除旧密钥")
			}
			input.Key = prev.Key
		}
		c, e := input.client()
		if e != nil {
			return e
		}
		c.CloseIdleConnections()
		if input.LinkID != "" {
			return errChanged
		}
		input.PreviousInheritance = prev.PreviousInheritance
		input.Revision = rand.Text()
		prev = input
		return nil
	}
	if probe {
		var err error
		prev, err = s.read()
		if err != nil {
			return settings{}, err
		}
		err = apply()
		return prev, err
	}
	err := s.record("model.bin", &prev, apply)
	return prev, err
}

type Target struct {
	Account string `json:"account,omitempty"`
	Scope   string `json:"scope"`
	Work    string `json:"work"`
	ID      string `json:"id"`
}

var workID = regexp.MustCompile("^BV[A-Za-z0-9]{10}$")
var commentID = regexp.MustCompile("^[1-9][0-9]*$")

func (t Target) valid() bool {
	scope := (t.Scope == "demo" || t.Scope == "offline") && t.Account == "" || t.Scope == "account" && commentID.MatchString(t.Account)
	return scope && workID.MatchString(t.Work) && commentID.MatchString(t.ID)
}

// Dynamic targets support drafting and manual review, never video automation.
func (t Target) dynamicDraft() bool {
	return t.Scope == "account" && commentID.MatchString(t.Account) && bilibili.DynamicID(t.Work) != "" && commentID.MatchString(t.ID)
}

func (t Target) validDraft() bool { return t.valid() || t.dynamicDraft() }

type prompt = workbenchlink.Comment
type generateRequest struct {
	Target                           Target `json:"target"`
	Revision                         string `json:"revision"`
	Comment                          prompt `json:"comment"`
	expectedStation, expectedPersona string
	guard                            func(context.Context) error
}

type suggestion struct {
	Notice   string `json:"notice,omitempty"`
	Text     string `json:"text"`
	Source   string `json:"source"`
	Model    string `json:"model"`
	Revision string `json:"revision"`
	Inherit  bool   `json:"inherit"`
}

func (s *Store) compose(ctx context.Context, input generateRequest, cfg settings, task *generation) (suggestion, error) {
	var empty suggestion
	check := func(ctx context.Context) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		current, e := s.read()
		if e != nil || cfg != current || !s.allowed(input.Target) {
			return errChanged
		}
		if input.guard != nil {
			return input.guard(ctx)
		}
		return nil
	}
	if input.guard != nil {
		if err := check(ctx); err != nil {
			return empty, err
		}
	}
	if cfg.Source == "station" {
		reply, e := s.station(ctx, cfg, workbenchlink.Request{Operation: "draft", Revision: cfg.Revision, Comment: input.Comment, Role: cfg.Role, Inherit: cfg.Inherit,
			ExpectedStation: input.expectedStation, ExpectedPersona: input.expectedPersona})
		task.Model, task.Meter = reply.Model, reply.Meter
		task.Inherit = cfg.Inherit && (reply.Text != "" || reply.Meter.PersonaVersion != "")
		if err := check(ctx); err != nil {
			return empty, err
		}
		if e != nil {
			return empty, e
		}
		return suggestion{Text: reply.Text, Model: reply.Model, Source: cfg.Source, Inherit: cfg.Inherit, Revision: cfg.Revision}, nil
	}
	c, err := cfg.client()
	if err != nil {
		return empty, err
	}
	defer c.CloseIdleConnections()
	// No remembered conversation, previous draft or station prompt is included.
	system := workbenchlink.DraftInstruction(s.app)
	if strings.TrimSpace(cfg.Role) != "" {
		system += "\n本工作台的角色与表达偏好\n" + cfg.Role
	}
	body, _ := json.Marshal(input.Comment)
	ctx = deepseek.WithUsageObserver(ctx, task.Meter.Observe)
	answer, e := c.Chat(deepseek.WithRequestGuard(ctx, check), system, []map[string]string{{"role": "user", "content": string(body)}})
	if err := check(ctx); err != nil {
		return empty, err
	}
	if e != nil || strings.TrimSpace(answer) == "" {
		return empty, errors.New("独立模型未返回可用回复。请核对服务、模型和密钥，原草稿已保留")
	}
	return suggestion{Text: answer, Source: cfg.Source, Model: cfg.Model, Revision: cfg.Revision}, nil
}

func readRequest(r *http.Request, out any) bool {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	return dec.Decode(out) == nil && dec.Decode(new(any)) == io.EOF
}

func respond(w http.ResponseWriter, v any, err error) {
	if err != nil {
		code := http.StatusBadRequest
		if err == errStorage {
			code = http.StatusInternalServerError
		}
		if err == errChanged || err == errConflict {
			code = http.StatusConflict
		}
		http.Error(w, err.Error(), code)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Store) registerSettings(mux *http.ServeMux) {
	saved := func(err error, probe bool) {
		if err == nil && !probe && s.ModelSaved != nil {
			s.ModelSaved()
		}
	}
	mux.HandleFunc("POST /api/settings", func(w http.ResponseWriter, r *http.Request) {
		v, err := s.read()
		respond(w, s.inspect(r.Context(), v), err)
	})
	for _, action := range []string{"save", "probe"} {
		mux.HandleFunc("POST /api/settings/"+action, func(w http.ResponseWriter, r *http.Request) {
			var in settings
			if !readRequest(r, &in) {
				http.Error(w, "设置格式无效", 400)
				return
			}
			probe := action == "probe"
			if in.Source == "station" {
				out, e := s.connect(r.Context(), in, probe)
				saved(e, probe)
				respond(w, out, e)
				return
			}
			v, err := s.configure(in, probe)
			saved(err, probe)
			if err != nil || !probe {
				respond(w, v.public(), err)
				return
			}
			client, e := v.client()
			if e != nil {
				respond(w, nil, e)
				return
			}
			defer client.CloseIdleConnections()
			models, e := client.Models(r.Context())
			if e != nil {
				http.Error(w, "无法读取模型列表。请检查连接和密钥，或确认服务是否支持 /models。没有生成内容", 502)
				return
			}
			respond(w, map[string]bool{"listed": slices.Contains(models, v.Model)}, nil)
		})
	}
	mux.HandleFunc("POST /api/settings/forget", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Revision string `json:"revision"`
		}
		if !readRequest(r, &in) || in.Revision == "" {
			http.Error(w, "请重新读取设置", 400)
			return
		}
		var cfg settings
		err := s.record("model.bin", &cfg, func() error {
			if cfg.Revision != in.Revision {
				return errChanged
			}
			if cfg.Source == "station" {
				return errors.New("请先切换到独立 AI 再清除密钥")
			}
			cfg.Key = ""
			cfg.Revision = rand.Text()
			return nil
		})
		saved(err, false)
		respond(w, cfg.public(), err)
	})
	mux.HandleFunc("POST /api/tool-inventory", func(w http.ResponseWriter, r *http.Request) {
		var q struct{}
		r.Body = http.MaxBytesReader(w, r.Body, 1024)
		if !readRequest(r, &q) {
			http.Error(w, "请重新读取本机工具", 400)
			return
		}
		catalog, err := projectbridge.InspectTools(s.ProjectTools, false)
		respond(w, catalog, err)
	})
	mux.HandleFunc("POST /api/obs-preview", func(w http.ResponseWriter, r *http.Request) {
		var q obslaunch.Request
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		if !readRequest(r, &q) {
			http.Error(w, "请重新核对 OBS 工具", 400)
			return
		}
		result, e := obslaunch.Handle(r.Context(), s.ProjectTools, q, func() bool { return r.Context().Err() == nil })
		respond(w, result, e)
	})
}

func (s *Store) Register(mux *http.ServeMux) {
	s.registerSettings(mux)
	mux.HandleFunc("POST /api/draft", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Target Target `json:"target"`
			Save   *Draft `json:"save,omitempty"`
		}
		if !readRequest(r, &req) || !req.Target.validDraft() {
			http.Error(w, "请重新选择评论", 400)
			return
		}
		d, e := s.draft(req.Target, req.Save)
		respond(w, d, e)
	})
	mux.HandleFunc("POST /api/generations", s.history)
	mux.HandleFunc("POST /api/generate", func(w http.ResponseWriter, r *http.Request) {
		var in generateRequest
		if !readRequest(r, &in) || !in.Target.validDraft() || in.Comment.DynamicText != "" && !in.Target.dynamicDraft() || in.Comment.Understanding != "" || in.Comment.Observation != "" || strings.TrimSpace(in.Comment.Message) == "" {
			http.Error(w, "请选择有文字内容的评论", 400)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
		defer cancel()
		answer, e := s.generate(ctx, in)
		respond(w, answer, e)
	})
}
