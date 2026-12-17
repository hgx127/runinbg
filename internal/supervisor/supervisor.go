package supervisor

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"runinbg/internal/control"
	"runinbg/internal/model"
	"runinbg/internal/state"
	"runinbg/internal/windowsapi"
)

const forcedExitCode = uint32(0x40010004)

type runtimeState struct {
	mu    sync.RWMutex
	state model.State
	stop  chan struct{}
	once  sync.Once
	paths state.JobPaths
}

func Run(specPath string) error {
	var spec model.Spec
	if err := state.ReadJSON(specPath, &spec); err != nil {
		return fmt.Errorf("read supervisor spec: %w", err)
	}
	paths := state.JobPaths{
		Dir:    filepath.Dir(specPath),
		Spec:   specPath,
		State:  filepath.Join(filepath.Dir(specPath), "state.json"),
		Events: filepath.Join(filepath.Dir(specPath), "events.jsonl"),
		Stdout: spec.Stdout,
		Stderr: spec.Stderr,
		SupLog: filepath.Join(filepath.Dir(specPath), "supervisor.log"),
	}
	identity, err := windowsapi.ProcessIdentityFromCurrent()
	if err != nil {
		return err
	}
	now := model.Now()
	rs := &runtimeState{
		state: model.State{
			SchemaVersion: model.SchemaVersion,
			ID:            spec.ID,
			InstanceID:    spec.InstanceID,
			Token:         spec.Token,
			Status:        model.StatusStarting,
			Supervisor:    identity,
			StartedAt:     now,
			UpdatedAt:     now,
		},
		stop:  make(chan struct{}, 1),
		paths: paths,
	}
	if err := rs.save(); err != nil {
		return err
	}
	rs.event("info", "supervisor-started", "")

	server, err := control.Listen(spec.Token, rs.handleControl)
	if err != nil {
		return rs.fail("start control listener", err)
	}
	defer server.Close()
	if err := rs.update(func(st *model.State) {
		st.ControlAddr = server.Addr()
	}); err != nil {
		return rs.fail("publish control endpoint", err)
	}

	job, err := windowsapi.NewJob(spec.JobName, true)
	if err != nil {
		return rs.fail("create target job object", err)
	}
	defer job.Close()

	stdout, err := openLog(spec.Stdout)
	if err != nil {
		return rs.fail("open stdout log", err)
	}
	stderr, err := openLog(spec.Stderr)
	if err != nil {
		_ = stdout.Close()
		return rs.fail("open stderr log", err)
	}
	process, err := windowsapi.StartDetached(windowsapi.StartOptions{
		Program: spec.Program,
		Args:    spec.Args,
		Dir:     spec.WorkingDir,
		Env:     spec.Env,
		StdOut:  stdout,
		StdErr:  stderr,
	}, true)
	_ = stdout.Close()
	_ = stderr.Close()
	if err != nil {
		return rs.fail("start target", err)
	}
	defer process.Close()
	if err := job.Assign(process); err != nil {
		_ = process.Terminate(1)
		_ = process.Close()
		return rs.fail("assign target to job", err)
	}
	if err := process.Resume(); err != nil {
		_ = process.Terminate(1)
		_ = process.Close()
		return rs.fail("resume target", err)
	}

	if err := rs.update(func(st *model.State) {
		st.Status = model.StatusRunning
		st.Target = model.ProcessIdentity{
			PID:        process.PID,
			CreatedAt:  process.CreationAt,
			Executable: spec.Program,
		}
	}); err != nil {
		_ = job.Terminate(forcedExitCode)
		return rs.fail("publish running state", err)
	}
	rs.event("info", "target-started", "")

	forced := false
	for {
		code, exited, waitErr := process.Wait(100 * time.Millisecond)
		if waitErr != nil {
			return rs.fail("wait target", waitErr)
		}
		if exited {
			if err := rs.finish(code, forced, ""); err != nil {
				rs.event("error", "state-finalize-failed", err.Error())
				return err
			}
			rs.eventWithCode("info", "target-exited", "", &code)
			return nil
		}
		select {
		case <-rs.stop:
			forced = true
			if err := rs.update(func(st *model.State) {
				st.Status = model.StatusStopping
				st.Forced = true
			}); err != nil {
				rs.event("error", "state-update-failed", err.Error())
			}
			rs.event("info", "target-stop-requested", "terminating the complete job process tree")
			if err := job.Terminate(forcedExitCode); err != nil {
				return rs.fail("terminate target job", err)
			}
		default:
		}
	}
}

func (r *runtimeState) handleControl(req model.ControlRequest) model.ControlResponse {
	switch req.Action {
	case "status":
		r.mu.RLock()
		status := r.state.Status
		r.mu.RUnlock()
		return model.ControlResponse{OK: true, Status: status}
	case "stop":
		r.once.Do(func() {
			select {
			case r.stop <- struct{}{}:
			default:
			}
		})
		return model.ControlResponse{OK: true, Accepted: true, Message: "stop accepted", Status: model.StatusStopping}
	default:
		return model.ControlResponse{OK: false, Message: fmt.Sprintf("unknown action %q", req.Action)}
	}
}

func (r *runtimeState) update(update func(*model.State)) error {
	r.mu.Lock()
	update(&r.state)
	r.state.UpdatedAt = model.Now()
	err := state.WriteJSON(r.paths.State, &r.state)
	r.mu.Unlock()
	return err
}

func (r *runtimeState) save() error {
	r.mu.Lock()
	r.state.UpdatedAt = model.Now()
	err := state.WriteJSON(r.paths.State, &r.state)
	r.mu.Unlock()
	return err
}

func (r *runtimeState) finish(code uint32, forced bool, message string) error {
	return r.update(func(st *model.State) {
		st.Status = model.StatusExited
		st.ExitCode = &code
		st.Forced = forced
		st.Error = message
		st.ControlAddr = ""
		st.FinishedAt = model.Now()
	})
}

func (r *runtimeState) fail(phase string, err error) error {
	message := fmt.Sprintf("%s: %v", phase, err)
	stateErr := r.update(func(st *model.State) {
		st.Status = model.StatusFailed
		st.Error = message
		st.ControlAddr = ""
		st.FinishedAt = model.Now()
	})
	r.event("error", "supervisor-failed", message)
	if stateErr != nil {
		return fmt.Errorf("%s; also failed to persist failed state: %w", message, stateErr)
	}
	return errors.New(message)
}

func (r *runtimeState) event(level, action, message string) {
	r.eventWithCode(level, action, message, nil)
}

func (r *runtimeState) eventWithCode(level, action, message string, code *uint32) {
	if err := state.AppendEvent(r.paths, model.Event{
		Level:      level,
		Action:     action,
		Message:    message,
		InstanceID: r.state.InstanceID,
		ExitCode:   copyCode(code),
	}); err != nil {
		fmt.Fprintf(os.Stderr, "append event: %v\n", err)
	}
}

func copyCode(code *uint32) *uint32 {
	if code == nil {
		return nil
	}
	c := *code
	return &c
}

func openLog(path string) (*os.File, error) {
	if path == "" {
		return nil, errors.New("log path is empty")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	return os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
}
