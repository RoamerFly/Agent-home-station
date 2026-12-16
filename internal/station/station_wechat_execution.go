package station

import (
	"context"

	wechatapp "wechat-bot/connected-apps/wechat/adapter"
	"wechat-bot/internal/linuxnative"
)

// The installation and relocation checks choose the only permitted runtime.
// Writes may precede creation of a local worker, but still require a login lock.
func (w *stationWechatWorker) admitLogin(ctx context.Context, native *linuxnative.Sender) (func(), error) {
	if w == nil {
		return wechatapp.AdmitUnconfiguredWrite(ctx, native)
	}
	return w.execution.AdmitWrite(ctx, native, w.runtimeStateDir())
}

func (w *stationWechatWorker) claimExecution(ctx context.Context, run *wechatapp.WorkerRun, native *linuxnative.Sender) (context.Context, string, func(), error) {
	return w.execution.Claim(ctx, run, native, w.runtimeStateDir())
}
