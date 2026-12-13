package station

import (
	"context"
	"encoding/json"
	"errors"

	"wechat-bot/internal/companion"
	"wechat-bot/internal/pluginhost"
)

var errAudioAccess = errors.New("本机音频工具授权、来源或登记资源已变化")

// The durable plugin owner is shared. The producing conversation is not.
func (g localWorkspaceGrant) ownsProjectSource(source *companion.SourceRef) bool {
	if source == nil {
		return g.AppID == ""
	}
	thread := g.OwnerID
	if g.AppID != "" {
		thread = companion.LocalCreatorThread(g.OwnerID, g.AppID)
	}
	return thread != "" && source.Thread == thread
}

// Cancellation is a narrow control operation. A new turn may stop its own
// work even when the owner has withdrawn permission to read or generate media.
func audioCancellation(name string, raw json.RawMessage) bool {
	if name != localTTSJobTool && name != localRVCJobTool && name != localYuEJobTool {
		return false
	}
	var in struct {
		ID     string `json:"job_id"`
		Action string `json:"action"`
	}
	return strictLocalMemoryDecode(raw, &in) == nil && in.Action == "cancel" && validLocalRVCHex(in.ID, 64)
}

func (t *localToolSet) audioControlAllowed(ctx context.Context, g localWorkspaceGrant) bool {
	return t.run != nil && t.run.Tracked && t.currentDirectoryCaller(ctx) && g.Revision == t.homeRevision && t.access.current(g)
}

func (t *localToolSet) audioAllowed(ctx context.Context, name string, g localWorkspaceGrant) bool {
	if !t.grants.Media || t.run == nil || !t.run.Tracked || t.access == nil || t.publications == nil ||
		t.creatorApp != g.AppID || t.homeRevision != g.Revision || !t.access.current(g) {
		return false
	}
	if !t.publicUseOnly {
		return t.currentDirectoryCaller(ctx)
	}
	return name == localTTSVoicesTool && g.AppID == "" && t.threadID == g.OwnerID &&
		ctx.Err() == nil && t.run.CheckSource(ctx) == nil && t.grants.equal(t.publications.grants.View())
}

// Keep only a fingerprint of the directory actually read. Busy and running
// are transient service state and do not change a model or voice selection.
type localAudioProof struct {
	grant                              localWorkspaceGrant
	name, pkg, installation, resources string
	input                              *localProjectArtifactInput
	yue                                *localYuEJobInput
}

func audioResources(info any) string {
	switch d := info.(type) {
	case string:
		return d
	case localRVCDeployment:
		return localCheckpointKey(d.Binding, d.Profiles)
	case localYuEDeployment:
		d.Busy, d.Running = false, false
		return localCheckpointKey(d)
	case localAudioCppDeployment:
		d.Busy, d.Running = false, false
		return localCheckpointKey(d)
	case localTTSDeployment:
		return localCheckpointKey(d)
	}
	return ""
}

func audioProof(g localWorkspaceGrant, name string, p pluginhost.InstalledPackage, info any) localAudioProof {
	return localAudioProof{grant: g, name: name, pkg: p.Package.ID, installation: localCheckpointKey(p.Digest, p.Revision), resources: audioResources(info)}
}

func (p localAudioProof) current(ctx context.Context, t *localToolSet) bool {
	s := t.projectTools
	if s == nil || !t.audioAllowed(ctx, p.name, p.grant) {
		return false
	}
	host, err := s.forFish(p.grant.FishID)
	if err != nil {
		return false
	}
	installed, err := installedLocalProject(ctx, host, localProjectOperation{pkg: p.pkg})
	if err != nil || localCheckpointKey(installed.Digest, installed.Revision) != p.installation {
		return false
	}
	if p.input != nil && p.input.check(ctx) != nil {
		return false
	}
	// Historical speech status and cancellation need no live runner.
	if p.resources == "" {
		return p.name == localTTSJobTool
	}
	var info any
	switch {
	case p.pkg == localAudioPackage:
		info, err = s.publicAudioPrepareBinding(ctx, p.grant.FishID)
	case p.pkg == localTTSPackage && s.tts != nil:
		info, err = s.tts.Info(ctx, p.grant.FishID)
	case p.pkg == localRVCPackage && s.rvc != nil:
		info, err = s.rvc.Info(ctx, p.grant.FishID)
	case p.pkg == localYuEPackage && s.yue != nil:
		if p.yue == nil || (localYuEInvocation{tool: t, grant: p.grant}).checkOriginal(ctx, *p.yue) != nil {
			return false
		}
		info, err = s.yue.Info(ctx, p.grant.FishID)
	case p.pkg == localAudioCppPackage && s.audio != nil:
		info, err = s.audio.Info(ctx, p.grant.FishID)
	default:
		return false
	}
	return err == nil && audioResources(info) == p.resources
}

func (t *localToolSet) audioResult(ctx context.Context, p localAudioProof, result string, err error) (string, error) {
	if err != nil {
		return "", err
	}
	// Remember returned artifacts too. Parent provenance must remain valid
	// until generation finishes, including for a recovered receipt.
	if p.input == nil {
		var out struct {
			ID string `json:"artifact_id"`
		}
		if json.Unmarshal([]byte(result), &out) == nil && out.ID != "" {
			store := t.access.home.artifacts
			a, err := store.readRecord(out.ID)
			if err != nil {
				return "", errAudioAccess
			}
			p.input = &localProjectArtifactInput{store: store, artifact: a, access: t.access, grant: p.grant}
		}
	}
	if !p.current(ctx, t) {
		return "", errAudioAccess
	}
	for _, prior := range t.audioEvidence {
		if prior == p {
			return result, nil
		}
	}
	t.audioEvidence = append(t.audioEvidence, p)
	return result, nil
}
