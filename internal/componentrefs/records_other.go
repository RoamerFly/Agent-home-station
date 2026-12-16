//go:build !windows

package componentrefs

import "os"

func Load(*os.Root) (Entries, error)          { return Entries{}, nil }
func (e Entry) Open(string) (*os.Root, error) { return nil, os.ErrNotExist }
