package station

import (
	"net/http"

	"wechat-bot/internal/apphost"
	"wechat-bot/internal/stationhost"
	"wechat-bot/internal/websession"
)

// attachApplications prepares the verified providers before the station host
// publishes their routes or starts background restoration.
func (h *localChatService) attachApplications(registry apphost.Registry) (apphost.Registry, []stationhost.Attachment, error) {
	registry, err := h.home.bindBundledObservationApps(registry)
	if err != nil {
		return apphost.Registry{}, nil, err
	}
	registry, h.wechat, err = bindStationWechat(registry, h.home.dataDir, h.home.root, h.models.applicationModel("wechat"), h.home.artifacts, h.projectTools.options,
		stationLocalASR{version: h.home.localStationASRVersion, transcribe: h.home.transcribeLocalStationAudio},
		stationLocalVision{version: h.home.localStationVisionVersion, observe: h.home.observeLocalStationImages},
		stationDocumentTools{available: h.home.stationDocumentAvailable, inspect: h.home.inspectStationDocument,
			exportAvailable: h.home.stationDocumentExportAvailable, exportPDF: h.home.exportStationDocumentPDF,
			imageAvailable: h.home.stationDocumentImageAvailable, reconstructImage: h.home.reconstructStationDocumentImage,
			illustrationsAvailable: h.home.stationDocumentIllustrationsAvailable,
			reviseAvailable:        h.home.stationDocumentRevisionAvailable, reviseTitle: h.home.reviseStationDocumentTitle})
	if err != nil {
		return apphost.Registry{}, nil, err
	}
	h.creator = &creatorAutomation{chat: h,
		bilibili: creatorAutomationLane{wake: make(chan struct{}, 1)}, douyin: creatorAutomationLane{wake: make(chan struct{}, 1)},
		scanPage: map[string]int{}}
	apps := []stationhost.Attachment{{Mount: func(owner *websession.Store, mux *http.ServeMux) {
		h.home.appPersonaRoutes(owner, mux, registry)
		h.home.bilibiliRoutes(owner, mux, registry)
		h.home.douyinRoutes(owner, mux, registry, h.ctx)
		mountCreator := func(app string) {
			h.creator.routes(owner, mux, app)
			h.home.creatorUsageRoutes(owner, mux, app)
			go h.creator.run(h.ctx, app)
		}
		if h.home.biliWorkbench != nil {
			h.creator.biliCleanupJobRoutes(owner, mux)
			h.creator.biliDanmakuRoutes(owner, mux)
			go h.creator.runBiliDanmaku(h.ctx)
			go h.creator.runBiliCleanupJobs(h.ctx)
			mountCreator("bilibili")
		}
		if _, ok := registry.Lookup("douyin"); ok {
			h.creator.douyinCommentRoutes(owner, mux)
			h.creator.douyinUnderstandingRoutes(owner, mux)
			mountCreator("douyin")
		}
	}}}
	if h.wechat != nil {
		h.wechat.stationConversation = h.conversation
		h.wechat.localChat = h
		apps = append(apps, h.wechat.attachment(h.home.applicationOwner))
	} else {
		registry, apps, err = attachStationWechatArchive(registry, h.home.dataDir, apps)
		if err != nil {
			return apphost.Registry{}, nil, err
		}
	}
	visible := registry.WithVisibility(h.home.applicationVisible)
	apps = append(apps, stationhost.Attachment{Mount: func(owner *websession.Store, mux *http.ServeMux) {
		applicationConfigurationRoutes(owner, mux, visible)
	}})
	return visible, apps, nil
}
