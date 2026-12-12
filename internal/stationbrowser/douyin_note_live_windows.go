//go:build windows

package stationbrowser

import (
	"context"
	"time"

	"wechat-bot/internal/hostfile"
)

func ReadDouyinNoteLivePhotos(ctx context.Context, profile, workID string, imageCount int, authorize func() error) ([]string, error) {
	if authorize == nil || !douyinVideoID.MatchString(workID) {
		return nil, ErrCreatorWorksUnavailable
	}
	return readDouyinNoteLivePhotos(ctx, profile, "https://www.douyin.com/note/"+workID, workID, imageCount, authorize, false)
}

func readDouyinNoteLivePhotos(ctx context.Context, profile, target, workID string, imageCount int, authorize func() error, fixture bool) ([]string, error) {
	if err := authorize(); err != nil {
		return nil, err
	}
	lockPath, err := DouyinLoginProfileLockPath(profile)
	if err != nil {
		return nil, err
	}
	unlock, err := hostfile.TryLock(lockPath)
	if err != nil {
		return nil, ErrDouyinLoginActive
	}
	defer unlock()

	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var session *cdpSession
	if fixture {
		session, err = openCDP(ctx, profile)
	} else {
		session, err = openRestrictedCDP(ctx, profile, isDouyinHomeHost)
	}
	if err != nil {
		return nil, err
	}
	defer closeDouyinHomeSession(session)
	var created struct {
		TargetID string `json:"targetId"`
	}
	if err := session.Call(ctx, "", "Target.createTarget", map[string]any{"url": "about:blank", "background": true}, &created); err != nil || created.TargetID == "" {
		return nil, ErrCreatorWorksUnavailable
	}
	var attached struct {
		SessionID string `json:"sessionId"`
	}
	if err := session.Call(ctx, "", "Target.attachToTarget", map[string]any{"targetId": created.TargetID, "flatten": true}, &attached); err != nil || attached.SessionID == "" {
		return nil, ErrCreatorWorksUnavailable
	}
	if err := session.Call(ctx, attached.SessionID, "Browser.setDownloadBehavior", map[string]any{"behavior": "deny"}, nil); err != nil {
		return nil, err
	}
	if err := authorize(); err != nil {
		return nil, err
	}
	var navigation struct {
		ErrorText  string `json:"errorText"`
		IsDownload bool   `json:"isDownload"`
	}
	if err := session.Call(ctx, attached.SessionID, "Page.navigate", map[string]any{"url": target}, &navigation); err != nil || navigation.ErrorText != "" || navigation.IsDownload {
		return nil, ErrCreatorWorksUnavailable
	}
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		if err := authorize(); err != nil {
			return nil, err
		}
		var result struct {
			Result struct {
				Value struct {
					URL       string   `json:"url"`
					Challenge bool     `json:"challenge"`
					Scripts   []string `json:"scripts"`
				} `json:"value"`
			} `json:"result"`
		}
		err := session.Call(ctx, attached.SessionID, "Runtime.evaluate", map[string]any{
			"expression": douyinNoteFlightExpression, "returnByValue": true,
		}, &result)
		if err != nil {
			return nil, err
		}
		page := result.Result.Value
		if page.URL != "" && page.URL != "about:blank" {
			if !sameDouyinHomeLocation(page.URL, target) {
				return nil, ErrCreatorWorksChanged
			}
			if page.Challenge {
				return nil, ErrDouyinWebLoginRequired
			}
			if motion, ok := douyinNoteLivePhotos(page.Scripts, workID, imageCount); ok {
				return motion, authorize()
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-tick.C:
		}
	}
}

const douyinNoteFlightExpression = `(() => {
	const scripts = [];
	let length = 0;
	for (const script of document.scripts) {
		const text = script.textContent.trim();
		if (!text.startsWith("self.__pace_f.push(")) continue;
		length += text.length;
		if (length > 1024 * 1024) return { url: location.href };
		scripts.push(text);
	}
	const challenge = [...document.querySelectorAll('iframe[src*="captcha"],input[type="password"],[class*="captcha-verify"]')]
		.some((node) => node.getClientRects().length > 0 && getComputedStyle(node).visibility === "visible");
	return { url: location.href, scripts, challenge };
})()`
