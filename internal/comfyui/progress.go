package comfyui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// JobProgress reports facts about the selected prompt. NodePercent is the
// current node's progress, not a guessed percentage for the entire workflow.
type JobProgress struct {
	QueuePosition int     `json:"queue_position,omitempty"`
	NodeID        string  `json:"node_id,omitempty"`
	Step          float64 `json:"step,omitempty"`
	TotalSteps    float64 `json:"total_steps,omitempty"`
	NodePercent   float64 `json:"node_percent,omitempty"`
	Available     bool    `json:"available"`
}

type progressEvent struct {
	Type string `json:"type"`
	Data struct {
		PromptID string  `json:"prompt_id"`
		Node     string  `json:"node"`
		Value    float64 `json:"value"`
		Max      float64 `json:"max"`
		Nodes    map[string]struct {
			Value float64 `json:"value"`
			Max   float64 `json:"max"`
			State string  `json:"state"`
		} `json:"nodes"`
	} `json:"data"`
}

type trackedProgress struct {
	mu    sync.RWMutex
	value JobProgress
	conn  *websocket.Conn
}

var progressTracks sync.Map // prompt ID -> *trackedProgress

// StopTracking releases the progress socket without cancelling the remote job.
func StopTracking(ref JobRef) {
	if ref.valid() {
		releaseTrackedProgress(ref.ID)
	}
}

func releaseTrackedProgress(id string) {
	if cached, ok := progressTracks.LoadAndDelete(id); ok {
		_ = cached.(*trackedProgress).conn.Close()
	}
}

func (c *Client) progressSocket(ctx context.Context, id string) (*websocket.Conn, error) {
	dialer := websocket.Dialer{NetDialContext: c.dial, HandshakeTimeout: 3 * time.Second}
	endpoint := "ws" + strings.TrimPrefix(c.base, "http") + "/ws?clientId=" + url.QueryEscape(id)
	conn, response, err := dialer.DialContext(ctx, endpoint, nil)
	if response != nil && response.Body != nil {
		_ = response.Body.Close()
	}
	return conn, err
}

// watchProgress subscribes before the prompt is queued, so a later status
// query can read the last real sampling event even between slow H3 steps.
func (c *Client) watchProgress(ctx context.Context, ref JobRef) func() {
	conn, err := c.progressSocket(ctx, ref.ID)
	if err != nil {
		return func() {}
	}
	track := &trackedProgress{conn: conn, value: JobProgress{Available: true}}
	progressTracks.Store(ref.ID, track)
	go func() {
		defer func() {
			_ = conn.Close()
			progressTracks.CompareAndDelete(ref.ID, track)
		}()
		_ = conn.SetReadDeadline(time.Now().Add(12 * time.Hour))
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			track.mu.Lock()
			_, done := applyProgressEvent(&track.value, ref.ID, data)
			track.mu.Unlock()
			if done {
				return
			}
		}
	}()
	return func() {
		_ = conn.Close()
		progressTracks.CompareAndDelete(ref.ID, track)
	}
}

func applyProgressEvent(progress *JobProgress, id string, data []byte) (updated, done bool) {
	var event progressEvent
	if json.Unmarshal(data, &event) != nil || event.Data.PromptID != id {
		return false, false
	}
	switch event.Type {
	case "executing":
		if event.Data.Node == "" {
			return false, true
		}
		progress.NodeID = event.Data.Node
		progress.Step, progress.TotalSteps, progress.NodePercent = 0, 0, 0
		return true, false
	case "progress":
		if event.Data.Max > 0 && event.Data.Value >= 0 && event.Data.Value <= event.Data.Max {
			if event.Data.Node != "" {
				progress.NodeID = event.Data.Node
			}
			progress.Step, progress.TotalSteps = event.Data.Value, event.Data.Max
			progress.NodePercent = event.Data.Value * 100 / event.Data.Max
			return true, false
		}
	case "progress_state":
		for nodeID, node := range event.Data.Nodes {
			if node.State == "running" && node.Max > 0 && node.Value >= 0 && node.Value <= node.Max {
				progress.NodeID = nodeID
				progress.Step, progress.TotalSteps = node.Value, node.Max
				progress.NodePercent = node.Value * 100 / node.Max
				return true, false
			}
		}
	}
	return false, false
}

// Progress reads ComfyUI's queue and a short sample of the prompt's own
// WebSocket events. It never subscribes to another job or invents an ETA.
func (c *Client) Progress(ctx context.Context, ref JobRef) (JobProgress, error) {
	var progress JobProgress
	if !ref.valid() {
		return progress, ErrProtocol
	}
	status, body, err := c.request(ctx, http.MethodGet, "/queue", nil, maxJSONBytes)
	if err != nil {
		return progress, err
	}
	if status != http.StatusOK {
		return progress, ErrProtocol
	}
	var queue struct {
		Running [][]json.RawMessage `json:"queue_running"`
		Pending [][]json.RawMessage `json:"queue_pending"`
	}
	if json.Unmarshal(body, &queue) != nil {
		return progress, ErrProtocol
	}
	active := queueContains(queue.Running, ref.ID) > 0
	if pending := queueContains(queue.Pending, ref.ID); pending > 0 {
		progress.QueuePosition = pending
		progress.Available = true
	}
	if !active {
		return progress, nil
	}
	progress.Available = true
	if cached, ok := progressTracks.Load(ref.ID); ok {
		track := cached.(*trackedProgress)
		track.mu.RLock()
		progress = track.value
		track.mu.RUnlock()
		return progress, nil
	}
	// The upstream sends current node on reconnect and subsequent sampling
	// updates to the client_id used when this prompt was submitted.
	conn, err := c.progressSocket(ctx, ref.ID)
	if err != nil {
		return progress, nil // queue status remains useful when WS is unavailable
	}
	defer conn.Close()
	deadline := time.Now().Add(1500 * time.Millisecond)
	if end, ok := ctx.Deadline(); ok && end.Before(deadline) {
		deadline = end
	}
	_ = conn.SetReadDeadline(deadline)
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			return progress, nil
		}
		if updated, _ := applyProgressEvent(&progress, ref.ID, data); updated && progress.TotalSteps > 0 {
			return progress, nil
		}
	}
}

func queueContains(rows [][]json.RawMessage, id string) int {
	for i, row := range rows {
		if len(row) < 2 {
			continue
		}
		var got string
		if json.Unmarshal(row[1], &got) == nil && got == id {
			return i + 1
		}
	}
	return 0
}
