package workbenchlink

import "wechat-bot/internal/deepseek"

// Meter counts actual provider attempts, including a failed retry. Missing
// counts are distinguishable from a provider explicitly reporting zero.
type Meter struct {
	StationRevision string `json:"station_revision,omitempty"`
	PersonaVersion  string `json:"persona_version,omitempty"`
	Attempts        int    `json:"attempts"`
	Reported        int    `json:"reported"`
	Input           int64  `json:"input"`
	Output          int64  `json:"output"`
}

// Add combines attempts without changing the caller's pinned identity.
func (m *Meter) Add(other Meter) {
	m.Attempts += other.Attempts
	m.Reported += other.Reported
	m.Input += other.Input
	m.Output += other.Output
}

func (m *Meter) Observe(u deepseek.Usage) {
	m.Attempts++
	if !u.Reported {
		return
	}
	m.Reported++
	m.Input += u.Input
	m.Output += u.Output
}
