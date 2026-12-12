package station

import (
	"context"
	"errors"
	"net/http"
	"time"

	"wechat-bot/internal/stationbrowser"
	"wechat-bot/internal/websession"
)

func (m *localDouyinWebLogin) creatorWorkEvidence(ctx context.Context, fish, owner, id string) (creatorPlatformAccount, creatorWorkContext, func() error, error) {
	var work creatorWorkContext
	catalog, record, err := m.readWorksCatalog(ctx, fish, owner)
	if err != nil {
		return creatorPlatformAccount{}, work, nil, err
	}
	account := creatorPlatformAccount{App: "douyin", Fish: fish, Owner: owner, ID: catalog.AccountID}
	check := func() error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !m.worksCatalogStillAuthorized(fish, owner, record, account.ID) {
			return errLocalDouyinNoticeGrant
		}
		return nil
	}
	for _, item := range catalog.Works {
		if item.ID != id || item.Visibility != "公开" || item.ReviewStatus != "not_reviewing" {
			continue
		}
		work.WorkID, work.Title, work.Description = item.ID, item.Title, item.Description
		work.OwnerNote, err = readBiliWorkNote(m.home.dataDir, account, id)
		if err != nil {
			return account, work, check, errors.New("号主备注暂不可读")
		}
		video := item.MediaType == "video"
		target := stationbrowser.DouyinCreatorWork{ID: item.ID, Visibility: item.Visibility, Video: video}
		saved, err := m.readSavedWorksEvidence(ctx, record, fish, owner, account.ID, []stationbrowser.DouyinCreatorWork{target}, true)
		if err != nil {
			return account, work, check, err
		}
		evidence := saved[id]
		if video {
			work.Recognition, work.Audio = evidence.VideoSummary, evidence.AudioSummary
			work.SourceKey = evidence.VideoSHA256
		} else {
			work.Recognition = evidence.ImageSummary
		}
		return account, work, check, check()
	}
	return account, work, check, errors.New("未找到当前账号的公开作品")
}

func (c *creatorAutomation) douyinUnderstandingRoutes(owner *websession.Store, mux *http.ServeMux) {
	handle := owner.Protect(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		id := r.PathValue("id")
		if !validLocalDouyinCommentID(id) {
			websession.Fail(w, 400, "请选择一个抖音作品")
			return
		}
		home := c.chat.home
		if home.douyinWeb == nil {
			websession.Fail(w, 503, "抖音工作台尚未就绪")
			return
		}
		identity, err := home.applicationOwner()
		if err != nil {
			websession.Fail(w, 409, err.Error())
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
		defer cancel()
		account, work, check, err := home.douyinWeb.creatorWorkEvidence(ctx, identity.FishID, identity.ID, id)
		if err == nil && work.Recognition != "" {
			work, err = c.chat.loadCreatorUnderstanding(ctx, account, work, r.Method == http.MethodPost, check)
		}
		if err != nil {
			websession.Fail(w, 409, err.Error())
			return
		}
		work.SourceKey = ""
		websession.Respond(w, 200, work)
	})
	const path = "/api/local/apps/douyin/workbench/recognition/{id}"
	mux.HandleFunc("GET "+path, handle)
	mux.HandleFunc("POST "+path, handle)

	note := owner.Protect(func(w http.ResponseWriter, r *http.Request) {
		home := c.chat.home
		creatorWorkNote(w, r, home, "douyin", func(ctx context.Context, id string) (creatorPlatformAccount, error) {
			identity, err := home.applicationOwner()
			if err != nil || home.douyinWeb == nil {
				return creatorPlatformAccount{}, errors.New("抖音工作台尚未就绪")
			}
			m := home.douyinWeb
			catalog, record, err := m.readWorksCatalog(ctx, identity.FishID, identity.ID)
			if err != nil {
				return creatorPlatformAccount{}, err
			}
			for _, work := range catalog.Works {
				if work.ID == id && douyinAutoCommentLikeWorkReason(work) == "" &&
					m.worksCatalogStillAuthorized(identity.FishID, identity.ID, record, catalog.AccountID) {
					return creatorPlatformAccount{App: "douyin", Fish: identity.FishID, Owner: identity.ID, ID: catalog.AccountID}, nil
				}
			}
			return creatorPlatformAccount{}, errors.New("未找到已核实的本人公开视频")
		})
	})
	workNotePath := "/api/local/apps/douyin/workbench/work-note/{id}"
	mux.HandleFunc("GET "+workNotePath, note)
	mux.HandleFunc("POST "+workNotePath, note)
}
