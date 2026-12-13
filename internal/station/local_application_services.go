package station

import (
	"context"
	"errors"
	"io"

	"wechat-bot/internal/deepseek"
	"wechat-bot/internal/mcptools"
	"wechat-bot/internal/stationservices"
)

func (h *localHomeService) applicationOwner() (stationservices.Owner, error) {
	record, err := h.identity.Read()
	if err != nil || record.LocalOwner == nil {
		return stationservices.Owner{}, errors.New("本地主人身份不可用")
	}
	return stationservices.Owner{FishID: record.FishID, ID: record.LocalOwner.ID}, nil
}

func (s *localModelStore) applicationModel(app string) stationservices.Model {
	return stationservices.Model{
		Persona: func() (string, error) {
			view, err := s.View()
			if err != nil || !view.KeyConfigured {
				return "", errors.New("本机模型尚未就绪")
			}
			_, err = (localAppPersonaStore{dir: s.dataDir}).View(app)
			return "", err
		},
		Client: localApplicationModel{store: s, app: app},
	}
}

type localApplicationModel struct {
	store *localModelStore
	app   string
}

type applicationModelCall struct {
	client  *deepseek.Client
	current func(context.Context) error
}

func (m localApplicationModel) prepare(system string) (*applicationModelCall, string, error) {
	store := localAppPersonaStore{dir: m.store.dataDir}
	profile, err := store.View(m.app)
	if err != nil {
		return nil, "", err
	}
	model, settings, err := m.store.clientSnapshotForRole(localChatModelSelection{}, profile.IncludeWorkstation)
	if err != nil {
		return nil, "", err
	}
	client, ok := model.(*deepseek.Client)
	if !ok {
		return nil, "", errors.New("应用模型不可用")
	}
	check := m.store.applicationGuard(m.app, profile, settings, true)
	return &applicationModelCall{client: client, current: check}, system + applicationPersonaPolicy(settings.Persona, profile), nil
}

func (m localApplicationModel) invoke(ctx context.Context, system string, send func(context.Context, *deepseek.Client, string) (string, error)) (string, error) {
	call, policy, err := m.prepare(system)
	if err != nil {
		return "", err
	}
	defer call.client.CloseIdleConnections()
	answer, err := send(deepseek.WithRequestGuard(ctx, call.current), call.client, policy)
	if checkErr := call.current(ctx); checkErr != nil {
		return "", checkErr
	}
	return answer, err
}

func (m localApplicationModel) Chat(ctx context.Context, system string, history []map[string]string) (string, error) {
	return m.invoke(ctx, system, func(ctx context.Context, c *deepseek.Client, policy string) (string, error) {
		return c.Chat(ctx, policy, history)
	})
}

func (m localApplicationModel) ChatFunctions(ctx context.Context, system string, history []map[string]string, tools []mcptools.Tool) (string, error) {
	return m.invoke(ctx, system, func(ctx context.Context, c *deepseek.Client, policy string) (string, error) {
		return c.ChatFunctions(ctx, policy, history, tools)
	})
}

func (s *localArtifactStore) HomeRevision() (uint64, error) {
	grant, err := (&localWorkspaceAccess{home: s.home}).resolve()
	return grant.Revision, err
}

// Only stream methods cross the app boundary. In particular, the opened file
// must not expose its private on-disk name or file descriptor.
type applicationArtifactReader struct{ io.ReadCloser }

func (s *localArtifactStore) ReadArtifact(id string) (stationservices.Artifact, error) {
	a, err := s.read(id)
	if err != nil {
		return stationservices.Artifact{}, err
	}
	ref := a.applicationArtifact()
	ref.OpenVerified = func(ctx context.Context, stillAllowed func() bool) (io.ReadCloser, error) {
		if _, ok := s.access(a); !ok || stillAllowed == nil || !stillAllowed() {
			return nil, errors.New("artifact_source_or_home_changed")
		}
		file, err := s.open(ctx, a, stillAllowed)
		if err != nil {
			return nil, err
		}
		if _, ok := s.access(a); !ok {
			file.Close()
			return nil, errors.New("artifact_source_or_home_changed")
		}
		return applicationArtifactReader{file}, nil
	}
	return ref, nil
}

func (a localArtifact) applicationArtifact() stationservices.Artifact {
	ref := stationservices.Artifact{ID: a.ID, Name: a.Name, SHA256: a.SHA256, Bytes: a.Bytes, Request: a.Request}
	if a.Source != nil {
		ref.SourceAccount, ref.SourceThread, ref.SourceMessage = a.Source.Account, a.Source.Thread, a.Source.MessageID
	}
	if a.Parent != nil {
		ref.InputArtifactID, ref.InputSHA256 = a.Parent.ID, a.Parent.SHA256
	}
	return ref
}
