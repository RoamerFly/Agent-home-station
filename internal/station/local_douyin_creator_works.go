package station

import (
	"context"
	"errors"
	"os"
	"slices"
	"time"

	"wechat-bot/internal/apphost"
	"wechat-bot/internal/stationbrowser"
	"wechat-bot/internal/workbench/douyincatalog"
)

type localCreatorWorksCursor = douyincatalog.Cursor
type localCreatorWorkSnapshot = douyincatalog.Snapshot
type localCreatorWorksIndex = douyincatalog.Index

func (p *localDouyinWebObservation) readCreatorWorks(ctx context.Context, access localDouyinWebAccess, in apphost.ObservationRequest, authorize func() error) (apphost.ObservationPage, error) {
	if owner, err := loadCreatorOwner(access); owner.Changed || err != nil && !errors.Is(err, os.ErrNotExist) {
		return apphost.ObservationPage{}, apphost.ErrObservationWebSnapshotChanged
	}
	cursor, err := douyincatalog.ParseCursor(in.Cursor, in.Limit)
	if err != nil {
		return apphost.ObservationPage{}, err
	}
	manager := p.home.douyinWeb
	manager.mu.Lock()
	read, service := manager.readWorks, manager.ctx
	manager.mu.Unlock()
	if read == nil {
		return apphost.ObservationPage{}, apphost.ErrObservationBrowserUnavailable
	}
	readCtx, cancel := context.WithTimeout(ctx, stationbrowser.DouyinCreatorWorksTimeout(cursor.Request.Page))
	defer cancel()
	stop := context.AfterFunc(service, cancel)
	defer stop()
	if err := authorize(); err != nil {
		return apphost.ObservationPage{}, err
	}
	result, err := read(readCtx, access.profile, cursor.Request, authorize)
	if authErr := authorize(); authErr != nil {
		return apphost.ObservationPage{}, authErr
	}
	switch {
	case errors.Is(err, stationbrowser.ErrCreatorWorksAccountChanged):
		return apphost.ObservationPage{}, p.creatorWorksAccountChanged(ctx, access)
	case errors.Is(err, stationbrowser.ErrCreatorWorksListNotObserved):
		return apphost.ObservationPage{}, apphost.ErrObservationDouyinWorksListNotObserved
	case errors.Is(err, stationbrowser.ErrCreatorWorksChanged):
		return apphost.ObservationPage{}, apphost.ErrObservationWebSnapshotChanged
	case errors.Is(err, stationbrowser.ErrCreatorWorksResponseTooLarge):
		return apphost.ObservationPage{}, apphost.ErrObservationDouyinWorksResponseTooLarge
	case errors.Is(err, stationbrowser.ErrCreatorWorksOwnerUnverified):
		return apphost.ObservationPage{}, apphost.ErrObservationDouyinWorksOwnerUnverified
	case errors.Is(err, stationbrowser.ErrCreatorWorksAccessRejected):
		return apphost.ObservationPage{}, apphost.ErrObservationDouyinWorksAccessRejected
	case errors.Is(err, stationbrowser.ErrCreatorWorksResponseUnverified), errors.Is(err, stationbrowser.ErrCreatorWorksUnavailable):
		return apphost.ObservationPage{}, apphost.ErrObservationDouyinWorksResponseUnverified
	case errors.Is(err, stationbrowser.ErrCreatorWorksNextUnavailable):
		if summary := stationbrowser.CreatorWorksNextSummary(err); summary != "" {
			return apphost.ObservationPage{}, apphost.NewObservationWorksNextFailure(summary)
		}
		return apphost.ObservationPage{}, apphost.ErrObservationDouyinWorksNextUnavailable
	case err != nil:
		return apphost.ObservationPage{}, localDouyinWebReadError(err)
	}
	if result.Account == "" || result.PageKey == "" || cursor.Offset > len(result.Works) {
		return apphost.ObservationPage{}, apphost.ErrObservationWebSnapshotChanged
	}
	if cursor.Account != "" && cursor.Account != result.Account {
		return apphost.ObservationPage{}, p.creatorWorksAccountChanged(ctx, access)
	}
	if err := p.admitCreatorAccount(ctx, access, result.Account); err != nil {
		return apphost.ObservationPage{}, err
	}
	works, page, err := cursor.Slice(result)
	if err != nil {
		return apphost.ObservationPage{}, err
	}
	end := cursor.Offset + len(works)
	now := time.Now().UTC()
	if access.record.Memory.Works != "" || access.record.Memory.Comments != "" {
		saved := make([]localDouyinMemoryRecord, 0, len(works))
		for _, work := range works {
			saved = append(saved, localDouyinMemoryRecord{ID: work.ID, Work: work.ID, Label: work.Title, Text: creatorWorkText(work),
				URL: stationbrowser.DouyinCreatorManageURL, Coverage: "本人作品 · 创作者管理页文字快照", At: now.Format(localDouyinMemoryTime)})
		}
		if err := manager.captureMemory(ctx, access.record, douyinMemoryWorks, result.Account, saved); err != nil {
			return apphost.ObservationPage{}, err
		}
	}
	ids, err := p.creatorWorks.Add(access.connection.AccountID, access.version, cursor.Request, result, works, now)
	if err != nil {
		return apphost.ObservationPage{}, err
	}
	if err := manager.captureWorksCatalog(ctx, access, cursor, result, works, end); err != nil {
		return apphost.ObservationPage{}, err
	}
	mediaFields := p.mediaFollowUps(ctx, access.record)
	imagesReady := access.record.ImagesEnabled && slices.ContainsFunc(works, douyincatalog.HasImages) && p.creatorImagesReady(ctx)
	for index, work := range works {
		title := work.Title
		if len([]rune(title)) > 160 {
			title = string([]rune(title)[:160]) + "…"
		}
		if title == "" {
			title = "作品 " + work.ID
		}
		fields := []apphost.ObservationField{apphost.ObservationPageText}
		for _, field := range mediaFields {
			if p.webObservationAllowed(access, ids[index], field) {
				fields = append(fields, field)
			}
		}
		if imagesReady && p.webObservationAllowed(access, ids[index], apphost.ObservationImages) {
			fields = append(fields, apphost.ObservationImages)
		}
		page.Chunks = append(page.Chunks, apphost.ObservationChunk{Position: cursor.Offset + index, Text: title + " · " + work.Visibility,
			SourceID: work.ID, SourceURL: stationbrowser.DouyinCreatorManageURL,
			FollowUpContentID: ids[index], FollowUpField: apphost.ObservationPageText, FollowUpFields: fields})
	}
	return page, nil
}

func (p *localDouyinWebObservation) creatorWorksAccountChanged(ctx context.Context, access localDouyinWebAccess) error {
	err := p.admitCreatorAccount(ctx, access, "")
	if err != nil && !errors.Is(err, apphost.ErrObservationWebSnapshotChanged) {
		return err
	}
	return apphost.ErrObservationDouyinWorksAccountChanged
}

func creatorWorkText(row stationbrowser.DouyinCreatorWork) string { return douyincatalog.Text(row) }

// Public video and comment endpoints do not attest creator ownership. Before
// using a creator handle there, verify the exact work on its management page.
func (p *localDouyinWebObservation) recheckCreatorVideo(ctx context.Context, a localDouyinWebAccess, target localDouyinWebTarget, authorize func() error) error {
	if target.creatorAccount == "" {
		return nil
	}
	m := p.home.douyinWeb
	m.mu.Lock()
	read, service := m.readWorks, m.ctx
	m.mu.Unlock()
	if read == nil {
		return apphost.ErrObservationBrowserUnavailable
	}
	readCtx, cancel := context.WithTimeout(ctx, stationbrowser.DouyinCreatorWorksTimeout(target.creatorPage.Page))
	defer cancel()
	stop := context.AfterFunc(service, cancel)
	defer stop()
	if err := authorize(); err != nil {
		return err
	}
	page, err := read(readCtx, a.profile, target.creatorPage, authorize)
	if denied := authorize(); denied != nil {
		return denied
	}
	if errors.Is(err, stationbrowser.ErrCreatorWorksAccountChanged) || err == nil && page.Account != "" && page.Account != target.creatorAccount {
		return p.admitCreatorAccount(ctx, a, "")
	}
	if errors.Is(err, stationbrowser.ErrCreatorWorksChanged) || errors.Is(err, stationbrowser.ErrCreatorWorksUnavailable) || errors.Is(err, stationbrowser.ErrCreatorWorksNextUnavailable) {
		return apphost.ErrObservationWebSnapshotChanged
	}
	if err != nil {
		return localDouyinWebReadError(err)
	}
	if page.Account == target.creatorAccount && page.PageKey != "" {
		for _, work := range page.Works {
			if work.ID == target.videoID && work.Video && work.Visibility == "公开" && !work.Reviewing {
				return nil
			}
		}
	}
	return apphost.ErrObservationWebSnapshotChanged
}
