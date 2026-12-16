package bilidesktop

import (
	"context"
	"errors"
	"sort"
	"strconv"

	"wechat-bot/internal/workbenchlink"
)

func (l *Library) RecentWorks(ctx context.Context, mid, login string, limit int) ([]workbenchlink.InterestWork, int64, error) {
	a, err := l.session()
	if err != nil || mid == "" || mid != a.MID || login != a.Revision || limit < 1 {
		return nil, 0, errChanged
	}
	db, err := l.open(ctx)
	if err != nil {
		return nil, 0, err
	}
	defer db.Close()
	var works []work
	at, err := l.cache(ctx, db, mid, "works", "", &works, false)
	if err != nil {
		return nil, 0, err
	}
	if len(works) == 0 {
		return nil, 0, errors.New("请先在「作品与发布」刷新本人作品")
	}
	created := func(item work) int64 { n, _ := strconv.ParseInt(item.Published, 10, 64); return n }
	sort.SliceStable(works, func(i, j int) bool { return created(works[i]) > created(works[j]) })
	var result []workbenchlink.InterestWork
	for _, item := range works[:min(len(works), limit)] {
		result = append(result, workbenchlink.InterestWork{ID: item.ID, AID: item.AID, Title: item.Title, Description: item.Text})
	}
	if current, e := l.session(); e != nil || current.Revision != login {
		return nil, 0, errChanged
	}
	return result, at, nil
}
