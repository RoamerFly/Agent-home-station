package admin

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"wechat-bot/internal/comfybridge"

	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/portablebridge"
	"wechat-bot/internal/workbench/projectbridge"
)

var errDesktopComfy = errors.New("请核对本账号、可信私聊、AI 来源与 ComfyUI 授权")
var errComfyStorage = errors.New("无法读写本账号的 ComfyUI 私有记录，请核对 Windows 用户和数据目录")

type desktopComfyGrant struct {
	ID, Pin  string
	Since    time.Time
	Approved comfybridge.Grant
}

func (p *desktopProjects) readComfy(path string, out any) error {
	data, e := os.ReadFile(path)
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	if e == nil {
		data, e = p.m.bridge.protect(path, data, false)
	}
	if e != nil || json.Unmarshal(data, out) != nil {
		return errComfyStorage
	}
	return nil
}
func (p *desktopProjects) writeComfy(path string, value any) error {
	data, e := json.Marshal(value)
	if e == nil {
		data, e = p.m.bridge.protect(path, data, true)
	}
	if e != nil || writePrivate(path, data) != nil {
		return errComfyStorage
	}
	return nil
}
func (p *desktopProjects) comfyFile() string { return filepath.Join(p.m.dir, "desktop-comfy.bin") }

// Callers hold p.mu. A new approval always gets a new ID.
func (p *desktopProjects) comfyGrants() (map[string]desktopComfyGrant, error) {
	grants := map[string]desktopComfyGrant{}
	if e := p.readComfy(p.comfyFile(), &grants); e != nil || grants == nil {
		return nil, errComfyStorage
	}
	return grants, nil
}
func (p *desktopProjects) comfyAction(ctx context.Context, q desktopApproval) (any, error) {
	grants, e := p.comfyGrants()
	if e != nil {
		return nil, e
	}
	old := grants[q.Thread]
	if q.Action == "comfy-revoke" {
		if old.ID == "" || old.ID != q.Previous {
			return nil, errDesktopComfy
		}
		delete(grants, q.Thread)
		return true, p.writeComfy(p.comfyFile(), grants)
	}
	login, loginErr := p.login(ctx)
	pol := p.policy(login)
	pin := p.binding(pol.Pin)
	allowed := func(thread string) bool {
		return loginErr == nil && pol.Pin != "" && slices.Contains(pol.PublicOwners, thread)
	}
	if q.Action == "comfy-status" {
		warning := ""
		switch {
		case loginErr != nil:
			warning = "请先登录本账号微信。"
		case len(pol.PublicOwners) == 0:
			warning = "请先保存角色引擎、私聊回复范围、可信用户和高权限会话。"
		case pol.Running:
			warning = "新增授权前请暂停 Agent。"
		}
		rows := map[string]any{}
		for thread, g := range grants {
			labels := []string{}
			for _, v := range g.Approved.Workflows {
				labels = append(labels, v.Label)
			}
			valid := allowed(thread) && g.Pin == pin
			rows[thread] = map[string]any{"id": g.ID, "port": g.Approved.Backend.Port, "labels": labels, "bound": valid, "live": valid && g.Approved.Backend.Verify() == nil}
		}
		return map[string]any{"owners": pol.PublicOwners, "source": pol.AI.Source, "pin": pol.Pin, "grants": rows, "warning": warning}, nil
	}
	if !allowed(q.Thread) || pol.Pin != q.Pin {
		return nil, errDesktopComfy
	}
	if q.Action == "comfy-jobs" {
		if old.ID == "" || old.ID != q.Previous || old.Pin != pin {
			return nil, errDesktopComfy
		}
		return old.Approved.Jobs(p.comfyLedger(old, q.Thread))
	}
	if pol.Running || old.ID != "" || q.Previous != "" || q.Action != "comfy-inspect" && q.Action != "comfy-grant" {
		return nil, errDesktopComfy
	}
	if q.Directory != "" {
		project, err := p.load()
		if err != nil || project.ID != "" && !projectbridge.SeparateDirectory(project.Directory, q.Directory) {
			return nil, errDesktopComfy
		}
	}
	info, e := comfybridge.InspectFor(ctx, p.tools, q.Directory, q.Port, q.Music)
	if e != nil {
		return nil, e
	}
	if q.Action == "comfy-inspect" {
		return map[string]any{"info": info, "stamp": info.Stamp()}, nil
	}
	selected, e := info.Select(q.Stamp, q.Selected)
	if e != nil {
		return nil, e
	}
	if pol.AI.Source == "station" && p.m.bridge.verify(ctx, p.m.dir, pol.AI) != nil {
		return nil, errStationChanged
	}
	if current, e := p.login(ctx); e != nil || current != login || ctx.Err() != nil {
		return nil, errAccountChanged
	}
	grants[q.Thread] = desktopComfyGrant{ID: rand.Text(), Pin: pin, Since: time.Now().UTC(), Approved: selected}
	return true, p.writeComfy(p.comfyFile(), grants)
}

// Keep the original owner across revocation and worker cancellation. Lock
// only the encrypted receipt update, never the backend or project call.
func (p *desktopProjects) comfyLedger(g desktopComfyGrant, thread string) comfybridge.Ledger {
	path := filepath.Join(p.m.dir, "comfy-jobs-"+agentID(g.Pin, thread)+".bin")
	return comfybridge.PrivateLedger(path)
}
func (s *projectSession) comfyInput() *portablebridge.Input {
	if !s.comfy.Approved.Music || s.grant.ID == "" || s.grant.Thread != s.trace.Thread || !s.grant.Allows("server_read") {
		return nil
	}
	return &portablebridge.Input{Access: s.grant.Access("wechat"), Version: s.grant.Authorization, Root: "work"}
}
func (s *projectSession) comfyExport() bool {
	return s.grant.ID != "" && s.grant.Thread == s.trace.Thread && s.grant.Allows("server_write")
}
func (s *projectSession) extraTools() []mcptools.Tool {
	tools := s.publicTools()
	if s.external.ID != "" {
		t := s.external.Approved.SessionTool(s.host.tools)
		t.Name = privateExternalTool
		tools = append(tools, t)
	}
	if s.comfy.ID != "" {
		t := s.comfy.Approved.SessionTool(s.host.tools, s.comfyInput() != nil, s.comfyExport())
		t.Name = privateComfyTool
		t.Description = "仅用于本次可信私聊，保存成品不会发送文件。" + t.Description
		tools = append(tools, t)
	}
	return tools
}
func (s *projectSession) callComfy(ctx context.Context, args json.RawMessage) (string, error) {
	g, p := s.comfy, s.host
	if g.ID == "" || s.checkLogin(ctx) != nil {
		return "", errDesktopComfy
	}
	s.ordinal++
	ordinal := s.ordinal
	var save portablebridge.Save
	if s.comfyExport() {
		save = func(path string, src io.Reader, size int64, digest string) (string, error) {
			prog, catalog, e := projectbridge.Discover(p.tools)
			if e != nil || prog != s.grant.Program || !projectbridge.SeparatePackages(s.grant.Directory, catalog) {
				return "", errDesktopProject
			}
			return s.grant.CreateProduct(ctx, "wechat", p.tools, catalog, s.trace.TraceID, ordinal, path, src, size, digest, s.check, s.log)
		}
	}
	key := agentID(g.Pin, s.trace.Thread, s.trace.TraceID, strconv.Itoa(ordinal))
	in := s.comfyInput()
	check := s.checkLogin
	if in != nil && !comfybridge.JobAction(args) {
		check = s.check
	}
	return g.Approved.InvokeWithInput(ctx, p.tools, key, args, p.comfyLedger(g, s.trace.Thread), check, s.ValidateGenerationSources, save, in)
}
