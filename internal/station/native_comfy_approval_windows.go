package station

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"wechat-bot/internal/comfybridge"
	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/portablebridge"
	"wechat-bot/internal/websession"
	"wechat-bot/internal/workspacefs"
)

const nativeComfyRoute = "/api/local/project-tools/comfyui/native"

var comfyWorkshop = workshop{"comfyui", "comfyui", ">=0.1.5 <0.2.0", "独立 ComfyUI"}

type nativeComfyGrant struct {
	Caller, Revision, Owner string
	Since                   time.Time
	Approved                comfybridge.Grant
}
type comfyDecision struct {
	Caller, Revision, Review, Action, Directory, Stamp string
	Port                                               uint16
	Selected                                           []string
}

func (s *localProjectTools) readComfyGrant(caller string) (nativeComfyGrant, error) {
	var g nativeComfyGrant
	path := s.workshopApprovalPath(comfyWorkshop, caller)
	if path == "" {
		return g, errDirectoryDenied
	}
	b, e := os.ReadFile(path)
	if os.IsNotExist(e) {
		return g, nil
	}
	if e != nil || json.Unmarshal(b, &g) != nil || g.Caller != caller || len(g.Revision) != 64 {
		return nativeComfyGrant{}, errDirectoryDenied
	}
	return g, nil
}

func (s *localProjectTools) comfyOwner(p discoveredToolPackage) string {
	if p.ID != comfyWorkshop.id || !p.standalone || p.Status != "ready" || p.Files["Tool.exe"] == "" || !pluginhost.DependencyCompatible(comfyWorkshop.versions, p.Version) {
		return ""
	}
	return s.readerBinding(portablebridge.Approval{Directory: p.directory, Version: p.Version, Descriptor: p.digest})
}

func (s *localProjectTools) reviewComfy(v *localProjectToolView, p discoveredToolPackage) {
	r := &workshopReview{}
	owner := ""
	if v.CatalogState != "duplicate" && v.Native != nil && v.Native.Verified && v.Native.DependenciesReady {
		owner = s.comfyOwner(p)
	}
	if owner != "" {
		r.Manifest = p.digest
	}
	show := owner != ""
	for _, caller := range []string{"station", "bilibili", "douyin", "wechat"} {
		g, e := s.readComfyGrant(caller)
		a := g.Approved
		scope := workshopScope{Caller: caller, Revision: g.Revision, Approved: a.Tool.Descriptor, Unavailable: e != nil}
		if e != nil || scope.Approved != "" {
			show = true
		}
		if owner != "" && e == nil {
			scope.Review = workshopReviewKey(comfyWorkshop, caller, owner, g.Revision, p.digest, "")
			if g.Owner == owner && a.Tool.Descriptor == p.digest && len(a.Workflows) > 0 {
				labels := []string{}
				for _, w := range a.Workflows {
					labels = append(labels, w.Label)
				}
				scope.Resources = fmt.Sprintf("127.0.0.1:%d · %s", a.Backend.Port, strings.Join(labels, "、"))
				scope.Active = a.Backend.Verify() == nil
				if scope.Active {
					v.Native.StationAuthorized = true
					if !v.Installed {
						v.BusinessState = "native_generation"
					}
				}
			}
		}
		if caller == "station" {
			r.workshopScope = scope
		} else {
			r.Apps = append(r.Apps, scope)
		}
	}
	if show {
		v.NativeComfy = r
	}
}

func (s *localProjectTools) decideComfy(ctx context.Context, d comfyDecision, active func() bool) error {
	path := s.workshopApprovalPath(comfyWorkshop, d.Caller)
	if path == "" || !active() {
		return errDirectoryDenied
	}
	root, e := workspacefs.EnsurePath(filepath.Dir(path))
	if e != nil {
		return e
	}
	defer root.Close()
	unlock, e := hostfile.Lock(path + ".lock")
	if e != nil {
		return e
	}
	defer unlock()
	old, e := s.readComfyGrant(d.Caller)
	if e != nil || old.Revision != d.Revision {
		return errDirectoryDenied
	}
	next := nativeComfyGrant{Caller: d.Caller, Revision: localCheckpointKey(rand.Text())}
	switch d.Action {
	case "disable":
		if old.Owner == "" || d.Review != "" {
			return errDirectoryDenied
		}
	case "approve":
		info, e := comfybridge.Inspect(ctx, s.options.CatalogDirectory, d.Directory, d.Port)
		if e != nil {
			return e
		}
		selected, e := info.Select(d.Stamp, d.Selected)
		if e != nil {
			return e
		}
		scan := scanToolDirectory(s.options.CatalogDirectory)
		p := scan.packages[comfyWorkshop.id]
		owner := s.comfyOwner(p)
		if scan.conflicts[comfyWorkshop.id] || owner == "" || owner != s.readerBinding(selected.Tool) || d.Review != workshopReviewKey(comfyWorkshop, d.Caller, owner, old.Revision, p.digest, "") {
			return errDirectoryDenied
		}
		v := nativePreview(p, "plugin.json")
		if v == nil || !v.Verified || !v.DependenciesReady || selected.Backend.Verify() != nil {
			return errDirectoryDenied
		}
		next.Owner, next.Approved, next.Since = owner, selected, time.Now().UTC()
	default:
		return errDirectoryDenied
	}
	raw, e := json.Marshal(next)
	if e != nil || !active() || ctx.Err() != nil {
		return errDirectoryDenied
	}
	return hostfile.WritePrivate(path, raw)
}

func (s *localProjectTools) comfyApprovalRoutes(owner *websession.Store, mux *http.ServeMux) {
	mux.HandleFunc("POST "+nativeComfyRoute+"/inspect", owner.Protect(func(w http.ResponseWriter, r *http.Request) {
		var d comfyDecision
		if !websession.Decode(w, r, &d) {
			return
		}
		info, e := comfybridge.Inspect(r.Context(), s.options.CatalogDirectory, d.Directory, d.Port)
		if e != nil {
			websession.Fail(w, 409, e.Error())
			return
		}
		websession.Respond(w, 200, map[string]any{"info": info, "stamp": info.Stamp()})
	}))
	mux.HandleFunc("PUT "+nativeComfyRoute, owner.Protect(func(w http.ResponseWriter, r *http.Request) {
		var d comfyDecision
		if !websession.Decode(w, r, &d) {
			return
		}
		active := func() bool { _, _, ok := owner.Lookup(r); return ok && r.Context().Err() == nil }
		if s.decideComfy(r.Context(), d, active) != nil {
			websession.Fail(w, 409, "未保存。请刷新并重新核对主人、独立工具、本机进程和工作流。")
			return
		}
		websession.Respond(w, 200, map[string]bool{"saved": true})
	}))
}
