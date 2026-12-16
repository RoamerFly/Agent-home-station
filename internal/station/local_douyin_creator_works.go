package station

import (
	"context"
	"errors"
	"os"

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
	return cursor.Load(ctx, service, read, access.profile, authorize, func() error { return p.creatorWorksAccountChanged(ctx, access) }, localDouyinWebReadError, func(account string) error { return p.admitCreatorAccount(ctx, access, account) }, douyincatalog.Destination{
		Index: &p.creatorWorks, Account: access.connection.AccountID, Grant: access.version,
		Remember: func(result stationbrowser.DouyinCreatorWorksPage, works []stationbrowser.DouyinCreatorWork, now time.Time) error {
			if access.record.Memory.Works != "" || access.record.Memory.Comments != "" {
				saved := make([]localDouyinMemoryRecord, 0, len(works))
				for _, work := range works {
					saved = append(saved, localDouyinMemoryRecord{ID: work.ID, Work: work.ID, Label: work.Title, Text: creatorWorkText(work),
						URL: stationbrowser.DouyinCreatorManageURL, Coverage: "本人作品 · 创作者管理页文字快照", At: now.Format(localDouyinMemoryTime)})
				}
				if err := manager.captureMemory(ctx, access.record, douyinMemoryWorks, result.Account, saved); err != nil {
					return err
				}
			}
			return nil
		},
		Save: func(result stationbrowser.DouyinCreatorWorksPage, works []stationbrowser.DouyinCreatorWork, end int) error {
			return manager.captureWorksCatalog(ctx, access, cursor, result, works, end)
		},
		Fields: func() []apphost.ObservationField { return p.mediaFollowUps(ctx, access.record) },
		Images: func() bool { return access.record.ImagesEnabled && p.creatorImagesReady(ctx) },
		Allowed: func(id string, field apphost.ObservationField) bool {
			return p.webObservationAllowed(access, id, field)
		},
	})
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
	return douyincatalog.RecheckVideo(ctx, service, read, a.profile, target.creatorPage, target.creatorAccount, target.videoID, authorize, func() error { return p.admitCreatorAccount(ctx, a, "") }, localDouyinWebReadError)
}
