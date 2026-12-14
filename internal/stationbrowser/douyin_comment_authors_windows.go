package stationbrowser

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
)

type dyAuthorEvidence struct {
	uid, sec, body, parent string
	liked, likeKnown       bool
}
type dyAuthors map[string]dyAuthorEvidence

func (a dyAuthors) add(rows []DouyinCommentRelation, root string) {
	for _, row := range rows {
		if (root == "" && row.ReplyID != "0") || (root != "" && row.ReplyID != root) {
			continue
		}
		parent := row.ReplyToReplyID
		if parent == "0" {
			parent = root
		}
		v := dyAuthorEvidence{uid: row.AuthorUID, sec: row.SecUID, body: strings.TrimSpace(row.Text), parent: parent, liked: row.Liked, likeKnown: row.LikeKnown}
		if prior, ok := a[row.CID]; ok && prior != v {
			v = dyAuthorEvidence{}
		}
		a[row.CID] = v
	}
}

func (a dyAuthors) apply(rows []DouyinComment, req DouyinCommentsRequest) {
	for i, row := range rows {
		v := a[row.ID]
		if v.uid == "" || v.sec == "" || v.sec != row.AuthorID || row.RootCommentID != req.RootCommentID || strings.TrimSpace(row.Text) != v.body {
			continue
		}
		rows[i].Ownership = "other"
		if creatorWorksDigest(v.uid) == req.CreatorAccount {
			rows[i].Ownership = "self"
		}
		rows[i].AlreadyLiked = v.liked
		rows[i].LikeKnown, rows[i].DirectParent = v.likeKnown, v.parent
	}
}

// Observe only comment lists fetched by this document during normal browsing.
// No additional HTTP requests. Missing evidence leaves the card readable but
// excludes it from bulk actions. Join the observer before returning the page.
func observeDouyinAuthors(ctx context.Context, s readerSession, sid, frame, loader string, req DouyinCommentsRequest, authorize func() error) func([]DouyinComment) {
	signal, done := make(chan struct{}), make(chan struct{})
	authors := dyAuthors{}
	go func() {
		defer close(done)
		stop := signal
		pending := map[string]pendingDouyinCommentResponse{}
		match := douyinCommentCaptureRequest{WorkID: req.VideoID, RootID: req.RootCommentID}
		main := douyinCommentCaptureRequest{WorkID: req.VideoID}
		// Drain events already received before the last DOM snapshot, without
		// waiting for further network activity or an idle page.
		remaining := -1
		events := s.Events()
		for remaining != 0 {
			var e cdpEvent
			var ok bool
			if remaining > 0 {
				remaining--
			}
			select {
			case <-ctx.Done():
				return
			case <-stop:
				remaining = len(events)
				stop = nil
				continue
			case e, ok = <-events:
			}
			if !ok {
				return
			}
			if e.SessionID != sid || frame == "" || loader == "" {
				continue
			}
			var p struct {
				RequestID, FrameID, LoaderID, Type string
				Request                            struct{ URL, Method string }
				Response                           struct {
					URL, MimeType     string
					Status            int
					FromServiceWorker bool
				}
				EncodedDataLength float64
			}
			if !strings.HasPrefix(e.Method, "Network.") || json.Unmarshal(e.Params, &p) != nil || p.RequestID == "" {
				continue
			}
			id := p.RequestID
			v, found := pending[id]
			switch e.Method {
			case "Network.requestWillBeSent":
				delete(pending, id)
				if p.FrameID == frame && p.LoaderID == loader && p.Request.Method == "GET" && (exactDouyinCommentListURL(p.Request.URL, match) || exactDouyinCommentListURL(p.Request.URL, main)) {
					pending[id] = pendingDouyinCommentResponse{url: p.Request.URL}
				}
			case "Network.responseReceived":
				r := p.Response
				if !found || p.FrameID != frame || p.LoaderID != loader || r.Status != 200 || r.FromServiceWorker || r.URL != v.url || (p.Type != "XHR" && p.Type != "Fetch") || !strings.HasPrefix(strings.ToLower(r.MimeType), "application/json") {
					delete(pending, id)
					continue
				}
				v.accepted = true
				pending[id] = v
			case "Network.loadingFailed":
				delete(pending, id)
			case "Network.loadingFinished":
				delete(pending, id)
				if !v.accepted || p.EncodedDataLength < 0 || p.EncodedDataLength > 512<<10 || authorize() != nil {
					continue
				}
				var out struct {
					Body          string
					Base64Encoded bool
				}
				if s.Call(ctx, sid, "Network.getResponseBody", map[string]any{"requestId": id}, &out) != nil || len(out.Body) > 700<<10 {
					continue
				}
				raw := []byte(out.Body)
				if out.Base64Encoded {
					var err error
					raw, err = base64.StdEncoding.DecodeString(out.Body)
					if err != nil {
						continue
					}
				}
				root := req.RootCommentID
				if exactDouyinCommentListURL(v.url, main) {
					root = ""
				}
				if rows, err := parseDouyinCommentRelations(raw, req.VideoID, root); err == nil {
					authors.add(rows, req.RootCommentID)
				}
			}
		}
	}()
	return func(rows []DouyinComment) { close(signal); <-done; authors.apply(rows, req) }
}
