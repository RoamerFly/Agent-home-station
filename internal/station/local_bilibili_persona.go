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

const biliPersonaIncludeMarker = "<!-- include-workstation-persona: true -->"

func (s localAppPersonaStore) biliPersonaPath() string {
	return filepath.Join(stationWorkspaceDir(s.dir), "bilibili", sharedPersonaDocumentName)
}

func (s localAppPersonaStore) viewBiliPersona() (localAppPersona, error) {
	content, revision, err := readSharedPersonaDocument(s.biliPersonaPath())
	if errors.Is(err, os.ErrNotExist) {
		legacy, err := s.read()
		return legacy.Apps["bilibili"], err
	}
	if err != nil {
		return localAppPersona{}, err
	}
	return decodeBiliPersona(content, revision), nil
}

func decodeBiliPersona(content, revision string) localAppPersona {
	version, _ := strconv.ParseUint(revision[:12], 16, 48)
	line, rest, _ := strings.Cut(strings.TrimPrefix(content, "\ufeff"), "\n")
	if strings.TrimSuffix(line, "\r") == biliPersonaIncludeMarker {
		return localAppPersona{Revision: version, IncludeWorkstation: true, Persona: rest}
	}
	return localAppPersona{Revision: version, Persona: strings.TrimPrefix(content, "\ufeff")}
}

func (s localAppPersonaStore) saveBiliPersona(input localAppPersona) (localAppPersona, error) {
	path := s.biliPersonaPath()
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
	current, err := s.viewBiliPersona()
	if err != nil {
		return localAppPersona{}, err
	}
	if current.Revision != input.Revision {
		return localAppPersona{}, errAppPersonaRevision
	}
	content := input.Persona
	if strings.TrimSpace(content) == "" {
		content = "# 哔哩哔哩角色\n"
	}
	first, _, _ := strings.Cut(strings.TrimPrefix(content, "\ufeff"), "\n")
	if strings.TrimSuffix(first, "\r") == biliPersonaIncludeMarker {
		return localAppPersona{}, errors.New("请用设置页的复选框修改工作站角色选项")
	}
	if input.IncludeWorkstation {
		content = biliPersonaIncludeMarker + "\n" + content
	}
	if !validSharedPersonaDocument(content) || utf8.RuneCountInString(input.Persona) > 8000 {
		return localAppPersona{}, errors.New("B 站角色文档最多 8000 字、32 KB")
	}
	if err := hostfile.WritePrivate(path, []byte(content)); err != nil {
		return localAppPersona{}, err
	}
	return decodeBiliPersona(content, sharedPersonaRevision(content)), nil
}
