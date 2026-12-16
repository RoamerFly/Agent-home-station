package douyincatalog

import (
	"context"
	"errors"
	"wechat-bot/internal/apphost"
	"wechat-bot/internal/stationbrowser"
)

type Reader func(context.Context, string, stationbrowser.DouyinCreatorWorksRequest, func() error) (stationbrowser.DouyinCreatorWorksPage, error)

// Read keeps the browser call between two live authorization checks.
// A disconnect while the browser is busy invalidates even a successful page.
func Read(ctx, life context.Context, read Reader, profile string, request stationbrowser.DouyinCreatorWorksRequest, authorize func() error) (stationbrowser.DouyinCreatorWorksPage, error) {
	var empty stationbrowser.DouyinCreatorWorksPage
	if read == nil {
		return empty, apphost.ErrObservationBrowserUnavailable
	}
	call, cancel := context.WithTimeout(ctx, stationbrowser.DouyinCreatorWorksTimeout(request.Page))
	defer cancel()
	stop := context.AfterFunc(life, cancel)
	defer stop()
	if err := authorize(); err != nil {
		return empty, err
	}
	if err := life.Err(); err != nil {
		return empty, err
	}
	page, err := read(call, profile, request, authorize)
	if denied := authorize(); denied != nil {
		return empty, denied
	}
	if denied := life.Err(); denied != nil {
		return empty, denied
	}
	if err == nil && call.Err() != nil {
		return empty, call.Err()
	}
	return page, err
}

func (cursor Cursor) Observe(ctx, life context.Context, read Reader, profile string, authorize func() error, changed func() error, translate func(error) error) (stationbrowser.DouyinCreatorWorksPage, error) {
	result, err := Read(ctx, life, read, profile, cursor.Request, authorize)
	switch {
	case errors.Is(err, stationbrowser.ErrCreatorWorksAccountChanged):
		return stationbrowser.DouyinCreatorWorksPage{}, changed()
	case errors.Is(err, stationbrowser.ErrCreatorWorksListNotObserved):
		return stationbrowser.DouyinCreatorWorksPage{}, apphost.ErrObservationDouyinWorksListNotObserved
	case errors.Is(err, stationbrowser.ErrCreatorWorksChanged):
		return stationbrowser.DouyinCreatorWorksPage{}, apphost.ErrObservationWebSnapshotChanged
	case errors.Is(err, stationbrowser.ErrCreatorWorksResponseTooLarge):
		return stationbrowser.DouyinCreatorWorksPage{}, apphost.ErrObservationDouyinWorksResponseTooLarge
	case errors.Is(err, stationbrowser.ErrCreatorWorksOwnerUnverified):
		return stationbrowser.DouyinCreatorWorksPage{}, apphost.ErrObservationDouyinWorksOwnerUnverified
	case errors.Is(err, stationbrowser.ErrCreatorWorksAccessRejected):
		return stationbrowser.DouyinCreatorWorksPage{}, apphost.ErrObservationDouyinWorksAccessRejected
	case errors.Is(err, stationbrowser.ErrCreatorWorksResponseUnverified), errors.Is(err, stationbrowser.ErrCreatorWorksUnavailable):
		return stationbrowser.DouyinCreatorWorksPage{}, apphost.ErrObservationDouyinWorksResponseUnverified
	case errors.Is(err, stationbrowser.ErrCreatorWorksNextUnavailable):
		if summary := stationbrowser.CreatorWorksNextSummary(err); summary != "" {
			return stationbrowser.DouyinCreatorWorksPage{}, apphost.NewObservationWorksNextFailure(summary)
		}
		return stationbrowser.DouyinCreatorWorksPage{}, apphost.ErrObservationDouyinWorksNextUnavailable
	case err != nil:
		return stationbrowser.DouyinCreatorWorksPage{}, translate(err)
	}
	if result.Account == "" || result.PageKey == "" || cursor.Offset > len(result.Works) {
		return stationbrowser.DouyinCreatorWorksPage{}, apphost.ErrObservationWebSnapshotChanged
	}
	if cursor.Account != "" && cursor.Account != result.Account {
		return stationbrowser.DouyinCreatorWorksPage{}, changed()
	}

	return result, nil
}
func (cursor Cursor) Present(page apphost.ObservationPage, works []stationbrowser.DouyinCreatorWork, ids []string, mediaFields []apphost.ObservationField, imagesReady bool, allowed func(string, apphost.ObservationField) bool) (apphost.ObservationPage, error) {
	if len(ids) != len(works) {
		return apphost.ObservationPage{}, apphost.ErrObservationWebSnapshotChanged
	}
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
			if allowed(ids[index], field) {
				fields = append(fields, field)
			}
		}
		if imagesReady && allowed(ids[index], apphost.ObservationImages) {
			fields = append(fields, apphost.ObservationImages)
		}
		page.Chunks = append(page.Chunks, apphost.ObservationChunk{Position: cursor.Offset + index, Text: title + " · " + work.Visibility,
			SourceID: work.ID, SourceURL: stationbrowser.DouyinCreatorManageURL,
			FollowUpContentID: ids[index], FollowUpField: apphost.ObservationPageText, FollowUpFields: fields})
	}
	return page, nil
}

func RecheckVideo(ctx, service context.Context, read Reader, profile string, request stationbrowser.DouyinCreatorWorksRequest, account, video string, authorize func() error, changed func() error, translate func(error) error) error {
	page, err := Read(ctx, service, read, profile, request, authorize)
	if errors.Is(err, stationbrowser.ErrCreatorWorksAccountChanged) || err == nil && page.Account != "" && page.Account != account {
		return changed()
	}
	if errors.Is(err, stationbrowser.ErrCreatorWorksChanged) || errors.Is(err, stationbrowser.ErrCreatorWorksUnavailable) || errors.Is(err, stationbrowser.ErrCreatorWorksNextUnavailable) {
		return apphost.ErrObservationWebSnapshotChanged
	}
	if err != nil {
		return translate(err)
	}
	if page.Account == account && page.PageKey != "" {
		for _, work := range page.Works {
			if work.ID == video && work.Video && work.Visibility == "公开" && !work.Reviewing {
				return nil
			}
		}
	}
	return apphost.ErrObservationWebSnapshotChanged
}

// ReadPage admits the observed account before exposing any part of a page.
func (cursor Cursor) ReadPage(ctx, life context.Context, read Reader, profile string, authorize func() error, changed func() error, translate func(error) error, admit func(string) error) (stationbrowser.DouyinCreatorWorksPage, []stationbrowser.DouyinCreatorWork, apphost.ObservationPage, error) {
	result, err := cursor.Observe(ctx, life, read, profile, authorize, changed, translate)
	if err == nil {
		err = admit(result.Account)
	}
	if err != nil {
		return stationbrowser.DouyinCreatorWorksPage{}, nil, apphost.ObservationPage{}, err
	}
	works, page, err := cursor.Slice(result)
	if err != nil {
		return stationbrowser.DouyinCreatorWorksPage{}, nil, apphost.ObservationPage{}, err
	}
	return result, works, page, nil
}
