package station

// This file is the ordinary-web publication boundary.  It owns the login
// profile and all staging paths; the application adapter sees only a verified
// artifact reader from apphost and never a user-controlled file name/path.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"

	douyinapp "wechat-bot/connected-apps/douyin/adapter"
	"wechat-bot/internal/apphost"
	"wechat-bot/internal/fishidentity"
	pub "wechat-bot/internal/workbench/douyinpublication"
)

// localDouyinWebPublication deliberately reads the same saved profile record
// as observation. It does not require read/playback permission: publishing is
// a distinct opt-in grant on the same owner-confirmed browser profile.
type localDouyinWebPublication struct {
	home         *localHomeService
	installation string
}

func (p *localDouyinWebPublication) access(ctx context.Context) (localDouyinWebAccess, error) {
	if p == nil || p.home == nil {
		return localDouyinWebAccess{}, apphost.ErrPublicationUnavailable
	}
	identity, err := p.home.identity.Read()
	if err != nil || identity.LocalOwner == nil || !fishidentity.ValidFishID(identity.FishID) {
		return localDouyinWebAccess{}, apphost.ErrPublicationDenied
	}
	// observation.state is intentionally also the one place that derives the
	// host-owned connection/account reference from current login metadata.
	access, err := (&localDouyinWebObservation{home: p.home, installation: p.installation}).state(ctx)
	if err != nil {
		return localDouyinWebAccess{}, err
	}
	if access.record.Paused {
		return localDouyinWebAccess{}, apphost.ErrPublicationDenied
	}
	return access, nil
}

func (p *localDouyinWebPublication) PublicationIdentity(target apphost.ConnectionRef) (string, error) {
	if p == nil || p.home == nil || p.home.douyinWeb == nil {
		return "", apphost.ErrPublicationIdentity
	}
	a, err := p.access(p.home.douyinWeb.ctx)
	if err != nil || a.record.Detached || a.record.ConfirmedAt == "" || target != (apphost.ConnectionRef{AppID: douyinapp.ID, InstallationID: p.installation, ConnectionID: a.connection.ID, AccountID: a.connection.AccountID}) {
		return "", apphost.ErrPublicationIdentity
	}
	owner, err := loadCreatorOwner(a)
	if err != nil || owner.Changed || !localDouyinPublicationHex(owner.Publication) {
		return "", apphost.ErrPublicationIdentity
	}
	return owner.Publication, nil
}

func (p *localDouyinWebPublication) PublicationGrant(ctx context.Context, target apphost.ConnectionRef) (apphost.PublicationGrant, error) {
	a, err := p.access(ctx)
	if err != nil {
		return apphost.PublicationGrant{Allowed: false}, err
	}
	ref := apphost.ConnectionRef{AppID: douyinapp.ID, InstallationID: p.installation, ConnectionID: a.connection.ID, AccountID: a.connection.AccountID}
	if target != ref || !a.record.PublishEnabled || a.record.Profile == "" || a.record.ConfirmedAt == "" || !p.profileAvailable(a.record) {
		return apphost.PublicationGrant{Allowed: false}, nil
	}
	// a.version hashes the durable login/grant record. Toggling publish or
	// re-login changes it, so old drafts cannot become new external effects.
	return apphost.PublicationGrant{Allowed: true, Version: a.version}, nil
}

type localDouyinPublicationCheckpoint = pub.Checkpoint

func (p *localDouyinWebPublication) engine() *pub.Engine {
	return &pub.Engine{Grant: p.PublicationGrant, Access: func(ctx context.Context) (pub.Access, error) {
		a, e := p.access(ctx)
		if e != nil {
			return pub.Access{}, e
		}
		web := p.home.douyinWeb
		return pub.Access{Target: apphost.ConnectionRef{AppID: douyinapp.ID, InstallationID: p.installation, ConnectionID: a.connection.ID, AccountID: a.connection.AccountID},
			Profile: a.profile, Browser: pub.Browser{Submit: web.submitWork, Query: web.queryWork, Find: web.findWork},
			Check: func(ctx context.Context, r apphost.PublicationReference) func() error {
				return p.queryAuthorization(ctx, a, r)
			},
			Stage: func(ctx context.Context, r apphost.PublicationRequest, c pub.Checkpoint) (string, error) {
				return p.stage(ctx, a, r, c)
			},
		}, nil
	}}
}

func (p *localDouyinWebPublication) ContinuePublication(ctx context.Context, req apphost.PublicationRequest) (apphost.PublicationReceipt, error) {
	if req.BeforePost != nil {
		// A verified account change can invalidate the owner binding without
		// changing the profile path. Check again before recording the attempt.
		key, err := p.PublicationIdentity(req.Reference.Target)
		if err != nil {
			return apphost.PublicationReceipt{}, err
		}
		before := req.BeforePost
		req.BeforePost = func() error {
			current, e := p.PublicationIdentity(req.Reference.Target)
			if e != nil || current != key {
				return apphost.ErrPublicationIdentity
			}
			return before()
		}
	}
	return p.engine().ContinuePublication(ctx, req)
}

func (p *localDouyinWebPublication) ReconcilePublication(ctx context.Context, reference apphost.PublicationReference, raw json.RawMessage, cancel bool) (apphost.PublicationReceipt, error) {
	return p.engine().ReconcilePublication(ctx, reference, raw, cancel)
}

func (p *localDouyinWebPublication) RecoverPublication(ctx context.Context, req apphost.PublicationRecoveryRequest) (apphost.PublicationReceipt, error) {
	return p.engine().RecoverPublication(ctx, req)
}

func (p *localDouyinWebPublication) PublicationCheckpointProgress(raw json.RawMessage) (*apphost.PublicationProgress, error) {
	return p.engine().PublicationCheckpointProgress(raw)
}

func (p *localDouyinWebPublication) queryAuthorization(ctx context.Context, access localDouyinWebAccess, reference apphost.PublicationReference) func() error {
	return func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		current, err := p.access(ctx)
		if err != nil {
			return apphost.ErrPublicationDenied
		}
		currentRef := apphost.ConnectionRef{AppID: douyinapp.ID, InstallationID: p.installation, ConnectionID: current.connection.ID, AccountID: current.connection.AccountID}
		if currentRef != reference.Target || current.profile != access.profile || !p.profileAvailable(current.record) {
			return apphost.ErrPublicationDenied
		}
		return nil
	}
}

func (p *localDouyinWebPublication) stage(ctx context.Context, access localDouyinWebAccess, req apphost.PublicationRequest, checkpoint localDouyinPublicationCheckpoint) (string, error) {
	if err := req.CheckActive(ctx); err != nil {
		return "", err
	}
	artifact := req.Draft.Artifacts[0]
	if checkpoint.MediaSHA256 != "" && (checkpoint.MediaSHA256 != artifact.SHA256 || checkpoint.Bytes != artifact.Bytes) {
		return "", apphost.ErrPublicationConflict
	}
	name := filepath.Base(artifact.Name)
	if name != artifact.Name || name == "." || name == "" || !localDouyinPublicationHex(req.Reference.TaskID) || !localDouyinPublicationHex(req.Reference.ManifestSHA256) {
		return "", apphost.ErrPublicationInvalidDraft
	}
	// Chromium's native file picker cannot reliably open Windows paths beyond
	// MAX_PATH, even though Go and FFmpeg can. Bind the same identity in a hash
	// instead of nesting three 64-character IDs into the upload path.
	key := sha256.Sum256([]byte(access.record.FishID + "\x00" + req.Reference.TaskID + "\x00" + req.Reference.ManifestSHA256))
	dir := filepath.Join(stationApplicationsDir(p.home.dataDir), "douyin", "publication-staging")
	path := filepath.Join(dir, hex.EncodeToString(key[:])+strings.ToLower(filepath.Ext(name)))
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", apphost.ErrPublicationUnavailable
	}
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Size() == artifact.Bytes {
		file, openErr := os.Open(path)
		if openErr == nil {
			hash := sha256.New()
			_, copyErr := io.Copy(hash, file)
			closeErr := file.Close()
			if copyErr == nil && closeErr == nil && hex.EncodeToString(hash.Sum(nil)) == artifact.SHA256 {
				return path, nil
			}
		}
	}
	if err := req.CheckActive(ctx); err != nil {
		return "", err
	}
	in, err := req.OpenArtifact(ctx, artifact)
	if err != nil {
		return "", apphost.ErrPublicationInvalidDraft
	}
	defer in.Close()
	temporary, err := os.CreateTemp(dir, ".stage-*")
	if err != nil {
		return "", apphost.ErrPublicationUnavailable
	}
	temporaryName := temporary.Name()
	defer os.Remove(temporaryName)
	if err := temporary.Chmod(0600); err != nil {
		temporary.Close()
		return "", apphost.ErrPublicationUnavailable
	}
	hash := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(temporary, hash), io.LimitReader(in, artifact.Bytes+1))
	closeErr := temporary.Close()
	if copyErr != nil || closeErr != nil || written != artifact.Bytes || hex.EncodeToString(hash.Sum(nil)) != artifact.SHA256 || req.CheckActive(ctx) != nil {
		return "", apphost.ErrPublicationInvalidDraft
	}
	if err := os.Rename(temporaryName, path); err != nil {
		return "", apphost.ErrPublicationUnavailable
	}
	return path, nil
}

func localDouyinPublicationVisibility(raw json.RawMessage) (string, error) {
	value, err := localDouyinPublicationOptions(raw)
	return value.Visibility, err
}

func localDouyinPublicationOptions(raw json.RawMessage) (pub.Options, error) {
	return pub.ParseOptions(raw)
}
func mustLocalDouyinJSON(value any) json.RawMessage { raw, _ := json.Marshal(value); return raw }
func localDouyinCreatorErrorCode(err error) string  { return pub.CreatorErrorCode(err) }

func localDouyinPublicationHex(value string) bool {
	if len(value) != 64 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func (p *localDouyinWebPublication) profileAvailable(record localDouyinWebRecord) bool {
	if p == nil || p.home == nil || p.home.douyinWeb == nil {
		return false
	}
	m := p.home.douyinWeb
	m.mu.Lock()
	defer m.mu.Unlock()
	view := m.view(record)
	return view.State == "saved" && !view.Active && view.AttemptID == "" && view.Available
}
