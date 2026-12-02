package station

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/workspacefs"
)

type creatorWorkContext struct {
	WorkID        string `json:"work_id"`
	Title         string `json:"title"`
	Description   string `json:"description"`
	Recognition   string `json:"recognition"`
	Audio         string `json:"audio,omitempty"`
	Understanding string `json:"understanding,omitempty"`
	OwnerNote     string `json:"-"`
	SourceKey     string `json:"source_key,omitempty"`
}

func creatorWorkContextPath(data string, account creatorPlatformAccount, work string) string {
	scope := localCheckpointKey("creator-work-context-v1", account.Fish, account.Owner, account.App, account.ID)
	return filepath.Join(stationWorkspaceDir(data), account.App, "作品识别", scope, work+".json")
}

func readCreatorWorkContext(data string, a creatorPlatformAccount, work, sourceKey string) (creatorWorkContext, error) {
	var value creatorWorkContext
	if !validCreatorWorkID(a.App, work) || a.ID == "" {
		return value, errors.New("作品识别来源无效")
	}
	path := creatorWorkContextPath(data, a, work)
	root, err := workspacefs.OpenPath(filepath.Dir(path))
	if err != nil {
		return value, err
	}
	defer root.Close()
	f, err := workspacefs.OpenRegular(root, filepath.Base(path))
	if err != nil {
		return value, err
	}
	defer f.Close()
	if json.NewDecoder(io.LimitReader(f, 1<<20)).Decode(&value) != nil ||
		value.WorkID != work || value.SourceKey != sourceKey || strings.TrimSpace(value.Recognition) == "" {
		return creatorWorkContext{}, errors.New("作品识别记录已变化或内容不完整")
	}
	return value, nil
}

func writeCreatorWorkContext(data string, a creatorPlatformAccount, value creatorWorkContext) error {
	if !validCreatorWorkID(a.App, value.WorkID) || a.ID == "" || strings.TrimSpace(value.Recognition) == "" {
		return errors.New("作品识别结果不完整")
	}
	path := creatorWorkContextPath(data, a, value.WorkID)
	root, err := workspacefs.EnsurePath(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer root.Close()
	if info, err := root.Lstat(filepath.Base(path)); err == nil && !info.Mode().IsRegular() || err != nil && !errors.Is(err, os.ErrNotExist) {
		return errors.New("作品识别记录位置无效")
	}
	body, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	return hostfile.WritePrivate(path, body)
}

func (b *biliWorkbench) creatorReplyContext(ctx context.Context, home *localHomeService, a creatorPlatformAccount, workID string) (creatorWorkContext, error) {
	note, err := readBiliWorkNote(home.dataDir, a, workID)
	if err != nil {
		return creatorWorkContext{}, errors.New("号主备注暂不可读")
	}
	if saved, err := readCreatorWorkContext(home.dataDir, a, workID, ""); err == nil {
		b.mergeCreatorMetadata(a, &saved)
		saved.OwnerNote = note
		return saved, nil
	}
	work, err := b.ownedContent(ctx, biliWorkbenchInput{Kind: "video", BVID: workID}, a.Cookie, a.ID)
	if err != nil {
		return creatorWorkContext{}, err
	}
	cid := biliString(work.Data["cid"])
	if !biliInteger.MatchString(cid) {
		return creatorWorkContext{}, errors.New("B 站未返回视频分 P，作品内容待识别")
	}
	// The recognition worker itself checks the cache and serializes media reads.
	recognized, err := b.recognizeCreatorVideo(ctx, home, a.Cookie, a.ID, workID, work)
	if err != nil {
		return creatorWorkContext{}, fmt.Errorf("作品内容待识别：%w", err)
	}
	value, err := saveBiliCreatorReplyContext(home.dataDir, a, workID, work, recognized.Summary)
	value.OwnerNote = note
	return value, err
}

func (b *biliWorkbench) mergeCreatorMetadata(a creatorPlatformAccount, work *creatorWorkContext) {
	known := b.catalogWork(a.Cookie, a.ID, work.WorkID)
	if known.title != "" {
		work.Title = known.title
	}
	if known.hasDescription {
		work.Description = known.description
	}
}

func saveBiliCreatorReplyContext(data string, a creatorPlatformAccount, workID string, work biliOwnContent, summary string) (creatorWorkContext, error) {
	value := creatorWorkContext{WorkID: workID, Title: biliString(work.Data["title"]),
		Description: biliString(work.Data["desc"]), Recognition: summary}
	if err := writeCreatorWorkContext(data, a, value); err != nil {
		return creatorWorkContext{}, fmt.Errorf("作品识别记录未保存：%w", err)
	}
	return value, nil
}
