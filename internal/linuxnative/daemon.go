package linuxnative

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
)

// DaemonStatus is private ownership evidence for a native service.
type DaemonStatus struct {
	PID                 int    `json:"pid"`
	DataDirectory       string `json:"dataDir"`
	ServerID            string `json:"serverId"`
	OwnershipGeneration string `json:"ownershipGeneration"`
}

func (s *Sender) DaemonStatus(ctx context.Context) (DaemonStatus, error) {
	var status DaemonStatus
	err := s.readJSON(ctx, "/v1/status", &status)
	if err != nil || status.PID < 1 || status.DataDirectory == "" || !safeID(status.ServerID) || !safeID(status.OwnershipGeneration) {
		return DaemonStatus{}, errors.New("native daemon ownership is unavailable")
	}
	return status, nil
}

// ShutdownOwnedDaemon sends the shutdown proof only while the admitted
// instance is still serving the same data. The server also checks the proof.
func (s *Sender) ShutdownOwnedDaemon(ctx context.Context, admitted DaemonStatus) error {
	current, err := s.DaemonStatus(ctx)
	if err != nil || current != admitted {
		return errors.New("native daemon ownership changed")
	}
	body, err := json.Marshal(struct {
		PID        int    `json:"pid"`
		Server     string `json:"serverId"`
		Generation string `json:"ownershipGeneration"`
	}{current.PID, current.ServerID, current.OwnershipGeneration})
	if err != nil {
		return err
	}
	resp, err := s.do(ctx, http.MethodPost, "/v1/daemon/shutdown", body, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return errors.New("native shutdown not accepted")
	}
	return nil
}
