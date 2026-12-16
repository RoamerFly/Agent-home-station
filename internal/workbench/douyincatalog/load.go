package douyincatalog

import (
	"context"
	"slices"
	"time"
	"wechat-bot/internal/apphost"
	"wechat-bot/internal/stationbrowser"
)

// Destination binds a single online observation to one owner and grant.
// Storage remains with the caller. Recheck after every blocking handoff.
type Destination struct {
	Index          *Index
	Account, Grant string
	Remember       func(stationbrowser.DouyinCreatorWorksPage, []stationbrowser.DouyinCreatorWork, time.Time) error
	Save           func(stationbrowser.DouyinCreatorWorksPage, []stationbrowser.DouyinCreatorWork, int) error
	Fields         func() []apphost.ObservationField
	Images         func() bool
	Allowed        func(string, apphost.ObservationField) bool
}

func (c Cursor) Load(ctx, life context.Context, read Reader, profile string, authorize, changed func() error, translate func(error) error, admit func(string) error, d Destination) (apphost.ObservationPage, error) {
	var empty apphost.ObservationPage
	result, works, page, err := c.ReadPage(ctx, life, read, profile, authorize, changed, translate, admit)
	if err != nil {
		return empty, err
	}
	check := func() error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if life.Err() != nil {
			return life.Err()
		}
		return authorize()
	}
	if err := check(); err != nil {
		return empty, err
	}
	now := time.Now().UTC()
	if err := d.Remember(result, works, now); err != nil {
		return empty, err
	}
	if err := check(); err != nil {
		return empty, err
	}
	ids, err := d.Index.Add(d.Account, d.Grant, c.Request, result, works, now)
	if err != nil {
		return empty, err
	}
	if err := check(); err != nil {
		return empty, err
	}
	if err := d.Save(result, works, c.Offset+len(works)); err != nil {
		return empty, err
	}
	if err := check(); err != nil {
		return empty, err
	}
	out, err := c.Present(page, works, ids, d.Fields(), slices.ContainsFunc(works, HasImages) && d.Images(), d.Allowed)
	if err != nil {
		return empty, err
	}
	if err := check(); err != nil {
		return empty, err
	}
	return out, nil
}
