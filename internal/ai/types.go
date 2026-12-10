package ai

import "context"

// Analyzer diagnoses container logs and runtime metadata using an LLM or mock backend.
type Analyzer interface {
	AnalyzeLogs(ctx context.Context, req LogRequest) (Diagnosis, error)
}

// LogRequest carries container runtime facts and recent log lines for triage.
type LogRequest struct {
	ContainerName string
	Image         string
	State         string
	Status        string
	Health        string
	ExitCode      int
	OOMKilled     bool
	RestartCount  int
	MemoryLimit   int64
	Lines         []string
}

// Diagnosis is the structured triage result returned to the UI or Telegram bot.
type Diagnosis struct {
	Severity  string   `json:"severity"`   // "ok", "warning", "critical"
	Summary   string   `json:"summary"`    // concise human explanation
	RootCause string   `json:"root_cause"` // concrete fact/line from logs or inspect
	Actions   []string `json:"actions"`    // concrete next steps
	Model     string   `json:"model"`
	LinesUsed int      `json:"lines_used"`
	Cached    bool     `json:"cached,omitempty"`
}
