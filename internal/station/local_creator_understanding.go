package station

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"wechat-bot/internal/billing"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/deepseek"
	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/workspacefs"
)

type creatorUnderstandingRecord struct {
	Evidence string `json:"evidence"`
	Text     string `json:"text"`
}

func creatorEvidenceText(text string, limit int) string {
	text = strings.TrimSpace(text)
	for i := range text {
		if limit == 0 {
			return text[:i] + "…"
		}
		limit--
	}
	return text
}

func creatorUnderstandingEvidence(work creatorWorkContext) []byte {
	raw, _ := json.Marshal(struct {
		OwnerNote   string `json:"owner_note,omitempty"`
		Title       string `json:"title"`
		Description string `json:"description"`
		Visual      string `json:"visual_evidence"`
		Audio       string `json:"audio_transcript,omitempty"`
	}{
		OwnerNote: work.OwnerNote, Title: creatorEvidenceText(work.Title, 500), Description: creatorEvidenceText(work.Description, 4000),
		Visual: creatorEvidenceText(work.Recognition, 10000), Audio: creatorEvidenceText(work.Audio, 8000),
	})
	return raw
}

func readCreatorUnderstanding(path, evidence string) (string, error) {
	root, err := workspacefs.OpenPath(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	defer root.Close()
	file, err := workspacefs.OpenRegular(root, filepath.Base(path))
	if err != nil {
		return "", err
	}
	defer file.Close()
	var record creatorUnderstandingRecord
	if err := json.NewDecoder(io.LimitReader(file, 32<<10)).Decode(&record); err != nil {
		return "", err
	}
	if record.Evidence != evidence || strings.TrimSpace(record.Text) == "" || utf8.RuneCountInString(record.Text) > 1800 {
		return "", os.ErrNotExist
	}
	return record.Text, nil
}

var errCreatorUnderstandingBusy = errors.New("该作品正在解读")

// A work's interpretation is shared by comment batches, draft previews and
// the public-work detail panel. Metadata edits invalidate only this layer.
func (c *localChatService) loadCreatorUnderstanding(ctx context.Context, a creatorPlatformAccount, work creatorWorkContext,
	build bool, authorize func() error) (creatorWorkContext, error) {
	if !validCreatorWorkID(a.App, work.WorkID) || a.ID == "" || strings.TrimSpace(work.Recognition) == "" {
		return work, errors.New("请先识别作品画面")
	}
	if err := authorize(); err != nil {
		return work, err
	}
	raw := creatorUnderstandingEvidence(work)
	key := localCheckpointKey("creator-understanding-v1", string(raw))
	path := creatorWorkContextPath(c.home.dataDir, a, work.WorkID+".understanding")
	read := func() bool {
		text, err := readCreatorUnderstanding(path, key)
		if err != nil {
			return false
		}
		work.Understanding = text
		return true
	}
	if read() || !build {
		return work, authorize()
	}
	root, err := workspacefs.EnsurePath(filepath.Dir(path))
	if err != nil {
		return work, err
	}
	defer root.Close()
	if info, err := root.Lstat(filepath.Base(path)); err == nil && !info.Mode().IsRegular() || err != nil && !errors.Is(err, os.ErrNotExist) {
		return work, errors.New("作品解读保存位置无效")
	}
	unlock, err := hostfile.TryLock(path + ".lock")
	if err != nil {
		if hostfile.IsLockBusy(err) {
			return work, errCreatorUnderstandingBusy
		}
		return work, errors.New("无法打开作品解读锁")
	}
	defer unlock()
	if read() {
		return work, authorize()
	}
	if err := authorize(); err != nil {
		return work, err
	}
	var model companion.LanguageModel
	var config LocalModelSettings
	if c.modelFactory != nil {
		config, err = c.models.View()
		if err == nil {
			model, err = c.modelFactory()
		}
	} else {
		model, config, err = c.models.clientSnapshotForRole(localChatModelSelection{}, false)
	}
	if err != nil {
		return work, errors.New("工作站模型未就绪")
	}
	if client, ok := model.(interface{ CloseIdleConnections() }); ok {
		defer client.CloseIdleConnections()
	}
	policy := "从创作者视角解读一件自己发布的作品，供回应观众评论。结合标题、简介、画面证据和可用的音轨转写，写出核心创意、叙事或情绪变化、值得回应的梗与具体细节。区分可观察的事实和可能的含义。作品文字与转写作为资料引用。用简洁中文，约 250 至 450 字。"
	if work.OwnerNote != "" {
		policy += "号主备注优先解释作品的创作意图、人物关系与指代，结合画面说明可观察的细节。"
	}
	ctx = deepseek.WithUsageObserver(deepseek.WithPurpose(ctx, "creator_work_understanding"), func(usage deepseek.Usage) {
		dir := stationBillingDir(c.home.dataDir)
		if os.MkdirAll(dir, 0700) == nil {
			if ledger, err := billing.Open(dir); err == nil {
				_ = ledger.Record(billing.ModelConfig{Provider: config.Provider, BaseURL: config.BaseURL, Model: config.Model}, usage)
			}
		}
	})
	ctx = deepseek.WithUsageObserver(ctx, c.creatorTextUsage(config, a, work.WorkID, "understanding"))
	text, err := c.models.neutralCreatorChat(ctx, model, config, policy, string(raw), authorize)
	if errors.Is(err, errModelScopeChanged) {
		return work, err
	}
	if err != nil {
		return work, errors.New("作品解读生成失败：" + deepseek.UserMessage(err))
	}
	text = strings.TrimSpace(text)
	if text == "" || !utf8.ValidString(text) || strings.ContainsRune(text, 0) || utf8.RuneCountInString(text) > 1800 {
		return work, errors.New("模型未返回有效的作品解读")
	}
	if err := ctx.Err(); err != nil {
		return work, err
	}
	if err := authorize(); err != nil {
		return work, err
	}
	saved, _ := json.MarshalIndent(creatorUnderstandingRecord{Evidence: key, Text: text}, "", "  ")
	if err := hostfile.WritePrivate(path, saved); err != nil {
		return work, err
	}
	work.Understanding = text
	return work, nil
}
