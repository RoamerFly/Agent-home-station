package station

import (
	"context"
	"wechat-bot/internal/workbench/biliplatform"
)

type biliQRLogin = biliplatform.QRLogin

func (b *biliWorkbench) login(ctx context.Context, in biliWorkbenchInput, binding string) (any, error) {
	return biliplatform.Login(ctx, b.client, &b.qr, in.Action, in.LoginID, binding, func(cookie string) (any, error) {
		return b.execute(ctx, biliWorkbenchInput{Action: "login", Cookie: cookie})
	})
}
