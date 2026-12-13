package station

import (
	"context"
	"encoding/json"
	"errors"

	"wechat-bot/internal/companion"
)

// Local text history is scoped to the current owner and conversation. A
// workspace grant is separate: pausing files does not pause text chat.
func (t *localToolSet) localMemoryAuthorization() string {
	memory, ok := t.memory.(*localMemoryTools)
	a := t.access
	if !ok || memory == nil || t.store == nil || memory.store != t.store || a == nil || a.home == nil || a.home.identity == nil || !companion.IsLocalOwnerThread(a.ownerID, t.threadID) {
		return ""
	}
	record, err := a.home.identity.Read()
	if err != nil || record.LocalOwner == nil || a.fishID == "" || a.fishID != record.FishID || a.ownerID != record.LocalOwner.ID {
		return ""
	}
	if memory.scope != companion.ScopeID(companion.LocalChannel, a.fishID, t.threadID) {
		return ""
	}
	return localCheckpointKey("local-memory-v1", memory.scope, a.ownerID, record.LocalOwner.Revision)
}

// Called again when the engine assembles a tool result for a model call.
// A stamp from another owner, application thread or prior grant is not valid.
func (t *localToolSet) MemoryResultAuthorized(stamp string) bool {
	return stamp != "" && stamp == t.localMemoryAuthorization()
}

func (t *localToolSet) callLocalMemory(ctx context.Context, name string, raw json.RawMessage) (string, error) {
	stamp := t.localMemoryAuthorization()
	if stamp == "" {
		return "", errors.New("当前本机会话记忆授权不可用")
	}
	epoch, err := t.store.DataEpoch(ctx)
	if err != nil || epoch == "" {
		return "", errors.New("本机记忆版本不可读")
	}
	result, err := t.memory.Call(ctx, name, raw)
	if err != nil {
		return "", err
	}
	var packet map[string]json.RawMessage
	if json.Unmarshal([]byte(result), &packet) != nil || packet == nil {
		return "", errors.New("本机记忆结果不可校验")
	}
	packet["_memory_authorization"], _ = json.Marshal(stamp)
	packet["_memory_epoch"], _ = json.Marshal(epoch)
	data, err := json.Marshal(packet)
	if err != nil {
		return "", err
	}
	current, err := t.store.DataEpoch(ctx)
	if err != nil || current != epoch || !t.MemoryResultAuthorized(stamp) {
		return "", errors.New("本机记忆或授权已变化，请重新查询")
	}
	return string(data), nil
}
