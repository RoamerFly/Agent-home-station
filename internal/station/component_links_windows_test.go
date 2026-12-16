package station

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"wechat-bot/internal/componentrefs"
	"wechat-bot/internal/workspacefs"
)

func TestRegisteredComponentDiscovery(t *testing.T) {
	for _, test := range []struct{ id, descriptor string }{{"bilibili", "app.json"}, {"project-development", "plugin.json"}} {
		t.Run(test.id, func(t *testing.T) {
			group, external := t.TempDir(), t.TempDir()
			root, err := workspacefs.OpenPath(group)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			raw := []byte(fmt.Sprintf(`{"id":"%s","name":"fixture","standalone":{"mode":"cli"}}`, test.id))
			if err = os.WriteFile(filepath.Join(external, test.descriptor), raw, 0600); err != nil {
				t.Fatal(err)
			}
			set := func(disabled bool) {
				err := componentrefs.Edit(root, func(entries componentrefs.Entries) error {
					entries[test.id] = componentrefs.Entry{Directory: external, Manifest: fmt.Sprintf("%x", sha256.Sum256(raw)), Disabled: disabled}
					return nil
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			scan := func(control bool) toolDirectoryScan { return scanCatalog(group, test.descriptor, control) }
			set(false)
			row := scan(false).packages[test.id]
			if row.directory != external || !row.external || row.hostCompatible() {
				t.Fatal("external source lost or granted host installation")
			}
			set(true)
			if len(scan(false).packages) != 0 {
				t.Fatal("disabled entry visible")
			}
			if (len(scan(true).packages) == 1) != (test.id == "project-development") {
				t.Fatal("wrong disabled task surface")
			}
			set(false)
			local := filepath.Join(group, "copy")
			if err = os.Mkdir(local, 0700); err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(filepath.Join(local, test.descriptor), raw, 0600); err != nil {
				t.Fatal(err)
			}
			if !scan(false).conflicts[test.id] {
				t.Fatal("duplicate not detected")
			}
			if err = os.Remove(filepath.Join(external, test.descriptor)); err != nil {
				t.Fatal(err)
			}
			if len(scan(false).packages) != 0 {
				t.Fatal("silently fell back to local copy")
			}
			if err = os.Remove(filepath.Join(local, test.descriptor)); err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(filepath.Join(external, test.descriptor), append(raw, ' '), 0600); err != nil {
				t.Fatal(err)
			}
			if len(scan(false).packages) != 0 {
				t.Fatal("unapproved descriptor accepted")
			}
		})
	}
}
