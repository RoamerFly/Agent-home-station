package station

import (
	"context"
	"crypto/rand"
	"errors"
	"time"

	"wechat-bot/internal/deepseek"
	"wechat-bot/internal/workbenchlink"
)

// Keep provider reasoning inside the station. The application gets a
// single-use reference, valid only while continuing this tool loop.
type chatContinuation struct {
	session                  context.Context
	clear                    func()
	revision, model, persona string
}

func (l *workbenchLease) chatStep(ctx context.Context, app string, client *deepseek.Client, req workbenchlink.Request, role string, reply *workbenchlink.Reply, guard func(context.Context) error) (string, error) {
	in := req.Chat
	expired := errors.New("对话已过期")
	if in == nil || len(in.Turns) == 0 || req.ExpectedStation == "" {
		return "", expired
	}
	var step *chatContinuation
	if in.Next != "" {
		value, ok := l.chats.LoadAndDelete(in.Next)
		if !ok {
			return "", expired
		}
		step = value.(*chatContinuation)
		if step.revision != req.Revision || step.model != req.ExpectedStation || step.persona != req.ExpectedPersona {
			step.clear()
			return "", expired
		}
	} else {
		session, clearSession := deepseek.WithThinkingSession(l.ctx)
		step = &chatContinuation{session, clearSession, req.Revision, req.ExpectedStation, req.ExpectedPersona}
	}
	call, cancel := context.WithCancel(step.session)
	defer cancel()
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	for i, t := range in.Turns {
		if t["role"] == "assistant" {
			in.Turns[i] = deepseek.AssistantTurn(call, t["content"])
		}
	}
	call = deepseek.WithUsageObserver(deepseek.WithRequestGuard(call, guard), reply.Meter.Observe)
	text, err := client.ChatFunctions(call, workbenchlink.ChatPromptFor(app, in.Tools)+role, in.Turns, in.Tools)
	if err != nil || ctx.Err() != nil || len(workbenchlink.Calls(text)) == 0 {
		step.clear()
		return text, err
	}
	token := rand.Text()
	l.chats.Store(token, step)
	reply.Next = token
	cleanup := func() {
		if v, ok := l.chats.LoadAndDelete(token); ok {
			v.(*chatContinuation).clear()
		}
	}
	stopCleanup := context.AfterFunc(l.ctx, cleanup)
	time.AfterFunc(time.Minute, func() { stopCleanup(); cleanup() })
	return text, nil
}
