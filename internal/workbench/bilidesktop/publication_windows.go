package bilidesktop

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"wechat-bot/connected-apps/bilibili/adapter"
	"wechat-bot/internal/apphost"
	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/workbench/bilicoord"
	"wechat-bot/internal/workbenchlink"
	"wechat-bot/internal/workspacefs"
)

var errPublication = errors.New("发布任务或授权已变化，请刷新后重新审核")

type publicationService struct {
	library  *Library
	mu       sync.Mutex
	revision string
	provider *adapter.PublicApp
}

func (l *Library) RegisterPublications(mux *http.ServeMux) {
	s := &publicationService{library: l}
	mux.Handle("POST /api/publishing/{kind}", s)
}

// The provider owns the in-memory OAuth challenge. Never transfer it to
// another login, even when the next login happens to have the same UID.
func (s *publicationService) app(a account) *adapter.PublicApp {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.revision != a.Revision {
		dir := s.library.publicationDir(a)
		s.provider = adapter.NewProtectedPublisher(dir, func(data []byte, seal bool) ([]byte, error) {
			return workbenchlink.Protect(filepath.Join(dir, "publication-settings.json"), data, seal)
		})
		s.revision = a.Revision
	}
	return s.provider
}

func (s *publicationService) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !apphost.WorkManagementAction(r.PathValue("kind")) {
		http.Error(w, apphost.ErrSubmissionPaused.Error(), http.StatusForbidden)
		return
	}
	result, err := s.request(w, r)
	if r.PathValue("kind") == "render" && err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	if err != nil {
		msg := errPublication.Error()
		switch {
		case errors.Is(err, apphost.ErrPublicationReconciliationInput):
			msg = "请检查稿件编号、页码或页大小"
		case errors.Is(err, apphost.ErrPublicationReconciliationRead):
			msg = "B 站未返回可核对的稿件信息，原任务仍待核对"
		case errors.Is(err, apphost.ErrPublicationInvalidDraft):
			msg = "请核对成片、标题、分区、版权、标签和封面等投稿参数"
		case errors.Is(err, apphost.ErrPublicationDenied), errors.Is(err, apphost.ErrPublicationUnavailable):
			msg = "发布授权不可用，请在账号与授权中核对"
		case errors.Is(err, apphost.ErrPublicationHistory), errors.Is(err, apphost.ErrPublicationRepeat), errors.Is(err, errStorage), errors.Is(err, errMaterial), errors.Is(err, errChanged), errors.Is(err, errPublishing):
			msg = err.Error()
		case errors.Is(err, adapter.ErrPublicationOAuthCallback), errors.Is(err, adapter.ErrPublicationOAuthRefresh),
			errors.Is(err, adapter.ErrPublicationOAuthExchange), errors.Is(err, adapter.ErrPublicationOAuthScope), errors.Is(err, adapter.ErrPublicationAuthorizationIdentity):
			msg = err.Error()
		}
		http.Error(w, msg, http.StatusConflict)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}

var errPublishing = errors.New("另一窗口正在处理投稿或授权，请稍后重试")

func (s *publicationService) request(w http.ResponseWriter, r *http.Request) (any, error) {
	l := s.library
	ctx := r.Context()
	params := r.URL.Query()
	kind := r.PathValue("kind")
	// Keep credential transitions and login changes out of a submission.
	// Status and cancellation remain available from a second window.
	if kind == "reconcile" || kind == "share-bilibili" || kind == "approve" || kind == "resume" || kind == "oauth" || kind == "disable" {
		release, err := hostfile.TryLock(filepath.Join(l.dir, "publication.lock"))
		if err != nil {
			return nil, errPublishing
		}
		defer release()
	}
	a, err := l.session()
	if err != nil || a.MID == "" || a.MID != params.Get("mid") || a.Revision != params.Get("login") {
		return nil, errChanged
	}
	if kind == "render" {
		result, e := l.renderVideo(ctx, a, r.Body)
		if !l.CurrentLogin(a.MID, a.Revision) {
			return nil, errChanged
		}
		return map[string]any{"result": result}, e
	}
	if kind == "import" {
		return l.importMaterial(ctx, a, params.Get("name"), r.Body, r.ContentLength)
	}
	if kind == "materials" {
		return l.materials(ctx, a)
	}
	app := s.app(a)
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10))
	dec.DisallowUnknownFields()
	decode := func(in any) bool { return dec.Decode(in) == nil && dec.Decode(new(any)) == io.EOF }
	switch kind {
	case "grant":
		return app.PublicationAuthorization()
	case "oauth":
		var in adapter.PublicationOAuthInput
		if !decode(&in) {
			return nil, errPublication
		}
		return app.PublicationOAuth(ctx, l.ticket(a, "publication-oauth"), in)
	case "disable":
		var in adapter.PublicationAuthorizationInput
		if !decode(&in) || in.Action != "disable" {
			return nil, errPublication
		}
		return app.SavePublicationAuthorization(ctx, in)
	}
	var q publicationQuery
	if !decode(&q) {
		return nil, errPublication
	}
	return l.publication(ctx, a, app.Registration(), kind, q)
}

type publicationQuery struct {
	apphost.PublicationApproval
	Proof       string   `json:"proof"`
	Visibility  string   `json:"visibility"`
	ArtifactIDs []string `json:"artifact_ids"`
	After       int64    `json:"after"`
	Limit       int      `json:"limit"`
	Action      string   `json:"action"`
	Key         string   `json:"key"`
	Page        int      `json:"page"`
	PageSize    int      `json:"page_size"`
	BVID        string   `json:"bvid"`
}

func (l *Library) publication(ctx context.Context, a account, registration apphost.Registration, kind string, q publicationQuery) (any, error) {
	dir := l.publicationDir(a)
	root, err := workspacefs.EnsurePath(dir)
	if err != nil {
		return nil, errStorage
	}
	defer root.Close()
	for _, suffix := range []string{"", "-journal", "-wal", "-shm"} {
		if st, e := root.Lstat("plugins.sqlite" + suffix); !errors.Is(e, os.ErrNotExist) && (e != nil || !st.Mode().IsRegular()) {
			return nil, errStorage
		}
	}
	store, err := pluginhost.OpenStore(dir, a.MID)
	if err != nil {
		return nil, errStorage
	}
	defer store.Close()
	registry, err := apphost.New(registration)
	if err != nil {
		return nil, errPublication
	}
	actor := pluginhost.Invocation{Account: a.MID, Thread: "bilibili-publications", Requester: "owner", Purpose: "creator", Authorization: "bilibili/" + a.MID}
	validate := func(ctx context.Context, job pluginhost.Job, draft apphost.PublicationDraft) error {
		current, e := l.session()
		if e != nil || current.MID != a.MID || current.Revision != a.Revision || job.Context.Authorization != actor.Authorization || draft.CreatorApp != "bilibili" || len(draft.Artifacts) != 1 {
			return errChanged
		}
		m, e := l.material(ctx, a, draft.Artifacts[0].ID)
		if e != nil || m != draft.Artifacts[0] {
			return errMaterial
		}
		return nil
	}
	open := func(ctx context.Context, m apphost.PublicationArtifact) (io.ReadCloser, error) {
		return l.openMaterial(ctx, a, m, true)
	}
	publisher := apphost.NewPublisher(registry, store, validate, open).RequireOwnerReview().WithApplicationScope(func(id string) bool { return id == "bilibili" }).WithRecoveryGuard(validate)
	publisher = publisher.WithPublicationHistory("bilibili", bilicoord.PublicationLocker(l.base))
	switch kind {
	case "reconcile":
		if !l.CurrentLogin(a.MID, a.Revision) {
			return nil, errChanged
		}
		result, e := publisher.ReconcileForOwner(ctx, actor, q.JobID, apphost.PublicationReconciliationQuery{Action: q.Action, Page: q.Page, PageSize: q.PageSize, BVID: q.BVID})
		if !l.CurrentLogin(a.MID, a.Revision) {
			return nil, errChanged
		}
		return result, e
	case "share-bilibili":
		if q.Action != kind || q.JobID != "" || !l.CurrentLogin(a.MID, a.Revision) {
			return nil, errChanged
		}
		added, e := publisher.SharePublicationHistory(ctx, actor, "bilibili")
		return map[string]int{"added": added}, e
	case "list":
		if q.AppID != "local" && q.AppID != "bilibili" {
			return nil, errPublication
		}
		page, e := publisher.ListForOwner(ctx, actor, q.AppID, q.After, q.Limit)
		return map[string]any{"tasks": page}, e
	case "draft":
		if q.AppID != "bilibili" || len(q.ArtifactIDs) != 1 || strings.TrimSpace(q.Title) == "" || len(q.Key) < 12 || len(q.Key) > 128 {
			return nil, errPublication
		}
		m, e := l.material(ctx, a, q.ArtifactIDs[0])
		if e != nil {
			return nil, e
		}
		actor.RequestKey = fmt.Sprintf("draft-%x", sha256.Sum256([]byte(q.Key)))
		return publisher.Draft(ctx, actor, apphost.PublicationDraft{CreatorApp: "bilibili", Title: strings.TrimSpace(q.Title), Body: strings.TrimSpace(q.Body), Artifacts: []apphost.PublicationArtifact{m}, Origin: json.RawMessage(`{"creator_draft":true}`)})
	case "review", "approve":
		review, e := publisher.ReviewForOwner(ctx, actor, "bilibili", q.JobID)
		if e != nil {
			return nil, e
		}
		if len(review.Artifacts) != 1 || q.AppID != "bilibili" {
			return nil, errPublication
		}
		m := review.Artifacts[0]
		// Recheck the exact preview on both sides of owner approval. The adapter's
		// upload reader verifies it again before the first byte can leave the app.
		file, e := l.openMaterial(ctx, a, m, true)
		if e != nil {
			return nil, e
		}
		file.Close()
		targets := publisher.Discover(ctx)
		proof := ""
		if len(targets) == 1 {
			workflow, ok := registration.Provider.(apphost.CheckpointedPublicationProvider)
			if !ok {
				return nil, errPublication
			}
			grant, e := workflow.PublicationGrant(ctx, targets[0])
			if e != nil || !grant.Allowed {
				return nil, errPublication
			}
			binding, _ := json.Marshal([]any{q.JobID, review.Revision, review.Task.ManifestSHA256, targets[0], grant.Version, review.Prior})
			proof = l.ticket(a, "approval/"+string(binding))
		}
		if kind == "review" {
			return struct {
				apphost.PublicationReview
				Targets []apphost.ConnectionRef `json:"targets"`
				Options json.RawMessage         `json:"platform_options,omitempty"`
				Preview string                  `json:"preview_url"`
				Proof   string                  `json:"proof"`
			}{review, targets, review.Options, l.previewURL(a, m.ID), proof}, nil
		}
		if proof == "" || !hmac.Equal([]byte(proof), []byte(q.Proof)) || q.Visibility != "public" || q.ConnectionID != targets[0].ConnectionID {
			return nil, errPublication
		}
		return publisher.ApproveAndSubmit(ctx, actor, q.PublicationApproval)
	case "cancel", "status", "resume":
		if q.Action != kind || q.JobID == "" {
			return nil, errPublication
		}
		return publisher.Action(ctx, actor, q.JobID, kind)
	}
	return nil, errPublication
}
