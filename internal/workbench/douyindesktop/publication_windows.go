package douyindesktop

import (
	"context"
	"crypto/hmac"
	"crypto/rand"

	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"
	pub "wechat-bot/internal/workbench/douyinpublication"

	"wechat-bot/internal/apphost"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/workbench/publicationmedia"
	"wechat-bot/internal/workspacefs"
)

var errPublication = errors.New("草稿或账号已变化，请刷新后重新审核")
var errCaption = errors.New("请核对标题、简介、话题及可见范围。标题和带话题的简介合计最多 1000 个字符")

type publicationService struct {
	library *Library
	secret  []byte
	mu      sync.Mutex
}

func (l *Library) RegisterPublications(mux *http.ServeMux) {
	s := &publicationService{library: l, secret: []byte(rand.Text())}
	mux.Handle("POST /api/publishing/{kind}", s)
	mux.HandleFunc("GET "+publicationRoute+"{key}/{id}", s.preview)
}

type publicationQuery struct {
	apphost.PublicationApproval
	Proof       string   `json:"proof"`
	Visibility  string   `json:"visibility"`
	ArtifactIDs []string `json:"artifact_ids"`
	Key         string   `json:"key"`
	After       int64    `json:"after"`
	Limit       int      `json:"limit"`
}
type publicationOptions struct {
	Visibility string   `json:"visibility"`
	Tags       []string `json:"tags,omitempty"`
}

func (q *publicationQuery) normalize() error {
	var v publicationOptions
	if len(q.Options) == 0 {
		v.Visibility = "private"
	} else {
		dec := json.NewDecoder(strings.NewReader(string(q.Options)))
		dec.DisallowUnknownFields()
		if dec.Decode(&v) != nil || dec.Decode(new(any)) != io.EOF {
			return errCaption
		}
	}
	if v.Visibility != "private" && v.Visibility != "friends" && v.Visibility != "public" {
		return errCaption
	}
	q.Title, q.Body = strings.TrimSpace(q.Title), strings.TrimSpace(q.Body)
	text := q.Title
	for i, tag := range v.Tags {
		t := strings.TrimPrefix(strings.TrimSpace(tag), "#")
		if t == "" || strings.ContainsAny(t, " #\t\r\n,，") {
			return errCaption
		}
		v.Tags[i] = t
	}
	caption := q.Body
	if len(v.Tags) != 0 {
		caption = strings.TrimSpace(caption + "\n#" + strings.Join(v.Tags, " #"))
	}
	if caption != "" {
		text += "\n" + caption
	}
	if q.Title == "" || strings.ContainsRune(text, 0) || utf8.RuneCountInString(text) > 1000 {
		return errCaption
	}
	q.Options, _ = json.Marshal(v)
	return nil
}

func (s *publicationService) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !apphost.WorkManagementAction(r.PathValue("kind")) {
		http.Error(w, apphost.ErrSubmissionPaused.Error(), http.StatusForbidden)
		return
	}
	result, e := s.request(w, r)
	if e != nil {
		msg := errPublication.Error()
		for _, safe := range []error{errSession, errStorage, errCaption, errPreviewBusy, apphost.ErrPublicationRepeat, apphost.ErrPublicationHistory, apphost.ErrPublicationInvalidDraft, publicationmedia.ErrVideo, publicationmedia.ErrStorage} {
			if errors.Is(e, safe) {
				msg = safe.Error()
				break
			}
		}
		http.Error(w, msg, http.StatusConflict)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}

func (s *publicationService) request(w http.ResponseWriter, r *http.Request) (any, error) {
	a, e := s.session(r.URL.Query().Get("login"))
	if e != nil {
		return nil, e
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	detach := context.AfterFunc(s.library.life, cancel)
	defer detach()
	kind := r.PathValue("kind")
	if kind == "import" {
		return s.importVideo(ctx, a, r.URL.Query().Get("name"), r.Body, r.ContentLength)
	}
	var q publicationQuery
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(&q) != nil || dec.Decode(new(any)) != io.EOF {
		return nil, errPublication
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, e = s.session(a.revision); e != nil {
		return nil, e
	}
	result, e := s.requestFor(ctx, a, kind, q)
	if _, err := s.session(a.revision); err != nil {
		return nil, err
	}
	return result, e
}

func (s *publicationService) requestFor(ctx context.Context, a publicationSession, kind string, q publicationQuery) (any, error) {
	book, e := s.materials(a)
	if e != nil {
		return nil, e
	}
	if kind == "materials" {
		items := []map[string]string{}
		for _, id := range slices.Sorted(maps.Keys(book)) {
			m := book[id]
			if publicationmedia.ID.MatchString(id) && m.ID == id && "work-"+m.SHA256 == id {
				items = append(items, map[string]string{"source": "snapshot", "id": "artifact-" + id, "name": m.Name, "display_title": m.Name + " · " + m.SHA256[:8], "preview_url": s.previewURL(a, id)})
			}
		}
		return map[string]any{"items": items}, nil
	}
	root, e := workspacefs.EnsurePath(a.dir)
	if e != nil {
		return nil, errStorage
	}
	defer root.Close()
	for _, suffix := range []string{"", "-journal", "-wal", "-shm"} {
		if st, e := root.Lstat("plugins.sqlite" + suffix); !errors.Is(e, os.ErrNotExist) && (e != nil || !st.Mode().IsRegular()) {
			return nil, errStorage
		}
	}
	store, e := pluginhost.OpenStore(a.dir, a.owner)
	if e != nil {
		return nil, errStorage
	}
	defer store.Close()
	reg, bridge := s.creator(a)
	defer bridge.close()
	registry, e := apphost.New(reg)
	if e != nil {
		return nil, e
	}
	actor := pluginhost.Invocation{Account: a.owner, Thread: "douyin-publications", Requester: "owner", Purpose: "creator", Authorization: "douyin/" + a.owner}
	validate := func(ctx context.Context, job pluginhost.Job, d apphost.PublicationDraft) error {
		if job.Context.Authorization != actor.Authorization || d.CreatorApp != "douyin" || len(d.Artifacts) != 1 || book[d.Artifacts[0].ID] != d.Artifacts[0] {
			return errPublication
		}
		return ctx.Err()
	}
	open := func(ctx context.Context, m apphost.PublicationArtifact) (io.ReadCloser, error) {
		if book[m.ID] != m {
			return nil, publicationmedia.ErrVideo
		}
		return publicationmedia.Open(ctx, a.dir, m, false)
	}
	publisher := apphost.NewPublisher(registry, store, validate, open).RequireOwnerReview().WithApplicationScope(func(app string) bool { return app == "douyin" }).WithRecoveryGuard(func(ctx context.Context, job pluginhost.Job, d apphost.PublicationDraft) error {
		if job.Context.Authorization != actor.Authorization || d.Target != bridge.target {
			return errSession
		}
		return bridge.current(ctx)
	})
	// Draft mutations run under the login mutex and need no grant or history.
	if kind != "draft" && kind != "revise" && kind != "cancel" {
		publisher = publisher.WithPublicationHistory("douyin", publicationmedia.PublicationLocker(s.library.base, "douyin"))
	}
	if kind == "approve" || kind == "status" || kind == "resume" {
		if !s.library.profileUse.TryLock() {
			return nil, errPreviewBusy
		}
		defer s.library.profileUse.Unlock()
	}
	verify := func(m apphost.PublicationArtifact) error {
		if book[m.ID] != m {
			return publicationmedia.ErrVideo
		}
		f, e := publicationmedia.Open(ctx, a.dir, m, true)
		if e != nil {
			return e
		}
		return f.Close()
	}
	switch kind {
	case "share":
		if q.AppID != "douyin" || q.JobID != "" {
			return nil, errPublication
		}
		added, e := publisher.ShareConnectionHistory(ctx, actor, bridge.target)
		return map[string]int{"added": added}, e
	case "list":
		if q.AppID != "douyin" && q.AppID != "local" {
			return nil, errPublication
		}
		page, e := publisher.ListForOwner(ctx, actor, q.AppID, q.After, q.Limit)
		return map[string]any{"tasks": page}, e
	case "status", "resume":
		if q.AppID != "douyin" || q.JobID == "" {
			return nil, errPublication
		}
		review, err := publisher.ReviewForOwner(ctx, actor, q.AppID, q.JobID)
		if err != nil || review.Task.Target != bridge.target || review.Task.ManifestSHA256 != q.Manifest {
			return nil, errPublication
		}
		if kind == "resume" {
			if !a.allowed || len(review.Artifacts) != 1 || verify(review.Artifacts[0]) != nil {
				return nil, errPublication
			}
		}
		return publisher.Action(ctx, actor, q.JobID, kind)
	case "review", "approve":
		if q.AppID != "douyin" {
			return nil, errPublication
		}
		v, e := publisher.ReviewForOwner(ctx, actor, "douyin", q.JobID)
		if e != nil || v.Task.State != "local_draft" && (v.Task.State != "draft" || v.Task.Target != bridge.target || !a.allowed) || len(v.Artifacts) != 1 {
			return nil, errPublication
		}
		if e := verify(v.Artifacts[0]); e != nil {
			return nil, e
		}
		var targets []apphost.ConnectionRef
		proof := ""
		if a.allowed {
			targets = publisher.Discover(ctx)
			if len(targets) != 1 || targets[0] != bridge.target {
				return nil, errPublication
			}
			proof = bridge.proof(v)
		}
		if kind == "approve" {
			if proof == "" || !hmac.Equal([]byte(q.Proof), []byte(proof)) || q.ConnectionID != bridge.target.ConnectionID || q.Manifest != v.Task.ManifestSHA256 || q.Revision != v.Revision || len(q.ArtifactIDs) != 0 {
				return nil, errPublication
			}
			if v.Prior == nil && q.Repeat != "" || v.Prior != nil && q.Repeat != v.Prior.Version {
				return nil, apphost.ErrPublicationRepeat
			}
			if e := q.normalize(); e != nil {
				return nil, e
			}
			var opts publicationOptions
			if json.Unmarshal(q.Options, &opts) != nil || q.Visibility != opts.Visibility {
				return nil, errCaption
			}
			if _, e := bridge.access(ctx); e != nil {
				return nil, errSession
			}
			return publisher.ApproveAndSubmit(ctx, actor, q.PublicationApproval)
		}
		return struct {
			apphost.PublicationReview
			Targets []apphost.ConnectionRef `json:"targets,omitempty"`
			Proof   string                  `json:"proof,omitempty"`
			Options json.RawMessage         `json:"platform_options"`
			Preview string                  `json:"preview_url"`
			Local   bool                    `json:"local_only"`
		}{v, targets, proof, v.Options, s.previewURL(a, v.Artifacts[0].ID), len(targets) == 0}, nil
	case "draft", "revise", "cancel":
	default:
		return nil, errPublication
	}
	if q.AppID != "douyin" || q.ConnectionID != "" || q.Repeat != "" {
		return nil, errPublication
	}
	var m apphost.PublicationArtifact
	if kind != "cancel" {
		if len(q.ArtifactIDs) != 1 {
			return nil, errPublication
		}
		m = book[q.ArtifactIDs[0]]
		if e := verify(m); e != nil {
			return nil, e
		}
		if e := q.normalize(); e != nil {
			return nil, e
		}
	}
	// Only local durable mutations run under the login lock. Neither file
	// transfer nor the potentially long digest pass blocks disconnection.
	l := s.library
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.session.Revision != a.revision || l.session.Account != a.owner || l.win != nil || l.life.Err() != nil {
		return nil, errSession
	}
	saved := func(view apphost.PublicationView, e error) (any, error) {
		if e != nil {
			return nil, e
		}
		review, e := publisher.ReviewForOwner(ctx, actor, "douyin", view.JobID)
		if e != nil || review.Task.ManifestSHA256 != view.ManifestSHA256 || view.State != "local_draft" {
			return nil, errPublication
		}
		return struct {
			apphost.PublicationView
			Revision int `json:"revision"`
		}{view, review.Revision}, nil
	}
	switch kind {
	case "draft":
		if q.JobID != "" || len(q.Key) < 12 || len(q.Key) > 128 {
			return nil, errPublication
		}
		actor.RequestKey = fmt.Sprintf("draft-%x", sha256.Sum256([]byte(q.Key)))
		return saved(publisher.Draft(ctx, actor, apphost.PublicationDraft{CreatorApp: "douyin", Title: q.Title, Body: q.Body, Options: q.Options, Artifacts: []apphost.PublicationArtifact{m}, Origin: json.RawMessage(`{"creator_draft":true}`)}))
	case "revise":
		return saved(publisher.ReviseLocalDraft(ctx, actor, q.PublicationApproval, m))
	case "cancel":
		review, e := publisher.ReviewForOwner(ctx, actor, "douyin", q.JobID)
		if e != nil || review.Task.ManifestSHA256 != q.Manifest {
			return nil, errPublication
		}
		if review.Task.State != "local_draft" && !(review.Task.State == "draft" && review.Task.Target == bridge.target) {
			if review.Task.Target != bridge.target || review.Task.State != "awaiting_receipt" {
				return nil, errPublication
			}
			journal, e := store.ReadHostState(ctx, "application-douyin", q.JobID)
			var cp pub.Checkpoint
			if e != nil || journal.SourceHash != q.Manifest || json.Unmarshal(journal.Records["progress"], &cp) != nil || cp.TaskID != q.JobID || cp.ManifestSHA256 != q.Manifest || cp.Submitted {
				return nil, errPublication
			}
		}
		return publisher.Action(ctx, actor, q.JobID, "cancel")
	}
	return nil, errPublication
}
