package station

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"wechat-bot/internal/hostfile"
)

type biliBackoff struct {
	Until  time.Time `json:"until"`
	Status int       `json:"status"`
	Count  int       `json:"count"`
}

func (b biliBackoff) Error() string {
	return fmt.Sprintf("B 站接口 HTTP %d，评论请求暂缓至 %s", b.Status, b.Until.In(time.FixedZone("UTC+8", 8*3600)).Format("15:04:05"))
}

func (b *biliWorkbench) platformBackoff(now time.Time) (biliBackoff, bool) {
	b.backoffMu.Lock()
	defer b.backoffMu.Unlock()
	if !b.backoffLoaded {
		b.backoffLoaded = true
		if b.dir != "" {
			raw, err := os.ReadFile(filepath.Join(b.dir, "platform-backoff.json"))
			if err == nil {
				_ = json.Unmarshal(raw, &b.backoff)
			}
		}
	}
	return b.backoff, now.Before(b.backoff.Until)
}

func (b *biliWorkbench) throttlePlatform(now time.Time, status int, retryAfter string) biliBackoff {
	// Load the previous limit, including when the first call after restart is a nav request.
	b.platformBackoff(now)
	b.backoffMu.Lock()
	defer b.backoffMu.Unlock()
	count := min(max(0, b.backoff.Count)+1, 5)
	delay := min(30*time.Minute, (2*time.Minute)<<uint(count-1))
	until := now.Add(delay + time.Duration(rand.IntN(30))*time.Second)
	if seconds, err := strconv.ParseUint(retryAfter, 10, 32); err == nil {
		until = laterBiliTime(until, now.Add(time.Duration(seconds)*time.Second))
	} else if date, err := http.ParseTime(retryAfter); err == nil {
		until = laterBiliTime(until, date)
	}
	b.backoff = biliBackoff{Until: laterBiliTime(until, b.backoff.Until), Status: status, Count: count}
	b.savePlatformBackoff()
	return b.backoff
}

func laterBiliTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

func (b *biliWorkbench) clearExpiredPlatformBackoff() {
	b.backoffMu.Lock()
	defer b.backoffMu.Unlock()
	if b.backoff.Count != 0 && !time.Now().Before(b.backoff.Until) {
		b.backoff = biliBackoff{}
		b.savePlatformBackoff()
	}
}

func (b *biliWorkbench) savePlatformBackoff() {
	if b.dir != "" {
		data, _ := json.Marshal(b.backoff)
		_ = hostfile.WritePrivate(filepath.Join(b.dir, "platform-backoff.json"), data)
	}
}
