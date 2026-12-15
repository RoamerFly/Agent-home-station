package station

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"wechat-bot/internal/comfyui"
	"wechat-bot/internal/pluginhost"
)

// comfyDirectSnapshot is read-only and independent of the local chat turn.
// A long model/tool call must not prevent the owner from checking its render.
func (h *localChatService) comfyDirectSnapshot(ctx context.Context, requestedID string) (map[string]any, error) {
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
	allowed := func(job pluginhost.Job) bool {
		return job.Plugin == localComfyPackage && job.Tool == localComfyCapability &&
			job.Context.Account == identity.Account && job.Context.Requester == identity.Sender && job.Context.Thread == identity.Thread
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
		const pageSize = 100
		var recent []pluginhost.Job
		var cursor int64
		for {
			page, err := host.store.JobsForTool(ctx, localComfyPackage, localComfyCapability, cursor, pageSize)
			if err != nil {
				return nil, err
			}
			for _, candidate := range page.Items {
				if allowed(candidate) {
					recent = append(recent, candidate)
					if len(recent) > 10 {
						recent = recent[1:]
					}
				}
			}
			if len(page.Items) < pageSize {
				break
			}
			cursor = page.Next
		}
		if len(recent) == 0 {
			return map[string]any{"jobs": []any{}}, nil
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
			items = append(items, map[string]any{"job_id": recent[i].ID, "state": recent[i].State})
		}
		view, err := h.comfyDirectJobSnapshot(ctx, job)
		if err != nil {
			return nil, err
		}
		view["recent_jobs"] = items
		return view, nil
	}
	return h.comfyDirectJobSnapshot(ctx, job)
}

func (h *localChatService) comfyDirectJobSnapshot(ctx context.Context, job pluginhost.Job) (map[string]any, error) {
	view := comfyJobView(job)
	if job.Recovery() == "terminal" || job.State == "pending" {
		return view, nil
	}
	var args localComfyJobInput
	if json.Unmarshal(job.Arguments, &args) != nil || args.Binding == "" {
		return view, nil
	}
	ref, err := comfyui.NewJobRef(job.ID, args.SaveNode)
	if err != nil {
		return view, nil
	}
	query, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	err = h.projectTools.comfy.Use(query, job.Context.Account, args.Binding, false, func(client localComfyClient) error {
		state, _, err := localComfyOutputStatus(query, client, ref, args.VideoOutput)
		if err != nil {
			return err
		}
		view["backend_state"] = state
		if state == comfyui.Running || state == comfyui.Pending {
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
				view["delivery_state"] = "artifact_registration_pending"
			}
		}
		return nil
	})
	if err != nil {
		view["progress_unavailable"] = comfyDirectReason(err)
	}
	return view, nil
}
