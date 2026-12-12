package station

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/workspacefs"
)

const (
	creatorPersonaInclude    = "<!-- include-workstation-persona: true -->"
	creatorPersonaStandalone = "<!-- include-workstation-persona: false -->"
)

func isCreatorPersonaApp(app string) bool {
	return app == "bilibili" || app == "douyin"
}

func (s localAppPersonaStore) creatorPersonaPath(app string) string {
	return filepath.Join(stationWorkspaceDir(s.dir), app, sharedPersonaDocumentName)
}

func (s localAppPersonaStore) viewCreatorPersona(app string) (localAppPersona, error) {
	content, revision, err := readSharedPersonaDocument(s.creatorPersonaPath(app))
	if errors.Is(err, os.ErrNotExist) {
		legacy, err := s.read()
		persona := legacy.Apps[app]
		persona.IncludeWorkstation = app == "douyin"
		return persona, err
	}
	if err != nil {
		return localAppPersona{}, err
	}
	return decodeCreatorPersona(app, content, revision), nil
}

func decodeCreatorPersona(app, content, revision string) localAppPersona {
	version, _ := strconv.ParseUint(revision[:12], 16, 48)
	content = strings.TrimPrefix(content, "\ufeff")
	line, rest, _ := strings.Cut(content, "\n")
	switch strings.TrimSuffix(line, "\r") {
	case creatorPersonaInclude:
		return localAppPersona{Revision: version, Persona: rest, IncludeWorkstation: true}
	case creatorPersonaStandalone:
		return localAppPersona{Revision: version, Persona: rest}
	}
	return localAppPersona{Revision: version, Persona: content, IncludeWorkstation: app == "douyin"}
}

func (s localAppPersonaStore) saveCreatorPersona(app string, input localAppPersona) (localAppPersona, error) {
	path := s.creatorPersonaPath(app)
	root, err := workspacefs.EnsurePath(filepath.Dir(path))
	if err != nil {
		return localAppPersona{}, err
	}
	defer root.Close()
	unlock, err := hostfile.Lock(path + ".lock")
	if err != nil {
		return localAppPersona{}, err
	}
	defer unlock()
	current, err := s.viewCreatorPersona(app)
	if err != nil {
		return localAppPersona{}, err
	}
	if current.Revision != input.Revision {
		return localAppPersona{}, errAppPersonaRevision
	}
	content := input.Persona
	if strings.TrimSpace(content) == "" {
		content = "# 应用内角色\n"
	}
	first, _, _ := strings.Cut(strings.TrimPrefix(content, "\ufeff"), "\n")
	if line := strings.TrimSuffix(first, "\r"); line == creatorPersonaInclude || line == creatorPersonaStandalone {
		return localAppPersona{}, errors.New("请用设置页的复选框修改工作站角色选项")
	}
	if input.IncludeWorkstation {
		content = creatorPersonaInclude + "\n" + content
	} else if app == "douyin" {
		content = creatorPersonaStandalone + "\n" + content
	}
	if !validSharedPersonaDocument(content) || utf8.RuneCountInString(input.Persona) > 8000 {
		return localAppPersona{}, errors.New("应用角色文档最多 8000 字、32 KB")
	}
	if err := hostfile.WritePrivate(path, []byte(content)); err != nil {
		return localAppPersona{}, err
	}
	return decodeCreatorPersona(app, content, sharedPersonaRevision(content)), nil
}
