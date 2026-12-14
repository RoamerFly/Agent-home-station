package admin

import (
	"net/http"
	"slices"
)

func (s *Server) showStationSchedule(w http.ResponseWriter, q *stationSchedule) {
	m := s.manager
	items, err := q.list()
	if err != nil {
		fail(w, 409, err.Error())
		return
	}
	reminders := make([]map[string]any, 0, len(items))
	for _, t := range items {
		reminders = append(reminders, t.public())
	}
	cfg := m.Config().Config
	targets := cfg.allowed()
	slices.Sort(targets)
	targets = slices.Compact(targets)
	if !q.current() {
		fail(w, 409, errScheduleChanged.Error())
		return
	}
	respond(w, 200, map[string]any{"settings": m.agent.config(), "tasks": []agentTask{}, "reminders": reminders, "history_count": 0, "operations": []agentOperation{}, "host_os_paths": true, "workspace": m.managedLayoutStatus(), "station_schedule": map[string]any{"source_scope": q.scope, "targets": targets}})
}
func (s *Server) changeStationSchedule(w http.ResponseWriter, r *http.Request) {
	var c scheduleChange
	if !decode(w, r, &c) {
		return
	}
	q := s.manager.stationSchedule()
	if q == nil || c.Scope != q.scope {
		fail(w, 409, errScheduleChanged.Error())
		return
	}
	if c.Daily != nil || c.DeliveryGroup != nil || c.Action != "create" && c.Target != "" {
		fail(w, 400, "已有任务不能更换接收人，仅支持单次文字消息")
		return
	}
	t, e := q.change(r.Context(), c, nil, "")
	if e != nil {
		fail(w, 409, e.Error())
		return
	}
	respond(w, 200, t.public())
}
