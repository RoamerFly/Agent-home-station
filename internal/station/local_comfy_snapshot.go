package station

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"wechat-bot/internal/comfyui"
	"wechat-bot/internal/companion"
	"wechat-bot/internal/pluginhost"
)

type comfyHistoryPage struct {
	Limit       int    `json:"limit,omitempty"`
	BeforeJobID string `json:"before_job_id,omitempty"`
	HistoryOnly bool   `json:"history_only,omitempty"`
	VideoOnly   bool   `json:"video_only,omitempty"`
}

// comfyDirectSnapshot is read-only and independent of the local chat turn.
// A long model/tool call must not prevent the owner from checking its render.
func (h *localChatService) comfyDirectSnapshot(ctx context.Context, requestedID, appID string, caller comfyCaller, history comfyHistoryPage) (map[string]any, error) {
	if h.projectTools == nil || h.projectTools.comfy == nil {
		return nil, errors.New("station_comfy_service_unavailable")
	}
	_, identity, err := h.conversation()
	if err != nil {
		return nil, err
	}
	host, err := h.projectTools.forFish(identity.Account)
	if err != nil {
		return nil, err
	}
	thread := identity.Thread
	if appID != "" {
		thread = companion.LocalCreatorThread(identity.Sender, appID)
	}
	allowed := func(job pluginhost.Job) bool {
		return job.Plugin == localComfyPackage && job.Tool == localComfyCapability &&
			job.Context.Account == identity.Account && job.Context.Requester == identity.Sender && job.Context.Thread == identity.Thread && caller.allows(job, thread)
	}
	var job pluginhost.Job
	if requestedID != "" {
		if !validLocalRVCHex(requestedID, 64) {
			return nil, errors.New("station_comfy_job_required")
		}
		job, err = host.store.Job(ctx, requestedID)
		if err != nil || !allowed(job) {
			return nil, errors.New("station_comfy_job_not_found")
		}
	} else {
		// Walk the original ordered ledger in bounded batches. Only an
		// authorized row can serve as a continuation point.
		if history.Limit == 0 {
			history.Limit = 10
		}
		var recent []pluginhost.Job
		var cursor int64
		more, found := false, false
		for {
			page, err := host.store.JobsForTool(ctx, localComfyPackage, localComfyCapability, cursor, 100)
			if err != nil {
				return nil, err
			}
			for _, candidate := range page.Items {
				if !allowed(candidate) {
					continue
				}
				if history.VideoOnly {
					var args localComfyJobInput
					if json.Unmarshal(candidate.Arguments, &args) != nil || !args.VideoOutput {
						continue
					}
				}
				if candidate.ID == history.BeforeJobID {
					found = true
					break
				}
				recent = append(recent, candidate)
				if len(recent) > history.Limit {
					recent = recent[1:]
					more = true
				}
			}
			if found || !page.HasMore {
				break
			}
			cursor = page.Next
		}
		if history.BeforeJobID != "" && !found {
			return nil, errors.New("station_comfy_job_not_found")
		}
		if len(recent) == 0 {
			return map[string]any{"jobs": []any{}, "recent_jobs": []any{}, "limit": history.Limit, "has_more": false}, nil
		}
		for i := len(recent) - 1; i >= 0; i-- {
			if recent[i].Recovery() != "terminal" {
				job = recent[i]
				break
			}
		}
		if job.ID == "" {
			job = recent[len(recent)-1]
		}
		items := make([]map[string]any, 0, len(recent))
		for i := len(recent) - 1; i >= 0; i-- {
			item := map[string]any{"job_id": recent[i].ID, "persisted_state": recent[i].State, "created": recent[i].Created}
			if recent[i].Recovery() == "terminal" {
				item["state"] = comfyJobView(recent[i])["state"]
			}
			items = append(items, item)
		}
		view := map[string]any{}
		if !history.HistoryOnly {
			view = liveComfyJobSnapshot(ctx, h.projectTools.comfy, job)
		}
		view["limit"], view["has_more"] = history.Limit, more
		if more {
			view["next_before_job_id"] = recent[0].ID
		}
		view["recent_jobs"] = items
		return view, nil
	}
	view := liveComfyJobSnapshot(ctx, h.projectTools.comfy, job)
	if view["state"] == "completed" && !job.CancelRequested && len(job.Artifacts) > 0 {
		// A historical success is not a standing grant to the output.
		grants, err := h.grants.load()
		available := err == nil && grants.Media && h.home.artifacts != nil && (appID == "" || h.applicationEnabled(appID))
		for _, id := range job.Artifacts {
			if !available || ctx.Err() != nil {
				available = false
				break
			}
			artifact, readErr := h.home.artifacts.read(id)
			available = readErr == nil && artifact.ID == id && artifact.Request == job.ID && artifact.Owner == identity.Sender && artifact.Fish == identity.Account
		}
		if !available {
			delete(view, "verification")
			view["state"], view["persisted_state"] = "artifact_unavailable", job.State
			return view, nil
		}
		view["artifact_ids"] = job.Artifacts
		if len(job.Artifacts) == 1 {
			view["artifact_id"] = job.Artifacts[0]
		}
	}
	return view, nil
}

func liveComfyJobSnapshot(ctx context.Context, backend localComfyBackend, job pluginhost.Job) map[string]any {
	view := comfyJobView(job)
	if job.Recovery() == "terminal" || job.State == "pending" {
		return view
	}
	var args localComfyJobInput
	if json.Unmarshal(job.Arguments, &args) != nil || args.Binding == "" {
		return unavailableComfySnapshot(view, job, "original_job_binding_unavailable")
	}
	ref, err := comfyui.NewJobRef(job.ID, args.SaveNode)
	if err != nil || job.RemoteID != "" && job.RemoteID != ref.ID {
		return unavailableComfySnapshot(view, job, "original_prompt_id_unavailable")
	}
	query, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	err = backend.Use(query, job.Context.Account, args.Binding, false, func(client localComfyClient) error {
		state, _, err := localComfyOutputStatus(query, client, ref, args.VideoOutput)
		if err != nil {
			return err
		}
		view["backend_state"] = state
		if state == comfyui.Running || state == comfyui.Pending {
			if !job.CancelRequested {
				view["state"] = "running"
				if state == comfyui.Pending {
					view["state"] = "queued"
				}
			}
			if tracker, ok := client.(interface {
				Progress(context.Context, comfyui.JobRef) (comfyui.JobProgress, error)
			}); ok {
				if progress, err := tracker.Progress(query, ref); err == nil {
					view["progress"] = progress
				}
			}
		} else if state == comfyui.Completed || state == comfyui.Failed || state == comfyui.Cancelled {
			view["persisted_state"] = job.State
			view["state"] = state
			if state == comfyui.Completed {
				view["state"] = "finalizing"
				view["delivery_state"] = "artifact_registration_pending"
			}
		} else {
			unavailableComfySnapshot(view, job, "original_prompt_not_found")
		}
		return nil
	})
	if err != nil {
		reason := "original_backend_query_failed"
		if errors.Is(err, errLocalComfyDeploymentChanged) {
			reason = "original_deployment_changed"
		} else if errors.Is(err, errLocalComfyNotRunning) {
			reason = "original_backend_not_running"
		}
		unavailableComfySnapshot(view, job, reason)
	}
	return view
}

func unavailableComfySnapshot(view map[string]any, job pluginhost.Job, reason string) map[string]any {
	view["state"] = "needs_review"
	view["persisted_state"] = job.State
	view["reason"] = reason
	return view
}
