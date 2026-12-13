package bilidesktop

import (
	"context"
	"net/url"

	"wechat-bot/internal/workbench/biliplatform"
	"wechat-bot/internal/workbenchlink"
)

// Browsing an interpretation needs the active account's catalogue, not a
// comment snapshot. Reading it must never start a platform or model request.
func (l *Library) WorkSource(ctx context.Context, mid, login, id string) (workbenchlink.WorkSource, error) {
	var source workbenchlink.WorkSource
	a, err := l.session()
	if err != nil || mid == "" || a.MID != mid || a.Revision != login {
		return source, errChanged
	}
	db, err := l.open(ctx)
	if err != nil {
		return source, err
	}
	defer db.Close()
	var works []work
	at, err := l.cache(ctx, db, mid, "works", "", &works, false)
	if err != nil {
		return source, err
	}
	for _, item := range works {
		if item.ID != id {
			continue
		}
		var note ownerNote
		if _, err = l.cache(ctx, db, mid, "note", id, &note, false); err != nil {
			return source, err
		}
		source = workbenchlink.WorkSource{AID: item.AID, Catalog: at, Title: item.Title, Description: item.Text, Note: note.Text, NoteRevision: note.Version}
		if current, e := l.session(); e != nil || current.Revision != login {
			return source, errChanged
		}
		return source, nil
	}
	return source, errChanged
}

func (l *Library) VideoCID(ctx context.Context, mid, login, id, aid string) (string, error) {
	a, err := l.session()
	if err != nil || a.MID != mid || a.Revision != login {
		return "", errChanged
	}
	var cid string
	err = l.refresh(ctx, a, func(get biliplatform.Get, _ map[string]any) error {
		var e error
		cid, e = ownedVideoCID(ctx, get, mid, id, aid)
		return e
	})
	return cid, err
}

func ownedVideoCID(ctx context.Context, get biliplatform.Get, mid, id, aid string) (string, error) {
	view, err := get(ctx, "/x/web-interface/view", url.Values{"bvid": {id}})
	if err != nil {
		return "", err
	}
	cid := str(view["cid"])
	if str(view["bvid"]) != id || str(view["aid"]) != aid || str(object(view["owner"])["mid"]) != mid || !positive.MatchString(cid) {
		return "", errChanged
	}
	return cid, nil
}
