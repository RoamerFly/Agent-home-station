package station

import (
	"context"
	"encoding/json"
	"time"

	wechatapp "wechat-bot/connected-apps/wechat/adapter"
	"wechat-bot/internal/companion"
)

// The station owns the installation, resource directory and owner consent.
// No WeChat identifiers or delivery state are needed by the public tool.
func (s *localProjectTools) publicAudioStamp(ctx context.Context, pkg string) (string, error) {
	if ctx.Err() != nil || s == nil || s.home == nil || s.grants == nil {
		return "", errAudioAccess
	}
	owner, err := s.home.identity.Read()
	if err != nil || owner.LocalOwner == nil || !owner.LocalOwner.HomeAccess {
		return "", errAudioAccess
	}
	grants, err := s.grants.load()
	if err != nil || !grants.Media {
		return "", errAudioAccess
	}
	host, err := s.forFish(owner.FishID)
	if err != nil {
		return "", errAudioAccess
	}
	installed, err := installedLocalProject(ctx, host, localProjectOperation{pkg: pkg})
	if err != nil {
		return "", errAudioAccess
	}
	config, err := host.store.Configuration(ctx, pkg)
	if err != nil {
		return "", errAudioAccess
	}
	var info any
	switch {
	case pkg == localAudioPackage:
		info, err = s.publicAudioPrepareBinding(ctx, owner.FishID)
	case pkg == localTTSPackage && s.tts != nil:
		info, err = s.tts.Info(ctx, owner.FishID)
	case pkg == localRVCPackage && s.rvc != nil:
		info, err = s.rvc.Info(ctx, owner.FishID)
	case pkg == localYuEPackage && s.yue != nil:
		var deployment localYuEDeployment
		deployment, err = s.yue.Info(ctx, owner.FishID)
		if deployment.Binding == "" {
			return "", errAudioAccess
		}
		info = deployment
	case pkg == localAudioCppPackage && s.audio != nil:
		info, err = s.audio.Info(ctx, owner.FishID)
	default:
		return "", errAudioAccess
	}
	if err != nil || ctx.Err() != nil {
		return "", errAudioAccess
	}
	return localCheckpointKey("public-audio-v1", owner.FishID, owner.LocalOwner.ID, owner.LocalOwner.Revision, grants.Revision,
		pkg, installed.Digest, installed.Revision, config.Revision, audioResources(info)), nil
}

type wechatAudioEvidence struct {
	name, stamp string
	source      *companion.SourceRef
	extra       func(context.Context) bool
}

// Discovery and execution use the same application grants. The receipt binds
// the applicable grant times as well as the station revision, so restoring an
// earlier permission cannot revive a result from a previous authorization.
func (t *stationAttachmentTools) wechatAudioStamp(ctx context.Context, in companion.Input, name string) string {
	if in.Channel != "wechat" || t.projectOwnerAllowed == nil || !t.projectOwnerAllowed(in) {
		return ""
	}
	var pkg string
	var read, reply bool
	switch name {
	case localYuEStartTool, localYuEJobTool:
		pkg, read, reply = localYuEPackage, true, true
	case localAudioToolName:
		pkg, read, reply = localAudioPackage, true, true
	case localTTSVoicesTool, localTTSStartTool:
		pkg, reply = localTTSPackage, true
	case localRVCVoicesTool, localRVCStartTool, localRVCJobTool:
		pkg, read, reply = localRVCPackage, true, name != localRVCVoicesTool
	case localAudioCppModelsTool, localAudioCppSynthesizeTool, localAudioCppTranscribeTool:
		pkg, read, reply = localAudioCppPackage, true, name == localAudioCppSynthesizeTool
	default:
		return ""
	}
	var a, b time.Time
	if read {
		if !t.scopeAllowed(in, t.grants) {
			return ""
		}
		a = t.grants[in.Thread]
	}
	if reply {
		if !t.replyAllowed(in) {
			return ""
		}
		b = t.replies[in.Thread]
	}
	station, err := t.projects.publicAudioStamp(ctx, pkg)
	if err != nil {
		return ""
	}
	return localCheckpointKey(station, in.Account, in.Thread, in.Sender, a, b)
}

func (t *stationAttachmentTools) currentAudioReceipt(in companion.Input, name, stamp string) bool {
	if stamp == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return stamp == t.wechatAudioStamp(ctx, in, name)
}

func (p wechatAudioEvidence) current(ctx context.Context, t *stationAttachmentTools) bool {
	if p.stamp == "" || p.stamp != t.wechatAudioStamp(ctx, t.trace, p.name) {
		return false
	}
	if p.source != nil {
		if t.store == nil {
			return false
		}
		current, ok := t.store.SourceForInput(t.trace)
		if !ok || *current != *p.source {
			return false
		}
	}
	return p.extra == nil || p.extra(ctx)
}

func (t *stationAttachmentTools) callWechatAudio(ctx context.Context, name string, raw json.RawMessage) (string, error) {
	p := wechatAudioEvidence{name: name, stamp: t.wechatAudioStamp(ctx, t.trace, name)}
	if p.stamp == "" {
		return "", wechatapp.ErrAttachmentDenied
	}
	if t.store != nil && t.trace.Source != nil {
		source, ok := t.store.SourceForInput(t.trace)
		if !ok {
			return "", wechatapp.ErrAttachmentDenied
		}
		p.source = source
	}
	var result string
	var err error
	switch name {
	case localYuEStartTool:
		result, err = t.callPublicYuEGenerate(ctx, raw, &p)
	case localYuEJobTool:
		result, err = t.callPublicYuEJob(ctx, raw, &p)
	case localAudioToolName:
		result, err = t.callPublicAudioPrepare(ctx, raw, &p)
	case localTTSVoicesTool:
		result, err = t.callPublicSpeechVoices(ctx, raw)
	case localTTSStartTool:
		result, err = t.callPublicSpeech(ctx, raw, p.stamp)
	case localRVCVoicesTool:
		result, err = t.callPublicRVCVoices(ctx, raw)
	case localRVCStartTool:
		result, err = t.callPublicRVCConvert(ctx, raw, &p)
	case localRVCJobTool:
		result, err = t.callPublicRVCJob(ctx, raw, &p)
	default:
		result, err = t.callPublicAudioCpp(ctx, name, raw, &p)
	}
	if err != nil {
		return "", err
	}
	if !p.current(ctx, t) {
		return "", wechatapp.ErrAttachmentDenied
	}
	t.audioUsed = append(t.audioUsed, p)
	return result, nil
}

// Re-resolve the original attachment before staging and before the final
// submission. The receipt also covers quoted files, not just the request.
func (t *stationAttachmentTools) audioOriginalCurrent(ctx context.Context, in companion.Input, j stationWechatExternalHTTPJob) bool {
	if j.Tool != localAudioToolName {
		return true
	}
	if j.AudioInput == "" || j.Fingerprint == "" || t.store == nil {
		return false
	}
	a, err := t.attachmentAccess(in, j.AudioInput, func() bool { return t.scopeAllowed(in, t.grants) })
	if err != nil {
		return false
	}
	epoch, err := t.store.RecallEpoch(ctx)
	if err != nil {
		return false
	}
	source, err := a.source(ctx, in.Thread, j.AudioInput)
	return err == nil && localCheckpointKey(source) == j.Fingerprint && a.confirmObservationSource(ctx, source, epoch) == nil
}
