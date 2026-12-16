package douyincatalog

import (
	"context"
	"errors"
	"testing"
	"time"
	sb "wechat-bot/internal/stationbrowser"
)

func TestLoadRevokedDuringStorage(t *testing.T) {
	cursor, err := ParseCursor("", 10)
	if err != nil {
		t.Fatal(err)
	}
	var denied error
	stop := errors.New("revoked")
	read := func(context.Context, string, sb.DouyinCreatorWorksRequest, func() error) (sb.DouyinCreatorWorksPage, error) {
		return sb.DouyinCreatorWorksPage{Account: "owner", PageKey: "first", Works: []sb.DouyinCreatorWork{{ID: "1"}}, CoverageKnown: true}, nil
	}
	check := func() error { return denied }
	d := Destination{Index: new(Index), Account: "profile", Grant: "one", Remember: func(sb.DouyinCreatorWorksPage, []sb.DouyinCreatorWork, time.Time) error { denied = stop; return nil }}
	_, err = cursor.Load(t.Context(), t.Context(), read, "profile", check, check, func(e error) error { return e }, func(string) error { return nil }, d)
	if !errors.Is(err, stop) || len(d.Index.items) != 0 {
		t.Fatal(err)
	}
}
