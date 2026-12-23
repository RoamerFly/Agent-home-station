package admin

import (
	"context"
	"encoding/json"
	"errors"
	"wechat-bot/internal/pluginhost"
	"wechat-bot/internal/pluginruntime"
	"wechat-bot/internal/webresearch"
)

func (s servicePluginPolicy) research(ctx context.Context, j pluginhost.Job, cap pluginhost.Capability, method string, raw json.RawMessage) (json.RawMessage, error) {
	var marker struct {
		Research bool `json:"research"`
	}
	var q webresearch.Request
	if method != "wechat/http_read" || s.observed == nil || strictServicePluginJSON(raw, &marker) != nil || !marker.Research || strictServicePluginJSON(j.Arguments, &q) != nil {
		return nil, errors.New("research_request_invalid")
	}
	key := agentID("research", j.ID, string(j.Arguments))
	if s.observed[key] {
		return nil, errors.New("research_already_executed")
	}
	s.observed[key] = true
	engine := webresearch.Engine{Read: s.read, Scope: agentID(j.Context.Account, j.Context.Thread, j.Context.Requester, j.Context.EvidenceEpoch, j.Context.Authorization, j.PackageDigest, j.ConfigRevision)}
	if q.SourceMessageID != "" {
		if q.Reference != "" || q.Mode != "images" && q.Mode != "products" {
			return nil, errors.New("invalid_reference")
		}
		msg, err := s.p.mediaServiceSource(ctx, q.SourceMessageID)
		reader, ok := s.p.manager.native.(incomingReader)
		if err != nil || !ok || msg.ThreadID != j.Context.Thread || msg.Type != 3 || !s.p.mediaServiceCapabilityAvailable(ctx, "media.observe") {
			return nil, errors.New("image_source_unavailable")
		}
		data, _, err := reader.IncomingMedia(withSourceActor(ctx, s.p, key, msg.ThreadID), msg.ID, 8<<20)
		if err != nil || len(data) == 0 {
			return nil, errors.New("image_source_unavailable")
		}
		engine.ReferenceBytes = data
	}
	result := engine.Run(ctx, q)
	if err := s.Check(ctx, j, cap); err != nil {
		return nil, err
	}
	data, err := json.Marshal(result)
	if err == nil {
		s.observed[agentID(key, string(data))] = true
	}
	return data, err
}
func (s servicePluginPolicy) validateResearch(j pluginhost.Job, raw json.RawMessage) (pluginruntime.VerifiedResult, error) {
	var result webresearch.Result
	if strictServicePluginJSON(raw, &result) != nil {
		return pluginruntime.VerifiedResult{}, errors.New("invalid research data")
	}
	data, err := json.Marshal(result)
	key := agentID("research", j.ID, string(j.Arguments))
	if err != nil || !s.observed[agentID(key, string(data))] {
		return pluginruntime.VerifiedResult{}, errors.New("research result not observed")
	}
	return pluginruntime.VerifiedResult{Failed: !result.OK, Result: data}, nil
}
