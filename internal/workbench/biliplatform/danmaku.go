package biliplatform

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type DanmakuRead func(context.Context, string, url.Values) ([]byte, error)
type Danmaku struct {
	ID, Text string
	Time     int64
}
type DanmakuError struct{ Code int }

func (e *DanmakuError) Error() string {
	return fmt.Sprintf("弹幕读取未成功，B 站返回 %d", e.Code)
}

var DanmakuZone = time.FixedZone("UTC+8", 8*60*60)

const (
	DanmakuStats = "/x/v2/dm/thumbup/stats"
	DanmakuLike  = "/x/v2/dm/thumbup/add"
)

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
			return nil, &DanmakuError{response.Code}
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

func biliDanmakuParts(aid string, view map[string]any) ([]biliDanmakuPart, error) {
	pages, _ := view["pages"].([]any)
	if len(pages) == 0 && biliInteger.MatchString(biliString(view["cid"])) {
		pages = []any{view}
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
	if len(parts) == 0 || !biliInteger.MatchString(aid) {
		return nil, errors.New("B 站未返回可核对的弹幕分 P")
	}
	return parts, nil
}

func danmakuHistoryDates(ctx context.Context, read DanmakuRead, cid, month string) ([]string, error) {
	raw, err := read(ctx, "/x/v2/dm/history/index", url.Values{"type": {"1"}, "oid": {cid}, "month": {month}})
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
		return nil, &DanmakuError{*out.Code}
	}
	return out.Days, nil
}

// Both history snapshots and the current player pool may contain older entries.
// The sender timestamp determines inclusion; the playback position does not.
func CollectDanmaku(ctx context.Context, fetch DanmakuRead, mid, aid string, view map[string]any, month string, from, until int64) ([]Danmaku, bool, error) {
	parts, err := biliDanmakuParts(aid, view)
	if err != nil {
		return nil, false, err
	}
	ownHash := strconv.FormatUint(uint64(crc32.ChecksumIEEE([]byte(mid))), 16)
	var events []Danmaku
	limited := false
	today := time.Now().In(DanmakuZone).Format(time.DateOnly)
	for _, part := range parts {
		seen := map[string]bool{}
		covered := map[string]bool{}
		read := func(path string, query url.Values) (int, error) {
			query.Set("oid", part.cid)
			query.Set("type", "1")
			raw, err := fetch(ctx, path, query)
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
				covered[time.Unix(row.posted, 0).In(DanmakuZone).Format(time.DateOnly)] = true
				if row.senderHash == "" {
					limited = true
					continue
				}
				if seen[row.id] || strings.TrimLeft(strings.ToLower(row.senderHash), "0") == strings.TrimLeft(ownHash, "0") {
					continue
				}
				seen[row.id] = true
				events = append(events, Danmaku{ID: "dm:" + part.cid + ":" + row.id,
					Text: row.text, Time: row.posted})
			}
			return len(rows), nil
		}
		for segment := int64(1); segment <= max(1, 1+(part.duration-1)/360); segment++ {
			if _, err := read("/x/v2/dm/web/seg.so", url.Values{"pid": {aid}, "segment_index": {strconv.FormatInt(segment, 10)}}); err != nil {
				return events, limited, err
			}
		}
		if month == "" {
			continue
		}
		dates, err := danmakuHistoryDates(ctx, fetch, part.cid, month)
		if err != nil {
			return events, limited, err
		}
		for _, date := range dates {
			day, err := time.ParseInLocation(time.DateOnly, date, DanmakuZone)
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

func HasDanmakuPart(aid string, view map[string]any, cid string) bool {
	parts, err := biliDanmakuParts(aid, view)
	if err != nil {
		return false
	}
	for _, p := range parts {
		if p.cid == cid {
			return true
		}
	}
	return false
}

func DanmakuTarget(id string) (cid, dmid string, ok bool) {
	id, prefix := strings.CutPrefix(id, "dm:")
	cid, dmid, split := strings.Cut(id, ":")
	return cid, dmid, prefix && split && biliInteger.MatchString(cid) && biliInteger.MatchString(dmid)
}

func DanmakuLiked(out map[string]any, id string) (bool, error) {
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
