package station

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/crc32"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var biliDanmakuZone = time.FixedZone("UTC+8", 8*60*60)

const (
	biliDanmakuStats = "/x/v2/dm/thumbup/stats"
	biliDanmakuLike  = "/x/v2/dm/thumbup/add"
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
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.bilibili.com"+path+"?"+query.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Cookie", cookie)
	req.Header.Set("User-Agent", "Mozilla/5.0")
	req.Header.Set("Referer", "https://www.bilibili.com/")
	resp, err := b.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("B 站弹幕读取连接失败")
	}
	defer resp.Body.Close()
	if resp.StatusCode == 412 || resp.StatusCode == 429 {
		return nil, b.throttlePlatform(time.Now(), resp.StatusCode, resp.Header.Get("Retry-After"))
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &biliResponseError{httpStatus: resp.StatusCode}
	}
	const limit = 8 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(raw) > limit {
		return nil, errors.New("B 站弹幕响应未完整接收")
	}
	return raw, nil
}

type biliDanmakuRow struct {
	id, text, senderHash string
	posted               int64
}

func readDanmakuWire(raw []byte, visit func(field, number uint64, data []byte)) error {
	invalid := errors.New("B 站弹幕二进制格式无效")
	for len(raw) > 0 {
		tag, n := binary.Uvarint(raw)
		if n <= 0 || tag>>3 == 0 {
			return invalid
		}
		raw = raw[n:]
		var number uint64
		var data []byte
		var size uint64
		switch tag & 7 {
		case 0:
			value, n := binary.Uvarint(raw)
			if n <= 0 {
				return invalid
			}
			number, size = value, uint64(n)
		case 1:
			size = 8
		case 2:
			length, n := binary.Uvarint(raw)
			if n <= 0 || length > uint64(len(raw)-n) {
				return invalid
			}
			raw, size = raw[n:], length
			data = raw[:size]
		case 5:
			size = 4
		default:
			return invalid
		}
		if size > uint64(len(raw)) {
			return invalid
		}
		visit(tag>>3, number, data)
		raw = raw[size:]
	}
	return nil
}

func decodeBiliDanmaku(raw []byte) ([]biliDanmakuRow, error) {
	if len(raw) > 0 && (raw[0] == '{' || raw[0] == '<') {
		var response struct {
			Code int `json:"code"`
		}
		if json.Unmarshal(raw, &response) == nil && response.Code != 0 {
			return nil, &biliResponseError{code: response.Code, message: "弹幕读取未成功"}
		}
		return nil, errors.New("B 站未返回弹幕二进制数据")
	}
	var rows []biliDanmakuRow
	var invalid error
	err := readDanmakuWire(raw, func(field, _ uint64, data []byte) {
		if field != 1 {
			return
		}
		var row biliDanmakuRow
		var id uint64
		if err := readDanmakuWire(data, func(field, value uint64, text []byte) {
			switch field {
			case 1:
				id = value
			case 6:
				row.senderHash = string(text)
			case 7:
				row.text = string(text)
			case 8:
				row.posted = int64(value)
			case 12:
				row.id = string(text)
			}
		}); err != nil {
			invalid = err
			return
		}
		if row.id == "" && id != 0 {
			row.id = strconv.FormatUint(id, 10)
		}
		if biliInteger.MatchString(row.id) && row.posted > 0 {
			rows = append(rows, row)
		}
	})
	return rows, errors.Join(err, invalid)
}

type biliDanmakuPart struct {
	cid      string
	duration int64
}

func biliDanmakuParts(v biliOwnContent) ([]biliDanmakuPart, error) {
	pages, _ := v.Data["pages"].([]any)
	if len(pages) == 0 && biliInteger.MatchString(biliString(v.Data["cid"])) {
		pages = []any{v.Data}
	}
	parts := make([]biliDanmakuPart, 0, len(pages))
	seen := map[string]bool{}
	for _, raw := range pages {
		p := biliMap(raw)
		cid := biliString(p["cid"])
		seconds, err := strconv.ParseInt(biliString(p["duration"]), 10, 64)
		if !biliInteger.MatchString(cid) || err != nil || seconds < 0 {
			return nil, errors.New("B 站视频分 P 或时长无法核对")
		}
		if !seen[cid] {
			parts = append(parts, biliDanmakuPart{cid, seconds})
			seen[cid] = true
		}
	}
	if len(parts) == 0 || !biliInteger.MatchString(v.OID) {
		return nil, errors.New("B 站未返回可核对的弹幕分 P")
	}
	return parts, nil
}

func (b *biliWorkbench) danmakuHistoryDates(ctx context.Context, cookie, cid, month string) ([]string, error) {
	raw, err := b.danmakuRead(ctx, cookie, "/x/v2/dm/history/index", url.Values{"type": {"1"}, "oid": {cid}, "month": {month}})
	if err != nil {
		return nil, err
	}
	var out struct {
		Code *int     `json:"code"`
		Days []string `json:"data"`
	}
	if json.Unmarshal(raw, &out) != nil || out.Code == nil {
		return nil, errors.New("B 站历史弹幕日期格式无效")
	}
	if *out.Code != 0 {
		return nil, &biliResponseError{code: *out.Code, message: "历史弹幕日期读取未成功"}
	}
	return out.Days, nil
}

// Both history snapshots and the current player pool may contain older entries.
// The sender timestamp determines inclusion; the playback position does not.
func (b *biliWorkbench) collectBiliDanmaku(ctx context.Context, a creatorPlatformAccount, work, month string, from, until int64) ([]creatorComment, bool, error) {
	owned, err := b.ownedContent(ctx, biliWorkbenchInput{Kind: "video", BVID: work}, a.Cookie, a.ID)
	if err != nil {
		return nil, false, err
	}
	parts, err := biliDanmakuParts(owned)
	if err != nil {
		return nil, false, err
	}
	ownHash := strconv.FormatUint(uint64(crc32.ChecksumIEEE([]byte(a.ID))), 16)
	var events []creatorComment
	limited := false
	today := time.Now().In(biliDanmakuZone).Format(time.DateOnly)
	for _, part := range parts {
		seen := map[string]bool{}
		covered := map[string]bool{}
		read := func(path string, query url.Values) (int, error) {
			query.Set("oid", part.cid)
			query.Set("type", "1")
			raw, err := b.danmakuRead(ctx, a.Cookie, path, query)
			if err != nil {
				return 0, err
			}
			rows, err := decodeBiliDanmaku(raw)
			if err != nil {
				return 0, err
			}
			for _, row := range rows {
				if row.posted < from || row.posted >= until {
					continue
				}
				covered[time.Unix(row.posted, 0).In(biliDanmakuZone).Format(time.DateOnly)] = true
				if seen[row.id] || strings.TrimLeft(strings.ToLower(row.senderHash), "0") == strings.TrimLeft(ownHash, "0") {
					continue
				}
				seen[row.id] = true
				events = append(events, creatorComment{Work: work, ID: "dm:" + part.cid + ":" + row.id,
					Text: creatorEvidenceText(row.text, 1000), Time: row.posted, CanLike: true, Danmaku: true})
			}
			return len(rows), nil
		}
		for segment := int64(1); segment <= max(1, (part.duration+359)/360); segment++ {
			if _, err := read("/x/v2/dm/web/seg.so", url.Values{"pid": {owned.OID}, "segment_index": {strconv.FormatInt(segment, 10)}}); err != nil {
				return events, limited, err
			}
		}
		if month == "" {
			continue
		}
		dates, err := b.danmakuHistoryDates(ctx, a.Cookie, part.cid, month)
		if err != nil {
			return events, limited, err
		}
		for _, date := range dates {
			day, err := time.ParseInLocation(time.DateOnly, date, biliDanmakuZone)
			if err != nil || day.Format("2006-01") != month {
				return events, limited, errors.New("B 站返回的历史弹幕日期超出请求月份")
			}
			if date >= today || day.Unix() >= until {
				continue
			}
			count, err := read("/x/v2/dm/web/history/seg.so", url.Values{"date": {date}})
			if err != nil {
				return events, limited, err
			}
			// The historical player view is a bounded snapshot. Flag possible truncation.
			limited = limited || count >= 500
		}
		for _, date := range dates {
			if !covered[date] && date <= today {
				limited = true
			}
		}
	}
	return events, limited, nil
}

func biliDanmakuTarget(id string) (cid, dmid string, ok bool) {
	id, prefix := strings.CutPrefix(id, "dm:")
	cid, dmid, split := strings.Cut(id, ":")
	return cid, dmid, prefix && split && biliInteger.MatchString(cid) && biliInteger.MatchString(dmid)
}

func (b *biliWorkbench) danmakuLiked(ctx context.Context, cookie, cid, id string) (bool, error) {
	out, err := b.api(ctx, biliDanmakuStats, url.Values{"oid": {cid}, "ids": {id}}, cookie, false)
	if err != nil {
		return false, err
	}
	row := biliMap(out[id])
	liked := biliString(row["user_like"])
	if key := biliString(row["id_str"]); key != "" && key != id {
		return false, errors.New("B 站返回了不同弹幕的点赞状态")
	}
	if liked != "0" && liked != "1" {
		return false, errors.New("B 站未返回该弹幕的可核对点赞状态")
	}
	return liked == "1", nil
}
