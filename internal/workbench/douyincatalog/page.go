package douyincatalog

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strings"
	"time"

	"wechat-bot/internal/apphost"
	"wechat-bot/internal/stationbrowser"
)

type Cursor struct {
	Request          stationbrowser.DouyinCreatorWorksRequest
	PageKey, Account string
	Offset, Limit    int
}

func ParseCursor(encoded string, limit int) (Cursor, error) {
	if encoded == "" {
		if limit == 0 {
			limit = 20
		}
		if limit < 1 {
			return Cursor{}, apphost.ErrObservationAccountWorksPageSize
		}
		return Cursor{Limit: limit}, nil
	}
	if len(encoded) > base64.RawURLEncoding.EncodedLen(2048) {
		return Cursor{}, apphost.ErrObservationAccountWorksPageSize
	}
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	var c Cursor
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err != nil || d.Decode(&c) != nil || d.Decode(&struct{}{}) != io.EOF || c.Offset < 0 || c.Limit < 1 || c.Request.Page < 0 || c.Request.Page >= math.MaxInt-1 || limit != 0 && c.Limit != limit {
		return Cursor{}, apphost.ErrObservationAccountWorksPageSize
	}
	return c, nil
}

func NextRequest(page int, account, key string) stationbrowser.DouyinCreatorWorksRequest {
	return stationbrowser.DouyinCreatorWorksRequest{Page: page, PreviousAccount: account, PreviousPageKey: key}
}

func (c Cursor) Slice(page stationbrowser.DouyinCreatorWorksPage) ([]stationbrowser.DouyinCreatorWork, apphost.ObservationPage, error) {
	if page.Account == "" || page.PageKey == "" || c.Offset < 0 || c.Offset > len(page.Works) || c.Limit < 1 || c.PageKey != "" && c.PageKey != page.PageKey || c.Account != "" && c.Account != page.Account {
		return nil, apphost.ObservationPage{}, apphost.ErrObservationWebSnapshotChanged
	}
	end := c.Offset + min(c.Limit, len(page.Works)-c.Offset)
	rows := page.Works[c.Offset:end]
	coverage := fmt.Sprintf("已登录创作者管理页 · 第 %d 页 · 本次返回 %d 条可核对的本人作品", c.Request.Page+1, len(rows))
	if !page.CoverageKnown {
		coverage += "。平台未报告后续页，列表总覆盖待核对"
	}
	result := apphost.ObservationPage{Coverage: coverage, Complete: end == len(page.Works) && page.CoverageKnown && !page.HasMore}
	if !result.Complete {
		if end < len(page.Works) {
			c.Offset, c.Account, c.PageKey = end, page.Account, page.PageKey
		} else {
			c = Cursor{Limit: c.Limit, Request: NextRequest(c.Request.Page+1, page.Account, page.PageKey)}
		}
		raw, _ := json.Marshal(c)
		result.NextCursor = base64.RawURLEncoding.EncodeToString(raw)
	}
	return rows, result, nil
}

// PublicKind is for desktop interactions where incomplete moderation evidence is insufficient.
func PublicKind(row stationbrowser.DouyinCreatorWork) string {
	if row.Visibility != "公开" || row.Reviewing || row.ReviewStatus != "not_reviewing" {
		return ""
	}
	if row.Video {
		return "video"
	}
	if HasImages(row) {
		return "images"
	}
	return "unknown"
}

func Text(row stationbrowser.DouyinCreatorWork) string {
	lines := []string{"作品编号 " + row.ID, "可见范围 " + row.Visibility}
	if row.Title != "" {
		lines = append(lines, "标题 "+row.Title)
	}
	if row.Caption != "" {
		lines = append(lines, "简介 "+row.Caption)
	}
	if row.CreatedAt != "" {
		lines = append(lines, "创建时间 "+row.CreatedAt)
	}
	if row.ReviewStatus == "unknown" {
		lines = append(lines, "平台未提供完整审核或可用状态，暂待核对")
	} else if row.Reviewing {
		lines = append(lines, "平台记录显示审核中")
	}
	return strings.Join(lines, "\n")
}

func Details(snapshot Snapshot, limit int) apphost.ObservationPage {
	row := snapshot.Work
	coverage := "本人作品信息 · 创作者管理页快照 " + snapshot.Captured.Format(time.RFC3339) + " · 不含图文或视频画面理解"
	if limit <= 0 {
		limit = 2048
	}
	text := []rune(Text(row))
	if len(text) > limit {
		coverage += fmt.Sprintf(" · 显示 %d 字，共 %d 字，可增大 limit 重读", limit, len(text))
		text = text[:limit]
	}
	return apphost.ObservationPage{Complete: true, Coverage: coverage,
		Chunks: []apphost.ObservationChunk{{Text: string(text), SourceID: row.ID, SourceURL: stationbrowser.DouyinCreatorManageURL}}}
}
