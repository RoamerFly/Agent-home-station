package station

import (
	"context"
	"errors"
	"net/url"
	"time"

	"wechat-bot/internal/workbench/biliplatform"
)

var biliDanmakuZone = biliplatform.DanmakuZone

const (
	biliDanmakuStats = biliplatform.DanmakuStats
	biliDanmakuLike  = biliplatform.DanmakuLike
)

func (b *biliWorkbench) danmakuRead(ctx context.Context, cookie, path string, query url.Values) ([]byte, error) {
	if err := b.powerCheck(); err != nil {
		return nil, err
	}
	if pause, active := b.platformBackoff(time.Now()); active {
		return nil, pause
	}
	// Leave a gap between the successive player and history reads of each work.
	timer := time.NewTimer(350 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
	}
	req, err := biliplatform.NewRequest(ctx, path, query, cookie, false)
	if err != nil {
		return nil, err
	}
	raw, err := biliplatform.Raw(b.client, req)
	return raw, b.platformError(err)
}

func (b *biliWorkbench) collectBiliDanmaku(ctx context.Context, a creatorPlatformAccount, work, month string, from, until int64) ([]creatorComment, bool, error) {
	owned, err := b.ownedContent(ctx, biliWorkbenchInput{Kind: "video", BVID: work}, a.Cookie, a.ID)
	if err != nil {
		return nil, false, err
	}
	read := func(ctx context.Context, path string, q url.Values) ([]byte, error) {
		return b.danmakuRead(ctx, a.Cookie, path, q)
	}
	rows, limited, err := biliplatform.CollectDanmaku(ctx, read, a.ID, owned.OID, owned.Data, month, from, until)
	var response *biliplatform.DanmakuError
	if errors.As(err, &response) {
		err = &biliResponseError{Code: response.Code, Message: "弹幕读取未成功"}
	}
	var events []creatorComment
	for _, row := range rows {
		events = append(events, creatorComment{Work: work, ID: row.ID, Text: creatorEvidenceText(row.Text, 1000), Time: row.Time, CanLike: true, Danmaku: true})
	}
	return events, limited, err
}

func biliDanmakuTarget(id string) (string, string, bool) { return biliplatform.DanmakuTarget(id) }

func (b *biliWorkbench) danmakuLiked(ctx context.Context, cookie, cid, id string) (bool, error) {
	out, err := b.api(ctx, biliDanmakuStats, url.Values{"oid": {cid}, "ids": {id}}, cookie, false)
	if err != nil {
		return false, err
	}
	return biliplatform.DanmakuLiked(out, id)
}
