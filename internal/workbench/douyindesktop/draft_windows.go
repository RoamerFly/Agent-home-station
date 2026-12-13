package douyindesktop

import "wechat-bot/internal/workbenchlink"

func (l *Library) active() (string, error) {
	if l.life.Err() != nil || l.win != nil || l.session.Account == "" || !l.session.Comments {
		return "", errSession
	}
	return l.session.Account, nil
}

func (l *Library) Active() (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.active()
}

func (l *Library) DraftAccount(revision string) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if revision != l.session.Revision {
		return "", errSession
	}
	return l.active()
}

func (l *Library) cachedComment(work, root, id string) (comment, error) {
	var t thread
	if err := l.read(l.threadName(work, root), &t); err != nil {
		return comment{}, err
	}
	for _, p := range t.Pages {
		for _, row := range p.Items {
			if row.ID == id {
				return row, nil
			}
		}
	}
	return comment{}, errPage
}

// ResolveDraft uses only the current creator's cached public works and thread.
// Keep the stable creator identity private, even from the desktop view.
func (l *Library) ResolveDraft(revision, work, root, id string) (string, workbenchlink.Comment, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	var prompt workbenchlink.Comment
	account, err := l.active()
	if err != nil || revision != l.session.Revision {
		return "", prompt, errSession
	}
	if !numeric.MatchString(work) || !numeric.MatchString(root) || !numeric.MatchString(id) {
		return "", prompt, errPage
	}
	var c catalog
	if err = l.read(cacheName(account), &c); err != nil {
		return "", prompt, err
	}
	for _, w := range c.Works {
		if w.ID != work || w.Kind == "unknown" {
			continue
		}
		row, e := l.cachedComment(work, "", root)
		if e != nil {
			return "", prompt, e
		}
		if id != root {
			if !row.HasReplies {
				return "", prompt, errPage
			}
			parent := row.Text
			row, e = l.cachedComment(work, root, id)
			if e != nil {
				return "", prompt, e
			}
			prompt.Root = parent
		}
		prompt.Author, prompt.Message = row.Author, row.Text
		return account, prompt, nil
	}
	return "", prompt, errPage
}
