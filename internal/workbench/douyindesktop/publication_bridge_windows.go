package douyindesktop

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
	adapter "wechat-bot/connected-apps/douyin/adapter"
	"wechat-bot/internal/apphost"
	sb "wechat-bot/internal/stationbrowser"
	pub "wechat-bot/internal/workbench/douyinpublication"
	"wechat-bot/internal/workspacefs"
)

func nativePublicationBrowser() pub.Browser {
	return pub.Browser{Submit: sb.ContinueDouyinPublication, Query: sb.QueryDouyinPublication, Find: sb.FindDouyinPublication}
}

// Expose only the creator profile. No developer API, AI or comment credentials
// participate in resolving an owner-approved video submission.
type creatorApp struct {
	*adapter.WebApp
	target apphost.ConnectionRef
}

func (c creatorApp) Connections(ctx context.Context) ([]apphost.Connection, error) {
	return []apphost.Connection{{ID: c.target.ConnectionID, AccountID: c.target.AccountID, Primary: true, Configuration: "configured"}}, ctx.Err()
}
func (c creatorApp) PublicationIdentity(target apphost.ConnectionRef) (string, error) {
	if target != c.target {
		return "", apphost.ErrPublicationDenied
	}
	return target.AccountID, nil
}

type creatorBridge struct {
	*pub.Engine
	service  *publicationService
	login    publicationSession
	target   apphost.ConnectionRef
	verified bool
	cleanup  func()
}

func (s *publicationService) creator(a publicationSession) (apphost.Registration, *creatorBridge) {
	b := &creatorBridge{service: s, login: a}
	b.Engine = &pub.Engine{Access: b.access, Grant: b.PublicationGrant}
	web := adapter.NewWebOnly(nil).WithWebPublication(b)
	reg := web.Registration()
	b.target = apphost.ConnectionRef{AppID: reg.ID, InstallationID: reg.InstallationID, ConnectionID: adapter.WebReadConnectionID, AccountID: fmt.Sprintf("%x", sha256.Sum256([]byte(a.owner)))}
	reg.Provider = creatorApp{web, b.target}
	return reg, b
}
func (b *creatorBridge) close() {
	if b.cleanup != nil {
		b.cleanup()
	}
}
func (b *creatorBridge) current(ctx context.Context) error {
	a, e := b.service.session(b.login.revision)
	if e != nil || a != b.login {
		return apphost.ErrPublicationDenied
	}
	return ctx.Err()
}
func (b *creatorBridge) PublicationGrant(ctx context.Context, ref apphost.ConnectionRef) (apphost.PublicationGrant, error) {
	if ref != b.target || !b.login.allowed || b.current(ctx) != nil {
		return apphost.PublicationGrant{}, apphost.ErrPublicationDenied
	}
	return apphost.PublicationGrant{Allowed: true, Version: fmt.Sprintf("%x", sha256.Sum256([]byte(b.login.revision)))}, nil
}
func (b *creatorBridge) proof(review apphost.PublicationReview) string {
	binding, _ := json.Marshal([]any{b.login.revision, review.Task.JobID, review.Revision, review.Task.ManifestSHA256, b.target, review.Prior})
	mac := hmac.New(sha256.New, b.service.secret)
	mac.Write(binding)
	return fmt.Sprintf("%x", mac.Sum(nil))
}

// Profile ownership is pinned for the whole browser operation. Check the
// live creator page on that profile even for read-only receipt lookups.
func (b *creatorBridge) access(ctx context.Context) (pub.Access, error) {
	l := b.service.library
	guard := func() error { return b.current(ctx) }
	if err := guard(); err != nil {
		return pub.Access{}, err
	}
	if !b.verified {
		page, e := l.web.works(ctx, b.login.profile, sb.DouyinCreatorWorksRequest{}, guard)
		if e != nil || page.Account != b.login.owner || page.PageKey == "" || guard() != nil {
			return pub.Access{}, apphost.ErrPublicationDenied
		}
		b.verified = true
	}
	return pub.Access{Browser: l.publication, Target: b.target, Profile: b.login.profile, Stage: b.stage,
		Check: func(ctx context.Context, r apphost.PublicationReference) func() error {
			return func() error {
				if r.Target != b.target {
					return apphost.ErrPublicationDenied
				}
				return b.current(ctx)
			}
		}}, nil
}

// Use a short private random path for Chromium. Hold a read-only Windows
// handle that excludes writes and deletion from verification through upload.
func (b *creatorBridge) stage(ctx context.Context, r apphost.PublicationRequest, cp pub.Checkpoint) (string, error) {
	m := r.Draft.Artifacts[0]
	if cp.MediaSHA256 != m.SHA256 || cp.Bytes != m.Bytes {
		return "", apphost.ErrPublicationConflict
	}
	src, e := r.OpenArtifact(ctx, m)
	if e != nil {
		return "", e
	}
	defer src.Close()
	dir := filepath.Join(b.service.library.dir, "Staging")
	root, e := workspacefs.EnsurePath(dir)
	if e != nil {
		return "", errStorage
	}
	name := rand.Text() + strings.ToLower(filepath.Ext(m.Name))
	path := filepath.Join(dir, name)
	f, e := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		root.Close()
		return "", errStorage
	}
	b.cleanup = func() { root.Remove(name); root.Close() }
	n, e := io.Copy(f, io.LimitReader(src, m.Bytes+1))
	if f.Close() != nil || e != nil || n != m.Bytes || ctx.Err() != nil {
		return "", errStorage
	}
	ptr, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return "", errStorage
	}
	handle, e := windows.CreateFile(ptr, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if e != nil {
		return "", errStorage
	}
	pinned := os.NewFile(uintptr(handle), path)
	remove := b.cleanup
	b.cleanup = func() { pinned.Close(); remove() }
	stat, e := pinned.Stat()
	if e != nil || !stat.Mode().IsRegular() || stat.Size() != m.Bytes {
		return "", errStorage
	}
	h := sha256.New()
	if _, e = io.Copy(h, pinned); e != nil || fmt.Sprintf("%x", h.Sum(nil)) != m.SHA256 {
		return "", errStorage
	}
	return path, r.CheckActive(ctx)
}
