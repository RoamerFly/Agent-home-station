package station

import (
	"net/http"
	"os"
	"path/filepath"

	"wechat-bot/internal/apphost"
	"wechat-bot/internal/websession"
	"wechat-bot/internal/workbench/bilicoord"
	"wechat-bot/internal/workbench/creatorledger"
	"wechat-bot/internal/workbench/publicationmedia"
)

func coordinatePublication(p *apphost.Publisher) *apphost.Publisher {
	base, _ := os.UserCacheDir()
	return p.WithPublicationHistory("bilibili", bilicoord.PublicationLocker(base)).
		WithPublicationHistory("douyin", publicationmedia.PublicationLocker(base, "douyin"))
}

type stationVideoPermit struct {
	*bilicoord.Lease
	work, id, kind string
	batch          bool
	claim          *bilicoord.Reservation
}

func (p *stationVideoPermit) Prior() string {
	v := p.Get(p.work, p.id)
	if p.kind == "reply" {
		return v.Reply
	}
	if p.kind == "like" {
		return v.Like
	}
	return ""
}

func (p *stationVideoPermit) Reserve() error {
	claim, err := p.Lease.Reserve(p.work, p.id, p.kind, p.batch, 0)
	p.claim = claim
	return err
}
func (p *stationVideoPermit) Finish(state string) error {
	if p.claim == nil {
		return nil
	}
	return p.claim.Finish(state)
}

func videoCoordinator(base string) func(string, string, biliWorkbenchInput) (videoPermit, error) {
	return func(mid, work string, in biliWorkbenchInput) (videoPermit, error) {
		account, err := bilicoord.Acquire(base, mid)
		if err != nil {
			return nil, err
		}
		id, kind := in.Target, in.Action
		if id == "" {
			id = in.Root
		}
		if kind == "like" && !in.Liked {
			kind = "unlike"
		}
		return &stationVideoPermit{Lease: account, work: work, id: id, kind: kind, batch: in.expectedMID != ""}, nil
	}
}

func (b *biliWorkbench) interactionRoutes(auth *websession.Store, mux *http.ServeMux, h *localHomeService) {
	base, _ := os.UserCacheDir()
	b.coordinate = videoCoordinator(base)
	b.receiptSnapshot = func(mid string) (creatorledger.SharedReceipts, error) {
		history, err := bilicoord.Read(base, mid)
		if err != nil {
			return nil, err
		}
		return func(work, id string) (string, string) {
			item := history.Get(work, id)
			return item.Like, item.Reply
		}, nil
	}
	mux.HandleFunc("POST /api/local/apps/bilibili/workbench/share-receipts", auth.Protect(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		var in struct {
			MID     string `json:"account_mid"`
			Version string `json:"version"`
		}
		if !websession.Decode(w, r, &in) {
			return
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		owner, err := h.applicationOwner()
		a := b.savedSession()
		mid := a.MID
		if mid == "" {
			mid = biliCookieValue(a.Cookie, "DedeUserID")
		}
		if err != nil || a.Cookie == "" || mid != in.MID || !biliInteger.MatchString(mid) || b.powerCheck() != nil {
			websession.Fail(w, 409, "请核对当前主人身份和 B 站账号")
			return
		}
		scope := localCheckpointKey("creator-automation-v1", owner.FishID, owner.ID, "bilibili", mid)
		report, err := b.receiptArchive(h.dataDir, scope, mid).Merge(r.Context(), base, in.Version, func() bool {
			_, _, ok := auth.Lookup(r)
			current, e := h.applicationOwner()
			return ok && e == nil && current.FishID == owner.FishID && current.ID == owner.ID && b.powerCheck() == nil
		})
		if err != nil {
			websession.Fail(w, 400, err.Error())
			return
		}
		websession.Respond(w, 200, report)
	}))
}

func (b *biliWorkbench) receiptArchive(data, scope, mid string) bilicoord.Archive {
	return bilicoord.Archive{Ledger: filepath.Join(stationApplicationsDir(data), "creator-workbench"), Operations: filepath.Join(b.dir, "operations"), Scope: scope, MID: mid}
}
