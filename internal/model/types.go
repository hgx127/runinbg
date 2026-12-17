package model

import "time"

const SchemaVersion = 1

type Spec struct {
	SchemaVersion int               `json:"schemaVersion"`
	ID            string            `json:"id"`
	Token         string            `json:"token"`
	Program       string            `json:"program"`
	Args          []string          `json:"args,omitempty"`
	WorkingDir    string            `json:"workingDirectory"`
	ConfigFile    string            `json:"configFile,omitempty"`
	Env           map[string]string `json:"environment,omitempty"`
	Stdout        string            `json:"stdout"`
	Stderr        string            `json:"stderr"`
	CreatedAt     time.Time         `json:"createdAt"`
	JobName       string            `json:"jobObjectName"`
	InstanceID    string            `json:"instanceId"`
}

type Status string

const (
	StatusStarting    Status = "starting"
	StatusRunning     Status = "running"
	StatusStopping    Status = "stopping"
	StatusExited      Status = "exited"
	StatusFailed      Status = "failed"
	StatusInterrupted Status = "interrupted"
)

type ProcessIdentity struct {
	PID        uint32 `json:"pid"`
	CreatedAt  uint64 `json:"createdAtFiletime,omitempty"`
	Executable string `json:"executable,omitempty"`
}

type State struct {
	SchemaVersion int             `json:"schemaVersion"`
	ID            string          `json:"id"`
	InstanceID    string          `json:"instanceId"`
	Token         string          `json:"token,omitempty"`
	Status        Status          `json:"status"`
	ControlAddr   string          `json:"controlAddress,omitempty"`
	Supervisor    ProcessIdentity `json:"supervisor"`
	Target        ProcessIdentity `json:"target,omitempty"`
	StartedAt     time.Time       `json:"startedAt,omitempty"`
	UpdatedAt     time.Time       `json:"updatedAt"`
	FinishedAt    time.Time       `json:"finishedAt,omitempty"`
	ExitCode      *uint32         `json:"exitCode,omitempty"`
	Forced        bool            `json:"forced,omitempty"`
	Error         string          `json:"error,omitempty"`
}

type Event struct {
	Time       time.Time `json:"time"`
	Level      string    `json:"level"`
	Action     string    `json:"action"`
	Message    string    `json:"message,omitempty"`
	InstanceID string    `json:"instanceId,omitempty"`
	ExitCode   *uint32   `json:"exitCode,omitempty"`
}

type ControlRequest struct {
	Version   int    `json:"version"`
	Token     string `json:"token"`
	Action    string `json:"action"`
	TimeoutMS int64  `json:"timeoutMs,omitempty"`
}

type ControlResponse struct {
	OK       bool   `json:"ok"`
	Accepted bool   `json:"accepted,omitempty"`
	Message  string `json:"message,omitempty"`
	Status   Status `json:"status,omitempty"`
}

func Now() time.Time {
	return time.Now().UTC()
}
