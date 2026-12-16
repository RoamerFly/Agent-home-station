package station

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
	"wechat-bot/internal/workbench/bilicoord"

	"wechat-bot/internal/workbench/creatorledger"
)

func biliDanmakuFixtureRow(id uint64, when time.Time, sender string) []byte {
	appendText := func(raw []byte, field byte, value string) []byte {
		raw = append(raw, field*8+2)
		raw = binary.AppendUvarint(raw, uint64(len(value)))
		return append(raw, value...)
	}
	row := binary.AppendUvarint([]byte{8}, id)
	row = append(row, 64)
	row = binary.AppendUvarint(row, uint64(when.Unix()))
	row = appendText(row, 6, sender)
	row = appendText(row, 7, "合成弹幕")
	row = appendText(row, 12, strconv.FormatUint(id, 10))
	return append(append([]byte{10}, binary.AppendUvarint(nil, uint64(len(row)))...), row...)
}

func TestBiliDanmakuReadsAllPartsAndFiltersActualPostedDate(t *testing.T) {
	from := time.Date(2026, 12, 1, 0, 0, 0, 0, biliDanmakuZone)
	after := from.Add(time.Minute)
	ownerHash := fmt.Sprintf("%x", crc32.ChecksumIEEE([]byte("123")))
	const bigID = 98123456789012345
	var parts []string
	b := ownBiliFixture(t, func(r *http.Request) string {
		q := r.URL.Query()
		switch r.URL.Path {
		case "/x/web-interface/view":
			return `{"code":0,"data":{"bvid":"BV1GJ411x7h7","aid":42,"owner":{"mid":123},"pages":[{"cid":88,"duration":361},{"cid":89,"duration":10}]}}`
		case "/x/v2/dm/web/seg.so":
			parts = append(parts, q.Get("oid")+":"+q.Get("segment_index"))
			if q.Get("oid") == "88" && q.Get("segment_index") == "1" {
				result := biliDanmakuFixtureRow(bigID, after, "1234")
				result = append(result, biliDanmakuFixtureRow(101, from.Add(-time.Second), "1234")...)
				return string(append(result, biliDanmakuFixtureRow(102, after, ownerHash)...))
			}
			if q.Get("oid") == "89" {
				return string(biliDanmakuFixtureRow(110, after, "3456"))
			}
			return ""
		case "/x/v2/dm/history/index":
			return `{"code":0,"data":["2026-12-01"]}`
		case "/x/v2/dm/web/history/seg.so":
			if q.Get("oid") == "88" {
				result := biliDanmakuFixtureRow(bigID, after, "1234")
				return string(append(result, biliDanmakuFixtureRow(103, after, "6789")...))
			}
			return ""
		default:
			t.Fatalf("unexpected endpoint %s", r.URL.Path)
			return ""
		}
	})
	a := creatorPlatformAccount{ID: "123", Cookie: b.cookie()}
	events, limited, err := b.collectBiliDanmaku(t.Context(), a, "BV1GJ411x7h7", "2026-12", from.Unix(), after.Add(time.Hour).Unix())
	if err != nil || limited || len(events) != 3 || strings.Join(parts, ",") != "88:1,88:2,89:1" {
		t.Fatalf("unexpected collection: %+v segments=%v limited=%t err=%v", events, parts, limited, err)
	}
	if events[0].ID != "dm:88:98123456789012345" || events[1].ID != "dm:88:103" || events[2].ID != "dm:89:110" {
		t.Fatalf("date range, unique IDs or author filter failed: %+v", events)
	}
}

func TestBiliDanmakuOwnRoundsAndBatchReceipts(t *testing.T) {
	ctx := t.Context()
	fixture := localChatFixture(t)
	var writes int
	b := ownBiliFixture(t, func(r *http.Request) string {
		switch r.URL.Path {
		case biliDanmakuStats:
			if r.URL.Query().Get("oid") != "88" {
				t.Errorf("unexpected CID: %s", r.URL.RawQuery)
			}
			return `{"code":0,"data":{"200":{"user_like":1,"id_str":"200"},"201":{"user_like":0,"id_str":"201"}}}`
		case biliDanmakuLike:
			_ = r.ParseForm()
			if r.Method != http.MethodPost || r.Form.Get("op") != "1" || r.Form.Get("oid") != "88" || r.Form.Get("dmid") != "201" {
				t.Errorf("unexpected write: %s %v", r.Method, r.Form)
			}
			writes++
			return `{"code":0}`
		default:
			t.Errorf("unexpected route: %s", r.URL.Path)
			return ""
		}
	})
	base := t.TempDir()
	b.coordinate = videoCoordinator(base)
	fixture.handler.home.biliWorkbench = b
	c := &creatorAutomation{chat: fixture.handler.chat}
	a, err := c.account(ctx, "bilibili")
	if err != nil {
		t.Fatal(err)
	}
	db, err := openCreatorLedger(ctx, c.chat.home.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const work = "BV1GJ411x7h7"
	now := time.Date(2026, 12, 12, 8, 0, 0, 0, biliDanmakuZone)
	enabled := true
	if err := changeBiliDanmaku(ctx, db, a.Scope, biliDanmakuBatch{}, "settings", "", "", &enabled, now); err != nil {
		t.Fatal(err)
	}
	events := []creatorComment{
		{Work: work, ID: "dm:88:200", Time: now.Unix() - 1, Danmaku: true, CanLike: true},
		{Work: work, ID: "dm:88:201", Time: now.Unix(), Danmaku: true, CanLike: true},
	}
	if err := creatorledger.Collect(ctx, db, a.Scope, events, now); err != nil {
		t.Fatal(err)
	}
	if n, err := creatorledger.QueueManual(ctx, db, a.Scope, work, true, false, now); err != nil || n != 0 {
		t.Fatalf("comment operation selected danmaku: %d %v", n, err)
	}
	settings, err := creatorledger.ReadSettings(ctx, db, a.Scope)
	if err != nil || !settings.DanmakuLikes || settings.Likes {
		t.Fatalf("settings leaked between interaction types: %+v %v", settings, err)
	}
	round, err := creatorledger.Due(ctx, db, a.Scope, settings, now)
	if err != nil || round == nil || len(round.Comments) != 2 || !round.Comments[0].Danmaku || round.Comments[0].Like != "off" || round.Comments[1].Like != "queued" {
		t.Fatalf("unexpected automatic round: %+v %v", round, err)
	}
	if !c.canScanBiliComments(ctx, db, a.Scope, now) {
		t.Fatal("ordinary comment discovery must continue without a historical batch")
	}
	if err := changeBiliDanmaku(ctx, db, a.Scope, biliDanmakuBatch{}, "start", "2026-12", "test-batch", nil, now); err != nil {
		t.Fatal(err)
	}
	if c.canScanBiliComments(ctx, db, a.Scope, now) ||
		c.canScanBiliComments(ctx, db, a.Scope, now.Add(time.Minute)) ||
		!c.canScanBiliComments(ctx, db, a.Scope, now.Add(5*time.Minute)) {
		t.Fatal("comment discovery should be spaced while the historical batch is scanning")
	}
	job, err := readBiliDanmakuBatch(ctx, db, a.Scope)
	if err != nil || job.ID == "" || job.Until != now.Unix()+1 {
		t.Fatalf("could not persist month and date boundary: %+v %v", job, err)
	}
	job.Works = []string{work}
	c.recordBiliDanmakuScan(ctx, db, a.Scope, job, nil, events, false, nil)
	round, err = creatorledger.Due(ctx, db, a.Scope, settings, time.Now().Add(time.Minute))
	if err != nil || round == nil || !round.Manual || len(round.Comments) != 2 {
		t.Fatalf("unexpected historical round: %+v %v", round, err)
	}
	c.lane(a.App).nextWrite = time.Now().Add(time.Minute)
	if err := c.performBiliDanmaku(ctx, db, a, *round, round.Comments[0]); !errors.Is(err, errBiliDanmakuWriteScheduled) || writes != 0 {
		t.Fatalf("write pacing should yield the lane without submitting: %v writes=%d", err, writes)
	}
	c.lane(a.App).nextWrite = time.Time{}
	for _, event := range round.Comments {
		if err := c.performBiliDanmaku(ctx, db, a, *round, event); err != nil {
			t.Fatal(err)
		}
	}
	job, err = readBiliDanmakuBatch(ctx, db, a.Scope)
	if err != nil {
		t.Fatal(err)
	}
	history, e := bilicoord.Read(base, a.ID)
	if e != nil || history.Get(work, "dm:88:201").Like != "accepted" {
		t.Fatal(history, e)
	}
	status, err := biliDanmakuBatchStatus(ctx, db, a.Scope, job)
	if err != nil || writes != 1 || status["state"] != "completed" || status["liked"] != 1 || status["already"] != 1 {
		t.Fatalf("wrong receipts: %+v writes=%d %v", status, writes, err)
	}
}
