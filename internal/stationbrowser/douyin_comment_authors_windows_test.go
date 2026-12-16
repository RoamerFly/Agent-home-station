package stationbrowser

import (
	"encoding/json"
	"testing"
)

func TestDouyinCommentAuthorEvidence(t *testing.T) {
	const raw = `{"status_code":0,"comments":[{"cid":"400","reply_id":"0","reply_to_reply_id":"0","user":{"uid":"901","sec_uid":"self"},"text":"root","reply_comment":[{"cid":"401","reply_id":"400","reply_to_reply_id":"0","user":{"uid":"902","sec_uid":"other"},"text":"child","user_digged":1}]}]}`
	for _, mode := range []string{"self", "child", "wrong-root", "wrong-user", "wrong-text", "loader", "frame", "work", "cancel", "conflict"} {
		t.Run(mode, func(t *testing.T) {
			f := newCommentCaptureFixture(raw)
			req := DouyinCommentsRequest{VideoID: "200", CreatorAccount: creatorWorksDigest("901")}
			row := DouyinComment{ID: "400", AuthorID: "self", Text: "root"}
			frame, loader := "frame", "loader"
			switch mode {
			case "child", "wrong-root":
				req.RootCommentID = "400"
				row = DouyinComment{ID: "401", RootCommentID: "400", AuthorID: "other", Text: "child"}
				if mode == "wrong-root" {
					req.RootCommentID = "404"
					row.RootCommentID = "404"
				}
			case "wrong-user":
				row.AuthorID = "changed"
			case "wrong-text":
				row.Text = "changed"
			case "loader":
				loader = "other"
			case "frame":
				frame = "other"
			case "work":
				req.VideoID = "201"
			case "conflict":
				a := dyAuthors{}
				r := DouyinCommentRelation{CID: "400", AuthorUID: "901", SecUID: "self", Text: "root", ReplyID: "0"}
				a.add([]DouyinCommentRelation{r}, "")
				r.AuthorUID = "999"
				a.add([]DouyinCommentRelation{r}, "")
				rows := []DouyinComment{row}
				a.apply(rows, req)
				if rows[0].Ownership != "" {
					t.Fatal(rows)
				}
				return
			}
			url := "https://www.douyin.com/aweme/v1/web/comment/list/?aweme_id=200"
			for _, event := range []struct{ method, extra string }{
				{"requestWillBeSent", `"request":{"url":"` + url + `","method":"GET"}`},
				{"responseReceived", `"type":"Fetch","response":{"url":"` + url + `","status":200,"mimeType":"application/json"}`},
				{"loadingFinished", `"encodedDataLength":300`},
			} {
				f.events <- cdpEvent{"Network." + event.method, "session", json.RawMessage(`{"requestId":"one","frameId":"frame","loaderId":"loader",` + event.extra + `}`)}
			}
			rows := []DouyinComment{row}
			finish := observeDouyinAuthors(t.Context(), f, "session", frame, loader, req, func() error {
				if mode == "cancel" {
					return ErrDouyinCommentsUnavailable
				}
				return nil
			})
			finish(rows)
			want := map[string]string{"self": "self", "child": "other"}[mode]
			if rows[0].Ownership != want || rows[0].AlreadyLiked != (mode == "child") {
				t.Fatal(rows, f.bodyCalls)
			}
			if (mode == "work" || mode == "loader" || mode == "frame" || mode == "cancel") && f.bodyCalls != 0 {
				t.Fatal("unrelated response read")
			}
		})
	}
}

func TestDirectReplyAndMissingLikeFlag(t *testing.T) {
	for _, v := range []struct {
		flag, parent string
		known, liked bool
	}{{"", "0", false, false}, {`,"user_digged":0`, "200", true, false}, {`,"user_digged":true`, "200", true, true}} {
		raw := []byte(`{"status_code":0,"comments":[{"cid":"201","aweme_id":"300","reply_id":"100","reply_to_reply_id":"` + v.parent + `","text":"hello","user":{"uid":"42","sec_uid":"author"}` + v.flag + `}]}`)
		rows, err := parseDouyinCommentRelations(raw, "300", "100")
		if err != nil || len(rows) != 1 {
			t.Fatal(err, rows)
		}
		a := dyAuthors{}
		a.add(rows, "100")
		out := []DouyinComment{{ID: "201", AuthorID: "author", RootCommentID: "100", Text: "hello"}}
		a.apply(out, DouyinCommentsRequest{CreatorAccount: creatorWorksDigest("42"), RootCommentID: "100"})
		parent := v.parent
		if parent == "0" {
			parent = "100"
		}
		if out[0].Ownership != "self" || out[0].DirectParent != parent || out[0].AlreadyLiked != v.liked || out[0].LikeKnown != v.known {
			t.Fatal(out)
		}
	}
}
