package douyindesktop

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	sb "wechat-bot/internal/stationbrowser"
)

// Test-only browser boundary. All data and failures are synthetic.
type testWindow struct{ owner string }

func (w testWindow) Active() bool                { return true }
func (w testWindow) Close(context.Context) error { return nil }
func (w testWindow) VerifyCreatorWorks(context.Context) (sb.DouyinCreatorWorksPage, error) {
	return fixturePage(w.owner, 0), nil
}

func fixturePage(owner string, page int) sb.DouyinCreatorWorksPage {
	x := sb.DouyinCreatorWork{ID: "7181234567890123456", Title: "海边日记 · " + owner, Caption: "傍晚的海边", Video: true, CreatedAt: "2026-12-01T08:00:00Z", Visibility: "公开", ReviewStatus: "not_reviewing", CoverURLs: []string{"synthetic-private-url"}}
	if len(owner) == 64 {
		x.Title = "海边日记 · 通知核对"
	}
	y := x
	y.Visibility = "私密"
	y.Title = "不可见"
	y.ID = "7191234567890123456"
	if page == 0 {
		return sb.DouyinCreatorWorksPage{Account: owner, PageKey: "first", PageIDs: []string{x.ID, y.ID}, Works: []sb.DouyinCreatorWork{x, y}, HasMore: true, CoverageKnown: true}
	}
	x.Video = false
	x.Images = []string{"synthetic-private-image", "synthetic-private-still"}
	x.Title = "山间图文"
	x.ID = "7201234567890123456"
	return sb.DouyinCreatorWorksPage{Account: owner, PageKey: "second", PageIDs: []string{x.ID}, Works: []sb.DouyinCreatorWork{x}, CoverageKnown: true}
}
func fixtureBrowser() browser {
	note := func(path string) string {
		folder := filepath.Dir(filepath.Dir(path))
		f, e := os.OpenFile(filepath.Join(folder, "browser.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if e != nil {
			panic(e)
		}
		defer f.Close()
		_, _ = f.WriteString(filepath.Base(path) + "\n")
		mode, _ := os.ReadFile(filepath.Join(folder, "scenario"))
		return string(mode)
	}
	created := func(path string) int64 {
		if info, err := os.Stat(filepath.Join(filepath.Dir(filepath.Dir(path)), "new-notices")); err == nil {
			return info.ModTime().Unix()
		}
		return 0
	}
	owner := func(path string) string {
		if note(path) == "relations" {
			return fmt.Sprintf("%x", sha256.Sum256([]byte("901")))
		}
		if note(path) == "second" {
			return "合成乙"
		}
		return "合成甲"
	}
	read := func(path, typ string) (sb.DouyinWebMedia, error) {
		data, e := os.ReadFile(path)
		return sb.DouyinWebMedia{Data: data, ContentType: typ}, e
	}
	return browser{
		relation: func(ctx context.Context, path string, q sb.DouyinCommentRelationRequest, guard func() error) (sb.DouyinCommentRelation, error) {
			row := sb.DouyinCommentRelation{CreatedAt: created(path), SecUID: "author_1", CID: q.TargetID, WorkID: q.WorkID, AuthorUID: "902", ReplyID: "0", ReplyToReplyID: "0", AuthorName: "旅人", Text: "日落是在几点？"}
			switch q.TargetID {
			case "400":
			case "500":
				row.AuthorUID, row.ReplyID, row.Text = "901", "400", "傍晚六点左右"
			case "600":
				row.ReplyID, row.ReplyToReplyID, row.Text = "400", "500", "谢谢你的回复！"
			default:
				return sb.DouyinCommentRelation{}, sb.ErrDouyinCommentTargetPending
			}
			return row, guard()
		},
		like: func(ctx context.Context, path string, q sb.DouyinCommentLikeRequest, guard func() error) (sb.DouyinCommentLikeResult, error) {
			var result sb.DouyinCommentLikeResult
			if q.CreatorAccount != owner(path) || q.ExpectedAuthorID != "author_1" || guard() != nil || q.ExpectedText == "" {
				return result, errTarget
			}
			if q.Submitted {
				result.Code = "receipt_not_found"
				return result, sb.ErrDouyinInteractionUnknown
			}
			if err := q.BeforeSubmit(ctx); err != nil {
				return result, err
			}
			if note(path) == "lost" {
				return result, sb.ErrDouyinInteractionUnknown
			}
			result.State, result.Code, result.Submitted = sb.DouyinInteractionApplied, "applied", true
			return result, nil
		},
		reply: func(ctx context.Context, path string, q sb.DouyinInteractionRequest, guard func() error) (sb.DouyinInteractionResult, error) {
			var result sb.DouyinInteractionResult
			if q.CreatorAccount != owner(path) || q.ExpectedAuthorID != "author_1" || guard() != nil || q.ExpectedCommentSHA256 == "" || q.Text == "" {
				return result, errTarget
			}
			if err := q.BeforeSubmit(ctx); err != nil {
				return result, err
			}
			if note(path) == "lost" {
				return result, sb.ErrDouyinInteractionUnknown
			}
			result.State, result.Code, result.RemoteID, result.Submitted = sb.DouyinInteractionApplied, "applied", "877000001", true
			if q.RootCommentID == "" {
				result.RemoteID = "9" + q.CommentID
			}
			return result, nil
		},
		identity: func(_ context.Context, path string, guard func() error) (string, string, error) {
			who := owner(path)
			return "notice-" + who, who, guard()
		},
		notices: func(_ context.Context, path string, q sb.DouyinNoticeRequest, guard func() error) (sb.DouyinNoticePage, error) {
			who := owner(path)
			if guard() != nil || !q.AllowMarkRead || q.Account != "notice-"+who || note(path) == "offline" {
				return sb.DouyinNoticePage{}, sb.ErrDouyinNoticeUnavailable
			}
			page := sb.DouyinNoticePage{Account: q.Account, CreatorAccount: who, PagesRead: 1, RenderedText: "synthetic-private-text"}
			if who == "合成乙" {
				return page, nil
			}
			first := sb.DouyinNotice{ID: "880001", WorkID: "7181234567890123456", Type: 2, CreatedAt: 1796083500}
			if note(path) == "relations" {
				if ts := created(path); ts > 0 {
					first.CreatedAt = ts
				}
				for i, target := range []string{"400", "600", "700", "800"} {
					entry := first
					entry.Type, entry.ID = 31, fmt.Sprint(880001+i)
					entry.Candidates = []sb.DouyinNoticeCandidate{{Path: "comment.comment.cid", ID: target}}
					if target == "600" {
						entry.Candidates = append(entry.Candidates, sb.DouyinNoticeCandidate{Path: "comment.parent_id", ID: "400"})
						page.Details = append(page.Details, sb.DouyinNoticeDetail{NoticeID: entry.ID, WorkID: entry.WorkID, NoticeType: 31, CandidateFieldsValid: true, Candidates: entry.Candidates})
					}
					if target == "800" {
						page.Details = append(page.Details, sb.DouyinNoticeDetail{NoticeID: entry.ID, WorkID: entry.WorkID, NoticeType: 31, CandidateFieldsValid: true, Candidates: []sb.DouyinNoticeCandidate{{Path: "comment.comment.cid", ID: "900"}}})
					}
					page.Items = append(page.Items, entry)
				}
				return page, nil
			}
			checkpoint := sb.DouyinNoticeCheckpoint{Pages: 1, Digest: [32]byte{41}}
			switch q.After {
			case sb.DouyinNoticeCheckpoint{}:
				second := first
				second.ID = "880002"
				second.CreatedAt += 60
				page.Items = []sb.DouyinNotice{first, second}
				page.HasMore = true
				page.Next = checkpoint
				if q.Pages > 1 {
					page.Progress = "next_unavailable"
				}
			case checkpoint:
				page.Items = []sb.DouyinNotice{first, {ID: "880003", Type: 1, CreatedAt: 1795997100}}
			default:
				return page, sb.ErrDouyinNoticeCursorChanged
			}
			return page, nil
		},
		mediaBrowser: mediaBrowser{
			images: func(ctx context.Context, src []string, check func() error) ([]sb.DouyinWebMedia, error) {
				if len(src) != 1 || check() != nil {
					return nil, errPage
				}
				m, e := read("fixture-cover.png", "image/png")
				return []sb.DouyinWebMedia{m}, e
			},
			video: func(ctx context.Context, path, id string, check func() error) (sb.DouyinWebMedia, error) {
				if check() != nil || id != "7181234567890123456" {
					return sb.DouyinWebMedia{}, errPage
				}
				return read("fixture-video.mp4", "video/mp4")
			},
			live: func(ctx context.Context, path, id string, n int, check func() error) ([]string, error) {
				if check() != nil || n != 2 || id != "7201234567890123456" {
					return nil, errPage
				}
				return []string{"", "synthetic-private-live"}, nil
			},
			motion: func(ctx context.Context, src string, check func() error) (sb.DouyinWebMedia, error) {
				if src != "synthetic-private-live" || check() != nil {
					return sb.DouyinWebMedia{}, errPage
				}
				return read("fixture-motion.mp4", "video/mp4")
			},
		},
		open: func(_ context.Context, path string, _ bool) (window, error) { return testWindow{owner(path)}, nil },
		works: func(ctx context.Context, path string, q sb.DouyinCreatorWorksRequest, guard func() error) (sb.DouyinCreatorWorksPage, error) {
			who := owner(path)
			if note(path) == "offline" || guard() != nil {
				return sb.DouyinCreatorWorksPage{}, errors.New("offline")
			}
			if q.Page > 0 && (q.PreviousAccount != who || q.PreviousPageKey != "first" || q.Page != 1) {
				return sb.DouyinCreatorWorksPage{}, sb.ErrCreatorWorksChanged
			}
			return fixturePage(who, q.Page), nil
		},
		comments: func(ctx context.Context, path string, q sb.DouyinCommentsRequest, guard func() error) (sb.DouyinCommentPage, error) {
			if note(path) == "verify" {
				return sb.DouyinCommentPage{}, sb.ErrDouyinWebLoginRequired
			}
			r := sb.DouyinComment{Ownership: "other", ID: "8000012345678901234", Author: "夏天", AuthorID: "author_1", Text: "这里是哪里？", HasReplies: true, CreatedAt: "2026-12-02T11:00:00Z"}
			switch {
			case q.RootCommentID == r.ID:
				r.ID, r.RootCommentID, r.Text, r.Author, r.HasReplies = "8111111111111111111", r.ID, "这是楼中楼内容", "旅人", false
			case q.Cursor == r.ID:
				if note(path) == "self" {
					r.Ownership = "self"
				}
				r.ID, r.Text, r.HasReplies = "8222222222222222222", "第二页主评论", false
			case q.Note:
				r.Text = "图文评论"
			default:
				return sb.DouyinCommentPage{Comments: []sb.DouyinComment{r}, NextCursor: r.ID}, guard()
			}
			return sb.DouyinCommentPage{Comments: []sb.DouyinComment{r}, Complete: true}, guard()
		},
	}
}
