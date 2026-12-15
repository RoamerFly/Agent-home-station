package station

import (
	"context"
	"encoding/json"
	"testing"

	douyinapp "wechat-bot/connected-apps/douyin/adapter"
	"wechat-bot/internal/apphost"
)

// Reuse the synthetic browser and pacing implementation under a separate
// test identity. Real Douyin rejects generic replies even after a full read.
const contractID = "synthetic-replies"

type contractApp struct{ *douyinapp.WebApp }

func registerContractApp(t *testing.T, x *surfShareFixture) {
	t.Helper()
	h := x.f.handler.chat
	entry, ok := h.applications.Lookup(douyinapp.ID)
	if !ok {
		t.Fatal("missing synthetic browser")
	}
	entry.ID = contractID
	entry.Provider = contractApp{entry.Provider.(*douyinapp.WebApp)}
	registry, err := apphost.New(entry)
	if err != nil {
		t.Fatal(err)
	}
	h.applications = registry
	h.observations = apphost.NewObserver(registry, t.TempDir())
}
func (p contractApp) ObservationTargets(ctx context.Context, id string) ([]apphost.ObservationTarget, error) {
	rows, err := p.WebApp.ObservationTargets(ctx, id)
	for i := range rows {
		rows[i].AppID = contractID
	}
	return rows, err
}
func (p contractApp) ObservationGrant(ctx context.Context, in apphost.ObservationAccess) (apphost.ObservationGrant, error) {
	in.AppID = douyinapp.ID
	return p.WebApp.ObservationGrant(ctx, in)
}
func (p contractApp) ReadObservation(ctx context.Context, in apphost.ObservationRequest) (apphost.ObservationPage, error) {
	in.AppID = douyinapp.ID
	return p.WebApp.ReadObservation(ctx, in)
}
func (p contractApp) GrantInteraction(ctx context.Context, in apphost.InteractionDraft) (apphost.PublicationGrant, error) {
	in.Target.AppID = douyinapp.ID
	return p.WebApp.GrantInteraction(ctx, in)
}
func (p contractApp) ResolveInteractionResource(ctx context.Context, in apphost.InteractionDraft) (string, error) {
	in.Target.AppID = douyinapp.ID
	return p.WebApp.ResolveInteractionResource(ctx, in)
}
func (p contractApp) ResolveInteractionSubject(ctx context.Context, in apphost.InteractionDraft) (string, error) {
	in.Target.AppID = douyinapp.ID
	return p.WebApp.ResolveInteractionSubject(ctx, in)
}
func (p contractApp) PerformInteraction(ctx context.Context, in apphost.InteractionRequest) (apphost.InteractionReceipt, error) {
	in.Reference.Target.AppID = douyinapp.ID
	in.Draft.Target.AppID = douyinapp.ID
	r, err := p.WebApp.PerformInteraction(ctx, in)
	r.Reference.Target.AppID = contractID
	return r, err
}
func (p contractApp) QueryInteraction(ctx context.Context, in apphost.InteractionQuery) (apphost.InteractionReceipt, error) {
	in.Reference.Target.AppID = douyinapp.ID
	in.Draft.Target.AppID = douyinapp.ID
	r, err := p.WebApp.QueryInteraction(ctx, in)
	r.Reference.Target.AppID = contractID
	return r, err
}
func (p contractApp) PlanInteractionContinuation(ctx context.Context, in apphost.InteractionQuery) (apphost.InteractionContinuationPlan, error) {
	in.Reference.Target.AppID = douyinapp.ID
	in.Draft.Target.AppID = douyinapp.ID
	return p.WebApp.PlanInteractionContinuation(ctx, in)
}
func TestStationSurfAppsRejectGenericDouyinReply(t *testing.T) {
	legacy := stationSurfAppScope{Actions: map[string]string{"like": "v1", "reply_comment": "v1"}}
	legacy.Target.AppID = douyinapp.ID
	if actions := publicSurfAppScope(legacy)["actions"].([]string); len(actions) != 1 || actions[0] != "like" {
		t.Fatal("stale actions", actions)
	}
	x, _, scope := surfAppFixture(t)
	tools, ctx := surfAppRun(t, x, "denied-generic-reply")
	id := surfAppReadVideo(t, tools, ctx, scope)
	surfAppCall(t, tools, ctx, map[string]any{"action": "read", "scope_id": scope, "content_id": id, "field": "comments", "limit": 20})
	raw, _ := json.Marshal(map[string]any{"action": "create", "scope_id": scope, "content_id": id, "kind": "reply_comment", "comment_id": "101", "text": "synthetic"})
	if _, err := tools.Call(ctx, stationSurfAppTool, raw); err == nil {
		t.Fatal("generic reply admitted")
	}
}
