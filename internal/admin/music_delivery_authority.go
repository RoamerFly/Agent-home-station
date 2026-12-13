package admin

import (
	"context"
	"strings"

	"wechat-bot/internal/bot"
	"wechat-bot/internal/companion"
)

// Private upload evidence survives a worker restart, even when Remember is
// off. Do not put the recipe, the conversation or the actor in the upload.
type songUpload struct {
	Origin  songOrigin `json:"origin"`
	AssetID string     `json:"asset_id,omitempty"`
	Request string     `json:"request,omitempty"`
}

func songRequest(in companion.Input) string {
	return agentID("song-upload-v1", in.Channel, in.Account, in.Thread, in.Sender, in.TaskID, in.TraceID)
}

func (p *permittedTools) bindSongUpload(original *assetOriginal) *songUpload {
	proof := &songUpload{Origin: *original.Song}
	if p.manager.Config().Companion.Permissions.Remember {
		proof.AssetID = recordingID(assetScope(p.trace), namedSpeechSHA(original.Data), original.Song, original.Music)
	} else {
		proof.Request = songRequest(p.trace)
	}
	return proof
}

func (a mediaAsset) songUpload() *songUpload {
	if a.Song == nil {
		return nil
	}
	return &songUpload{Origin: *a.Song, AssetID: a.ID}
}

func (a mediaAsset) hasUpload(id string) bool {
	if id == "" {
		return false
	}
	for _, source := range a.Sources {
		if source == id {
			return true
		}
	}
	for _, format := range a.Formats {
		if contains(format.Sources, id) {
			return true
		}
	}
	return false
}

func (m *Manager) uploadByID(id string) stagedUpload {
	m.tools.mu.Lock()
	defer m.tools.mu.Unlock()
	return m.tools.data.Uploads[id]
}

// With no upload binding (pre-upgrade queue), accept a generated-song
// source only if the catalogue itself proves that exact upload and origin.
func (p *permittedTools) songSourceAllowed(ctx context.Context, sourceID string, media companion.GeneratedMedia, verify bool) bool {
	m := p.manager
	upload := m.uploadByID(sourceID)
	proof := upload.Song
	if media.RequiresSourceProof && proof == nil {
		return false
	}
	if proof == nil && !strings.HasPrefix(media.AssetID, songAssetPrefix) && media.Kind != "voice" && media.Kind != "file" {
		return true
	}
	if proof != nil {
		if upload.Account != p.trace.Account || upload.Kind != media.Kind || proof.AssetID != media.AssetID {
			return false
		}
		if proof.AssetID == "" {
			return proof.Request != "" && proof.Request == songRequest(p.trace) && p.musicKindPermitted(media.Kind) &&
				p.validateSelectedMediaVoice(media) == nil && p.songJobAccessible(ctx, &proof.Origin, nil, verify)
		}
	}
	m.assetMu.Lock()
	items, err := m.loadAssetIndex()
	m.assetMu.Unlock()
	if err != nil {
		return false
	}
	for _, a := range items {
		if !a.generatedSong() {
			continue
		}
		if a.ID != media.AssetID {
			if proof == nil && a.hasUpload(sourceID) {
				return false
			}
			continue
		}
		if proof != nil {
			if a.Song == nil || *a.Song != proof.Origin {
				return false
			}
		} else if !a.hasUpload(sourceID) || upload.ID != "" && (upload.Account != p.trace.Account || upload.Kind != media.Kind) {
			return false
		}
		if !p.musicKindPermitted(media.Kind) || p.validateSelectedMediaVoice(media) != nil || !p.songAccessible(ctx, a, items, verify) {
			return false
		}
		if verify {
			if _, err := m.cachedAssetData(a); err != nil {
				return false
			}
		}
		return ctx.Err() == nil
	}
	return proof == nil && !strings.HasPrefix(media.AssetID, songAssetPrefix)
}

// The destination of a cross-conversation batch is not the scope in which
// its owner was allowed to read the song. Reopen the canonical batch first.
func (m *Manager) authorizeMediaAttempt(ctx context.Context, seed bot.MediaSeed) bool {
	if ctx.Err() != nil || m.checkWechatSubmission(ctx) != nil {
		return false
	}
	in := seed.Input
	if seed.Requester != "" {
		if !m.crossSeedAllowed(seed) {
			return false
		}
		in.Thread = seed.SourceThread
		if in.Thread == "" {
			in.Thread = seed.OriginThread
		}
		in.Sender = seed.Requester
		in.TaskID = ""
		in.IsGroup = strings.HasSuffix(in.Thread, "@chatroom")
	}
	p := &permittedTools{manager: m, trace: in}
	return p.songSourceAllowed(ctx, seed.SourceID, seed.Media, true) && m.checkWechatSubmission(ctx) == nil
}
