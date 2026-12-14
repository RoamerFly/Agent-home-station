package admin

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"wechat-bot/internal/bot"
)

// Only a matching account checkpoint can select a native send. Never take
// native IDs, submission keys or media sources from the activity dialog.
func (s *Server) roundReceipts(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Thread  string `json:"thread_id"`
		Message string `json:"message_id"`
		Scope   string `json:"scope"`
		Ref     string `json:"ref"`
	}
	w.Header().Set("Cache-Control", "no-store")
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if !decode(w, r, &in) {
		return
	}
	if !validID(in.Thread) || strings.TrimSpace(in.Message) == "" || len(in.Message) > 512 || in.Ref != "" && len(in.Ref) != 64 {
		fail(w, 400, "请重新选择执行回合")
		return
	}
	m := s.manager
	account, scope := m.native.Account(), m.desktopRoundScope()
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	current := func() bool {
		if account == "" || scope == "" || m.connectionPaused() || ctx.Err() != nil {
			return false
		}
		ok, e := m.authorizeConversation(ctx, in.Thread)
		return e == nil && ok && m.native.Account() == account && m.desktopRoundScope() == scope
	}
	if in.Ref != "" && in.Scope != scope || !current() {
		fail(w, 409, "请核对微信连接、当前账号和会话授权，再打开原回合")
		return
	}
	rows, server, err := bot.ReadRoundReceipts(m.currentWorkerStateDir(), account, in.Thread, in.Message)
	if err != nil || !current() {
		fail(w, 409, "无法读取当前来源的投递记录，请刷新后再试")
		return
	}
	cross, err := m.crossRoundReceipts(ctx, in.Thread, in.Message, server != "")
	if err != nil || !current() {
		fail(w, 409, "无法确认跨会话投递范围，请刷新后再试")
		return
	}
	allowed := map[string]func(context.Context) bool{}
	for _, entry := range cross {
		rows = append(rows, entry.row)
		allowed[entry.row.Ref] = entry.allowed
	}
	if in.Ref == "" {
		respond(w, 200, map[string]any{"scope": scope, "items": rows})
		return
	}
	for _, row := range rows {
		if row.Ref != in.Ref {
			continue
		}
		if row.CanCheck {
			reader, ok := m.native.(scheduledReceiptReader)
			sameLogin := func() bool {
				if !current() || !m.receiptLogin(ctx) {
					return false
				}
				if row.Destination != "" {
					if check := allowed[row.Ref]; check == nil || !check(ctx) {
						return false
					}
				}
				id, e := m.native.Identity(ctx)
				return e == nil && id == server && server != "" && current()
			}
			if !ok || !sameLogin() {
				fail(w, 409, "无法确认原微信登录或服务，请恢复原连接后再核对")
				return
			}
			row = row.Check(ctx, reader, account)
			if !sameLogin() {
				fail(w, 409, "核对期间登录或权限已变化，请刷新记录")
				return
			}
		}
		respond(w, 200, map[string]any{"item": row})
		return
	}
	fail(w, 409, "本机投递记录已变化，请重新查看")
}

type crossRoundEntry struct {
	row     bot.RoundReceipt
	allowed func(context.Context) bool
}

// A destination message does not own the originating user's batch. Resolve
// only from the original trace, with the same grants as crossMediaStatus.
func (m *Manager) crossRoundReceipts(ctx context.Context, thread, trace string, hasServer bool) ([]crossRoundEntry, error) {
	if m.agent == nil || !m.agent.config().CrossConversation {
		return nil, nil
	}
	files, err := os.ReadDir(filepath.Join(m.dir, "cross-media"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var entries []crossRoundEntry
	for _, file := range files {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if !file.Type().IsRegular() || !strings.HasSuffix(file.Name(), ".json") {
			continue
		}
		batch, err := m.readCrossBatch(strings.TrimSuffix(file.Name(), ".json"))
		if err != nil || batch.Origin != thread || batch.OriginInput == nil || batch.OriginInput.OriginTraceID != trace || batch.SupersededBy != "" {
			continue
		}
		access := &permittedTools{manager: m, trace: *batch.OriginInput}
		allowed := func(ctx context.Context) bool {
			if !access.crossAllowed(batch.Source, batch.Target) {
				return false
			}
			for _, id := range []string{batch.Source, batch.Target} {
				ok, err := m.authorizeConversation(ctx, id)
				if err != nil || !ok {
					return false
				}
			}
			return true
		}
		if !allowed(ctx) {
			continue
		}
		for i, part := range batch.Parts {
			status, known := batch.Receipts[part.Key]
			if known && (status.ID == "" || part.JobID != "" && part.JobID != status.ID || status.AccountID != "" && status.AccountID != batch.Account ||
				status.Kind != "" && status.Kind != "send" && status.Kind != part.Media.Kind) {
				continue
			}
			if !known && !batch.CancelledAt.IsZero() {
				status.State = "cancelled"
			}
			row := bot.CrossRoundReceipt(part, status, i+1, len(batch.Parts))
			if !hasServer && row.CanCheck {
				row.CanCheck = false
				row.State = "no_checkpoint"
			}
			entries = append(entries, crossRoundEntry{row, allowed})
		}
	}
	return entries, nil
}
