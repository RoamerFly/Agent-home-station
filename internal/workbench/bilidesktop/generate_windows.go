package bilidesktop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/google/uuid"
	"wechat-bot/internal/comfyui"
	"wechat-bot/internal/hostfile"
	"wechat-bot/internal/mediadecode"
	starters "wechat-bot/internal/station/comfy_starters"
	"wechat-bot/internal/strictjson"
	"wechat-bot/internal/workspacefs"
)

type renderRequest struct {
	Action    string                     `json:"action"`
	App       string                     `json:"app_id"`
	RequestID string                     `json:"request_id"`
	Workflow  string                     `json:"workflow_id"`
	Inputs    map[string]json.RawMessage `json:"inputs"`
	Title     string                     `json:"title"`
	Port      uint16                     `json:"port"`
	Proof     string                     `json:"proof"`
	Job       string                     `json:"job_id"`
	Operation string                     `json:"job_action"`
}

type renderView struct {
	ID       string               `json:"job_id"`
	Port     uint16               `json:"port"`
	Prompt   string               `json:"prompt_id"`
	State    string               `json:"state"`
	Artifact string               `json:"artifact_id,omitempty"`
	Message  string               `json:"diagnostic,omitempty"`
	Progress *comfyui.JobProgress `json:"progress,omitempty"`
}

type renderJob struct {
	View        renderView
	Peer        comfyui.Listener
	Node, Proof string
	Cancel      bool
}
type renderLog struct {
	Current string
	Jobs    map[string]renderJob
}

func (j renderJob) finished() bool {
	switch j.View.State {
	case "completed", "cancelled", "failed", "detached":
		return true
	}
	return false
}

var errRender = errors.New("视频任务已变化，请重新读取工作流和进度")
var errPeer = errors.New("请确认指定端口的 ComfyUI 仅监听 127.0.0.1，且进程未更换")

func renderHash(parts ...any) string {
	b, _ := json.Marshal(parts)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

// Login-scoped state survives browser and application restarts. Never persist
// the prompt or account credentials in a service job. A reservation is durable
// before POST /prompt, including when the response is lost.
func (l *Library) renderVideo(ctx context.Context, a account, body io.Reader) (any, error) {
	var q renderRequest
	raw, err := io.ReadAll(io.LimitReader(body, (256<<10)+1))
	if err != nil || len(raw) > 256<<10 || strictjson.DecodeKnownFields(raw, &q) != nil || q.App != "bilibili" {
		return nil, errRender
	}
	if !l.CurrentLogin(a.MID, a.Revision) {
		return nil, errChanged
	}
	dir, err := workspacefs.EnsurePath(l.publicationDir(a))
	if err != nil {
		return nil, errStorage
	}
	defer dir.Close()
	release, err := hostfile.TryLock(filepath.Join(l.publicationDir(a), "generate.lock"))
	if err != nil {
		return nil, errors.New("另一窗口正在处理视频，请稍后刷新进度")
	}
	defer release()
	db, err := l.open(ctx)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	var book renderLog
	if _, err = l.cache(ctx, db, a.MID, "video-render", a.Revision, &book, false); err != nil {
		return nil, err
	}
	if book.Jobs == nil {
		book.Jobs = map[string]renderJob{}
	}
	current := book.Jobs[book.Current]
	save := func(j renderJob) error {
		book.Current = j.View.ID
		book.Jobs[book.Current] = j
		store, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_, e := l.cache(store, db, a.MID, "video-render", a.Revision, &book, true)
		return e
	}
	switch q.Action {
	case "workflows":
		recipe, e := starters.TextVideo()
		if e != nil {
			return nil, e
		}
		return map[string]any{"workflows": []starters.Video{recipe}, "active": current.View}, nil
	case "plan", "run":
		recipe, e := starters.TextVideo()
		if e != nil {
			return nil, e
		}
		rid, e := uuid.Parse(q.RequestID)
		if e != nil || rid == uuid.Nil || rid.String() != q.RequestID || recipe.ID != q.Workflow || q.Port == 0 {
			return nil, errRender
		}
		id := renderHash("bilibili-render", a.MID, a.Revision, q.RequestID)
		if j, exists := book.Jobs[id]; exists {
			if book.Current != id || q.Proof != j.Proof || j.Proof != renderHash(id, recipe.Digest, q.Inputs, j.Peer) || q.Port != j.Peer.Port {
				return nil, errRender
			}
			return j.View, nil
		}
		if book.Current != "" && !current.finished() {
			return nil, errRender
		}
		if !mediadecode.Available() {
			return nil, errors.New("验收成片需要 FFmpeg 和 FFprobe，请加入 Windows PATH 后重启工作台")
		}
		prepared, e := recipe.Prepare(id, q.Inputs)
		if e != nil {
			return nil, e
		}
		peer, e := comfyui.LocalListener(q.Port)
		if e != nil {
			return nil, errPeer
		}
		proof := renderHash(id, recipe.Digest, q.Inputs, peer)
		if q.Action == "plan" {
			return map[string]any{"proof": proof, "pid": peer.PID, "workflow": recipe.Label}, nil
		}
		if q.Proof != proof {
			return nil, errPeer
		}
		client, e := l.renderClient(a, peer)
		if e != nil {
			return nil, e
		}
		defer client.CloseIdleConnections()
		job := renderJob{Peer: peer, Node: recipe.SaveNode, Proof: proof, View: renderView{ID: id, Port: peer.Port, Prompt: prepared.Ref().ID, State: "needs_review"}}
		if e = save(job); e != nil {
			return nil, e
		}
		if !l.CurrentLogin(a.MID, a.Revision) || ctx.Err() != nil {
			return nil, errChanged
		}
		e = client.Submit(ctx, prepared)
		switch {
		case e == nil:
			job.View.State = "queued"
		case errors.Is(e, comfyui.ErrSubmissionUnknown):
			job.View.Message = "提交结果不明，仅查询原任务，请勿重复生成。"
		default:
			job.View.State = "failed"
			job.View.Message = "提交失败，请核对 ComfyUI 版本、H3 模型文件和生成参数。"
		}
		return job.View, save(job)
	case "job":
		if q.Job == "" || book.Current != q.Job {
			return nil, errRender
		}
		if current.finished() {
			return current.View, nil
		}
		if q.Operation == "detach" {
			current.View.State = "detached"
			current.View.Message = "已停止跟踪。原任务可能仍在运行，请到 ComfyUI 核对。"
			comfyui.StopTracking(comfyui.JobRef{ID: current.View.Prompt, SaveNode: current.Node})
			return current.View, save(current)
		}
		if q.Operation != "status" && q.Operation != "cancel" {
			return nil, errRender
		}
		ref, e := comfyui.NewJobRef(q.Job, current.Node)
		if e != nil || ref.ID != current.View.Prompt {
			return nil, errRender
		}
		client, e := l.renderClient(a, current.Peer)
		if e != nil {
			return nil, e
		}
		defer client.CloseIdleConnections()
		if q.Operation == "cancel" {
			current.Cancel = true
			current.View.State = "cancelling"
			if e = save(current); e != nil {
				return nil, e
			}
			if _, e = client.Cancel(ctx, ref); e != nil {
				return nil, errors.New("未确认取消，请刷新原任务进度")
			}
		}
		if e = l.pollRender(ctx, a, client, ref, &current); e != nil {
			return nil, e
		}
		if !l.CurrentLogin(a.MID, a.Revision) {
			return nil, errChanged
		}
		return current.View, save(current)
	}
	return nil, errRender
}

func (l *Library) renderClient(a account, peer comfyui.Listener) (*comfyui.Client, error) {
	client, e := comfyui.NewOwnedClient(peer.Port, func() error {
		if !l.CurrentLogin(a.MID, a.Revision) {
			return errChanged
		}
		return peer.Verify()
	})
	if e != nil {
		return nil, errPeer
	}
	return client, nil
}

func (l *Library) pollRender(ctx context.Context, a account, c *comfyui.Client, ref comfyui.JobRef, j *renderJob) error {
	v := &j.View
	status, e := c.VideoStatus(ctx, ref)
	if e != nil {
		return errors.New("无法核对原任务状态或输出归属，请检查本机 ComfyUI")
	}
	v.Message, v.Progress = "", nil
	switch status.State {
	case comfyui.Pending, comfyui.Running:
		v.State = "running"
		if status.State == comfyui.Pending {
			v.State = "queued"
		}
		if j.Cancel {
			v.State = "cancelling"
		}
		if progress, e := c.Progress(ctx, ref); e == nil && progress.Available {
			v.Progress = &progress
		}
	case comfyui.Cancelled:
		v.State = "cancelled"
	case comfyui.Failed:
		v.State = "failed"
		v.Message = "本机生成失败，请在 ComfyUI 中核对任务。"
	case comfyui.Completed:
		if j.Cancel {
			v.State = "failed"
			v.Message = "取消时视频已生成，未导入。请在 ComfyUI 中核对。"
			return nil
		}
		if status.VideoCount != 1 {
			return errors.New("生成任务没有返回唯一的 MP4 成片")
		}
		clip, e := c.FetchMP4(ctx, ref)
		if e != nil {
			return errors.New("无法读取原任务 MP4，请核对文件和 64 MiB 回读限制")
		}
		if e = verifyRender(ctx, l.publicationDir(a), clip.Data); e != nil {
			return e
		}
		if !l.CurrentLogin(a.MID, a.Revision) || j.Peer.Verify() != nil {
			return errChanged
		}
		item, e := l.importMaterial(ctx, a, "H3-"+v.ID[:12]+".mp4", bytes.NewReader(clip.Data), int64(len(clip.Data)))
		if e != nil {
			return e
		}
		if item.SHA256 != clip.SHA256 {
			return errMaterial
		}
		v.State, v.Artifact = "completed", item.ID
	default:
		v.State = "needs_review"
		v.Message = "服务未找到原编号。请核对 ComfyUI 队列，不会自动重发。"
	}
	return nil
}

func verifyRender(ctx context.Context, dir string, raw []byte) error {
	tmp, e := os.MkdirTemp(dir, "verify-")
	if e != nil {
		return errStorage
	}
	defer os.Remove(tmp)
	file := filepath.Join(tmp, "render.mp4")
	defer os.Remove(file)
	defer os.Remove(filepath.Join(tmp, "frame-000001.jpg"))
	if os.WriteFile(file, raw, 0600) != nil {
		return errStorage
	}
	check, stop := context.WithTimeout(ctx, 35*time.Second)
	defer stop()
	meta, e := mediadecode.Probe(check, file)
	if e != nil || meta.Width < 1 || meta.Height < 1 || !(meta.FPS > 0) {
		return errors.New("视频信息无效，请检查成片及 FFprobe")
	}
	frames, _, e := mediadecode.ExtractFramesSized(check, file, tmp, 0, 1, 1, 64)
	if e != nil || len(frames) != 1 {
		return errors.New("无法验证成片画面，请检查 MP4 和 FFmpeg")
	}
	return nil
}
