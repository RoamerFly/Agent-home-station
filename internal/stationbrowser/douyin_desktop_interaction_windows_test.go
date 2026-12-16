package stationbrowser

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
)

func TestLocalDouyinDesktopDirectionAndCreator(t *testing.T) {
	if !Available() {
		t.Skip("Microsoft Edge unavailable")
	}
	const account = `<script type="application/json" id="RENDER_DATA">{"app":{"odin":{"user_is_auth":1,"user_id":"234"}}}</script>`
	card := strings.NewReplacer(`aria-pressed="false"`, `aria-pressed="true"`, "digg_type=1", "digg_type=0", "'aria-pressed','true'", "'aria-pressed','false'").Replace(commentLikeCard)
	var clicks atomic.Int32
	s := commentLikeFixture(t, account+card, &clicks)
	defer s.Close()
	req := commentLikeRequest()
	req.Unlike = true
	req.Note = true
	req.CreatorAccount = creatorWorksDigest("123")
	guard := func() error { return nil }
	run := func() (DouyinCommentLikeResult, error) {
		return runDouyinCommentLike(t.Context(), t.TempDir()+"\\profile", s.URL+"/note/123", req, guard, true)
	}
	if got, _ := run(); got.Code != "creator_changed" || clicks.Load() != 0 {
		t.Fatal(got)
	}
	req.CreatorAccount = creatorWorksDigest("234")
	if got, err := run(); err != nil || got.Code != "applied" || clicks.Load() != 1 {
		t.Fatal(got, err)
	}
	const html = `<article data-e2e="comment-item"><div id="tooltip_999"></div><div class="replyContainer">` + commentLikeCard + `</div></article>
 <textarea data-e2e="comment-reply-editor" data-reply-to="456"></textarea>
 <button data-e2e="comment-reply-submit" data-reply-to="456" onclick="let reply=document.createElement('div');reply.dataset.replyId='778';reply.dataset.parentCommentId='456';reply.dataset.authorSelf='true';reply.textContent=document.querySelector('textarea').value;document.body.append(reply)">发</button>`
	page := commentLikeFixture(t, account+html, &clicks)
	defer page.Close()
	calls := 0
	reply := DouyinInteractionRequest{VideoID: "123", Note: true, Kind: DouyinInteractionReplyComment, CommentID: "456", RootCommentID: "998", CreatorAccount: req.CreatorAccount, ExpectedAuthorID: req.ExpectedAuthorID, ExpectedCommentSHA256: sha256Text("评论正文"), Text: "人工草稿", BeforeSubmit: func(context.Context) error { calls++; return nil }}
	post := func() (DouyinInteractionResult, error) {
		return runDouyinInteraction(t.Context(), t.TempDir()+"\\profile", page.URL+"/note/123", reply, guard, true)
	}
	if got, _ := post(); got.State == DouyinInteractionApplied || calls != 0 {
		t.Fatal(got)
	}
	reply.RootCommentID = "999"
	if got, err := post(); err != nil || got.State != DouyinInteractionApplied || got.RemoteID != "778" || calls != 1 {
		t.Fatal(got, err)
	}
}
