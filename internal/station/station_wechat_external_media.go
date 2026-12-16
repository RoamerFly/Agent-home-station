package station

import (
	"bytes"
	"context"
	"io"
	"slices"
	"strings"
	"time"

	wechatapp "wechat-bot/connected-apps/wechat/adapter"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/plugins"
)

// Message and attachment grants alone do not authorize reuse of output from
// a disabled external tool or a previous registration.
func (s *localProjectTools) currentExternalMedia(fish, registration string) bool {
	if s == nil || s.home == nil || s.home.identity == nil {
		return false
	}
	owner, err := s.home.identity.Read()
	if err != nil || owner.LocalOwner == nil || owner.FishID != fish {
		return false
	}
	host, err := s.forFish(fish)
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	installed, err := installedLocalProject(ctx, host, localProjectOperation{pkg: localExternalPackage})
	if err != nil || !slices.Contains(installed.Permissions, "network") {
		return false
	}
	raw, err := s.externalRegistration()
	return err == nil && externalDigest(raw) == registration
}

type externalMediaProof struct {
	fish, registration, tool, fingerprint string
	mime, digest                          string
	size                                  int64
	mcp                                   bool
}

// Read a bounded snapshot once so the uploader consumes exactly the bytes
// checked against both the recorded digest and current connection credentials.
func (s *localProjectTools) externalMediaSnapshot(ctx context.Context, file io.Reader, proof externalMediaProof) (io.Reader, error) {
	denied := wechatapp.ErrAttachmentDenied
	if proof.size <= 0 || proof.size > plugins.MaxExternalMediaBytes || ctx.Err() != nil {
		return nil, denied
	}
	data, err := io.ReadAll(io.LimitReader(file, proof.size+1))
	if err != nil || int64(len(data)) != proof.size || externalDigest(data) != proof.digest || ctx.Err() != nil {
		return nil, denied
	}
	raw, err := s.externalRegistration()
	if err != nil || externalDigest(raw) != proof.registration {
		return nil, denied
	}
	if proof.mcp {
		cfg, err := parseLocalExternalRegistration(raw)
		if err != nil {
			return nil, denied
		}
		servers, err := registeredStationMCPServers(cfg)
		if err != nil {
			return nil, denied
		}
		for _, server := range servers {
			tool, ok := strings.CutPrefix(proof.tool, server.ID+"__")
			if !ok || !plugins.ExternalMCPName.MatchString(tool) || len(server.Tools) > 0 && !slices.Contains(server.Tools, tool) {
				continue
			}
			if server.PluginID != "" {
				host, err := s.forFish(proof.fish)
				if err != nil {
					return nil, denied
				}
				if _, _, err := stationMCPPackage(ctx, host, server.PluginID); err != nil {
					return nil, denied
				}
			}
			if mcptools.CheckStoredMCPMedia(server, data, proof.mime) != nil {
				return nil, denied
			}
			return bytes.NewReader(data), nil
		}
		return nil, denied
	}
	bridge, err := externalBridgeRegistration(raw)
	if err != nil || bridge.CheckStoredResponse(proof.tool, data, proof.mime) != nil {
		return nil, denied
	}
	for _, tool := range append(bridge.Protocol().Tools, bridge.TaskTools()...) {
		if tool.Name == proof.tool && tool.MediaKind != "" && tool.Fingerprint == proof.fingerprint {
			return bytes.NewReader(data), nil
		}
	}
	return nil, denied
}
