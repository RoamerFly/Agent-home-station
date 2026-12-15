package station

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"wechat-bot/internal/externalbridge"
	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/websession"
	"wechat-bot/internal/winprivate"
	"wechat-bot/internal/workspacefs"
)

const nativeExternalRoute = "/api/local/project-tools/external-tools/native"

var externalWorkshop = workshop{"external-tools", "external", ">=0.6.4 <0.7.0", "外部工具连接"}

type externalAccess struct {
	Caller, Revision, Owner string
	Since                   time.Time
	Approved                externalbridge.Grant
}
type externalDecision struct {
	Action, Caller, Review, Revision, File, Stamp, Server string
	Selected                                              []string
}
type externalReview struct {
	stamp, review, session string
	info                   externalbridge.Review
}

func (s *localProjectTools) readExternal(caller string) (externalAccess, error) {
	var a externalAccess
	path := s.workshopApprovalPath(externalWorkshop, caller)
	if path == "" {
		return a, errDirectoryDenied
	}
	b, e := os.ReadFile(path)
	if errors.Is(e, os.ErrNotExist) {
		return a, nil
	}
	if e == nil {
		b, e = winprivate.Protect(path, b, false)
	}
	if e != nil || json.Unmarshal(b, &a) != nil || a.Caller != caller || len(a.Revision) != 64 {
		return externalAccess{}, errDirectoryDenied
	}
	return a, nil
}
func (s *localProjectTools) reviewExternal(v *localProjectToolView, p discoveredToolPackage) {
	r := &workshopReview{}
	dir := s.options.CatalogDirectory
	prog := externalbridge.Program(dir)
	owner := ""
	if v.CatalogState != "duplicate" && v.Native != nil && v.Native.Verified && v.Native.DependenciesReady && p.digest == prog.Descriptor && validWorkshop(externalWorkshop, p) {
		owner = s.readerBinding(prog)
	}
	show := owner != ""
	if show {
		r.Manifest, r.Python = prog.Descriptor, prog.Python
	}
	for _, caller := range []string{"station", "bilibili", "douyin", "wechat"} {
		g, e := s.readExternal(caller)
		row := workshopScope{Caller: caller, Revision: g.Revision, Approved: g.Approved.Program.Descriptor, Unavailable: e != nil}
		if e != nil || g.Owner != "" {
			show = true
		}
		if owner != "" && e == nil {
			row.Review = workshopReviewKey(externalWorkshop, caller, owner, g.Revision, prog.Descriptor, prog.Python)
			if owner == g.Owner && prog == g.Approved.Program && s.mediaSourceAllowed(g.Approved.File) && g.Approved.Check(dir) == nil {
				var labels []string
				for _, entry := range g.Approved.Entries {
					labels = append(labels, entry.ID)
				}
				row.Active = len(labels) > 0
				row.Resources = strings.Join(labels, "、")
				if row.Active {
					v.Native.StationAuthorized = true
					if !v.Installed {
						v.BusinessState = "native_external"
					}
				}
			}
		}
		if caller == "station" {
			r.workshopScope = row
		} else {
			r.Apps = append(r.Apps, row)
		}
	}
	if show {
		v.NativeReader = r
	}
}

func (s *localProjectTools) externalReviewKey(d externalDecision) (string, error) {
	a, e := s.readExternal(d.Caller)
	if e != nil || a.Revision != d.Revision || a.Owner != "" {
		return "", externalbridge.ErrAccess
	}
	prog := externalbridge.Program(s.options.CatalogDirectory)
	owner := s.readerBinding(prog)
	if owner == "" || d.Review != workshopReviewKey(externalWorkshop, d.Caller, owner, d.Revision, prog.Descriptor, prog.Python) {
		return "", externalbridge.ErrAccess
	}
	return owner, nil
}
func (s *localProjectTools) decideExternal(ctx context.Context, d externalDecision, r *externalReview, active func() bool) error {
	path := s.workshopApprovalPath(externalWorkshop, d.Caller)
	if path == "" || !active() {
		return errDirectoryDenied
	}
	dir, e := workspacefs.EnsurePath(filepath.Dir(path))
	if e != nil {
		return e
	}
	defer dir.Close()
	release, e := hostfile.Lock(path + ".lock")
	if e != nil {
		return e
	}
	defer release()
	old, e := s.readExternal(d.Caller)
	if e != nil || old.Revision != d.Revision {
		return externalbridge.ErrAccess
	}
	next := externalAccess{Caller: d.Caller, Revision: localCheckpointKey(rand.Text())}
	switch d.Action {
	case "disable":
		if old.Owner == "" || d.Review != "" {
			return errDirectoryDenied
		}
	case "approve":
		if r == nil || r.stamp != d.Stamp || r.review != d.Review {
			return externalbridge.ErrAccess
		}
		owner, e := s.externalReviewKey(d)
		if e != nil {
			return e
		}
		approved, e := r.info.Select(d.Selected)
		if e != nil || !s.mediaSourceAllowed(approved.File) || approved.Check(s.options.CatalogDirectory) != nil || s.readerBinding(approved.Program) != owner {
			return externalbridge.ErrAccess
		}
		next.Owner, next.Approved, next.Since = owner, approved, time.Now().UTC()
	default:
		return errDirectoryDenied
	}
	b, e := json.Marshal(next)
	if e == nil {
		b, e = winprivate.Protect(path, b, true)
	}
	if e != nil || ctx.Err() != nil || !active() {
		return errDirectoryDenied
	}
	return hostfile.WritePrivate(path, b)
}

func (s *localProjectTools) externalRoutes(owner *websession.Store, mux *http.ServeMux) {
	var mu sync.Mutex
	pending := map[string]*externalReview{}
	handler := owner.Protect(func(w http.ResponseWriter, r *http.Request) {
		var d externalDecision
		if !websession.Decode(w, r, &d) {
			return
		}
		session, _, ok := owner.Lookup(r)
		if !ok {
			return
		}
		active := func() bool {
			current, _, valid := owner.Lookup(r)
			return valid && current == session && r.Context().Err() == nil
		}
		mu.Lock()
		prior := pending[d.Caller]
		mu.Unlock()
		if r.Method == http.MethodPut {
			if d.Action == "approve" && (prior == nil || prior.session != session) || s.decideExternal(r.Context(), d, prior, active) != nil {
				websession.Fail(w, 409, "未保存。请核对当前主人、登记文件、工具版本和选择。")
				return
			}
			mu.Lock()
			if pending[d.Caller] == prior {
				delete(pending, d.Caller)
			}
			mu.Unlock()
			websession.Respond(w, 200, map[string]bool{"saved": true})
			return
		}
		if _, e := s.externalReviewKey(d); e != nil {
			websession.Fail(w, 409, "请刷新并重新核对入口和工具版本。")
			return
		}
		var info externalbridge.Review
		var e error
		switch d.Action {
		case "inspect":
			if !s.mediaSourceAllowed(d.File) {
				websession.Fail(w, 409, "请将登记文件放在家目录和微信项目目录以外。")
				return
			}
			info, e = externalbridge.Inspect(s.options.CatalogDirectory, d.File)
		case "page":
			if prior == nil || prior.session != session || prior.stamp != d.Stamp || prior.review != d.Review {
				websession.Fail(w, 409, "请重新核对登记文件。")
				return
			}
			check := func(c context.Context) error {
				if !active() {
					return errDirectoryDenied
				}
				_, err := s.externalReviewKey(d)
				return err
			}
			info, e = prior.info.Page(r.Context(), s.options.CatalogDirectory, d.Server, check)
		default:
			e = externalbridge.ErrAccess
		}
		if e != nil {
			websession.Fail(w, 409, e.Error())
			return
		}
		next := &externalReview{stamp: rand.Text(), session: session, review: d.Review, info: info}
		mu.Lock()
		if !active() || prior != pending[d.Caller] {
			mu.Unlock()
			websession.Fail(w, 409, "核对结果已变化，请刷新。")
			return
		}
		pending[d.Caller] = next
		mu.Unlock()
		websession.Respond(w, 200, map[string]any{"info": info, "stamp": next.stamp})
	})
	mux.HandleFunc("POST "+nativeExternalRoute+"/inspect", handler)
	mux.HandleFunc("PUT "+nativeExternalRoute, handler)
}

type registeredTurn struct {
	grant        externalAccess
	trace, scope string
	ordinal      int
	used         bool
}

func (r *readerTurn) externalCheck(ctx context.Context) error {
	if r == nil || r.external == nil || r.external.trace == "" || r.external.scope == "" || ctx.Err() != nil || !r.live(ctx) {
		return externalbridge.ErrAccess
	}
	g := r.external.grant
	a, e := r.host.readExternal(r.caller)
	if e != nil || a.Revision != g.Revision || g.Owner == "" || a.Owner != g.Owner || r.host.readerBinding(g.Approved.Program) != g.Owner || !r.host.mediaSourceAllowed(g.Approved.File) {
		return externalbridge.ErrAccess
	}
	return g.Approved.CheckSession(r.host.options.CatalogDirectory)
}
func (r *readerTurn) callExternal(ctx context.Context, raw json.RawMessage) (string, error) {
	if e := r.externalCheck(ctx); e != nil {
		return "", e
	}
	x := r.external
	x.used = true
	x.ordinal++
	release := r.host.markActive(externalWorkshop.id)
	defer release()
	key := localCheckpointKey(x.scope, x.trace, x.ordinal)
	path := filepath.Join(stationAuthorityDir(r.host.home.dataDir), "external-jobs-"+x.scope+".bin")
	return x.grant.Approved.Invoke(ctx, r.host.options.CatalogDirectory, key, raw, externalbridge.PrivateLedger(path), r.externalCheck, r.externalCheck)
}
