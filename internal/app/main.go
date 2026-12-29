package app

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"runinbg/internal/control"
	"runinbg/internal/model"
	"runinbg/internal/state"
	"runinbg/internal/supervisor"
	"runinbg/internal/windowsapi"
)

const usage = `runinbg - reliable Windows detached job manager

Usage:
  runinbg start <job-id> [options] <program> [args...]
  runinbg start <job-id> --conf <file> [--json]
  runinbg start <job-id> [--json] (relaunch a registered job, reloading its config file if any)
  runinbg list [--json]
  runinbg status <job-id> [--json]
  runinbg logs <job-id> [--stream stdout|stderr] [--lines N] [--follow]
  runinbg stop <job-id> [--timeout 10s]
  runinbg restart <job-id> [--timeout 10s]
  runinbg delete <job-id>
  runinbg version

Start options:
  --cwd PATH          target working directory (default: current directory)
  --stdout PATH       stdout log path (default: state directory)
  --stderr PATH       stderr log path (default: state directory)
  --env KEY=VALUE     add an environment override; repeatable

Options must appear before the program. Once the program is found, every remaining
argument is passed to it unchanged. Shell operators are not evaluated.`

const startupObservation = 2 * time.Second

var errStartupTimeout = errors.New("timed out waiting for supervisor readiness")

var (
	version   = "dev"
	commit    = "unknown"
	buildDate = "unknown"
)

func Main(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
	if args[0] == "__supervise" {
		return runSupervisor(args[1:])
	}
	var err error
	switch args[0] {
	case "start":
		err = runStart(args[1:])
	case "list":
		err = runList(args[1:])
	case "status":
		err = runStatus(args[1:])
	case "stop":
		err = runStop(args[1:])
	case "restart":
		err = runRestart(args[1:])
	case "delete":
		err = runDelete(args[1:])
	case "logs":
		err = runLogs(args[1:])
	case "version":
		if len(args) != 1 {
			fmt.Fprintln(os.Stderr, "runinbg: version takes no arguments")
			return 2
		}
		fmt.Fprintf(os.Stdout, "runinbg %s\ncommit: %s\nbuild date: %s\n", version, commit, buildDate)
		return 0
	case "help", "-h", "--help":
		fmt.Fprintln(os.Stdout, usage)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s\n", args[0], usage)
		return 2
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "runinbg:", err)
		return 1
	}
	return 0
}

func runSupervisor(args []string) int {
	fs := flag.NewFlagSet("__supervise", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	specPath := fs.String("spec", "", "")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *specPath == "" {
		fmt.Fprintln(os.Stderr, "runinbg: internal supervisor requires --spec")
		return 2
	}
	if err := supervisor.Run(*specPath); err != nil {
		fmt.Fprintln(os.Stderr, "runinbg supervisor:", err)
		return 1
	}
	return 0
}

type envValues map[string]string

func (e *envValues) String() string {
	return ""
}

func (e *envValues) Set(value string) error {
	key, val, ok := strings.Cut(value, "=")
	if !ok || key == "" {
		return fmt.Errorf("invalid --env %q; expected KEY=VALUE", value)
	}
	if *e == nil {
		*e = make(map[string]string)
	}
	(*e)[key] = val
	return nil
}

func runStart(args []string) error {
	if len(args) == 0 {
		return errors.New("start requires a job id")
	}
	id := args[0]
	fsArgs, command, err := splitStartArgs(args[1:])
	if err != nil {
		return err
	}
	fs := flag.NewFlagSet("start", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	cwd := fs.String("cwd", "", "")
	stdout := fs.String("stdout", "", "")
	stderr := fs.String("stderr", "", "")
	jsonOutput := fs.Bool("json", false, "")
	var configPath string
	fs.Func("conf", "", func(value string) error {
		if configPath != "" || value == "" {
			return errors.New("--conf requires exactly one nonempty path")
		}
		configPath = value
		return nil
	})
	var env envValues
	fs.Var(&env, "env", "")
	if err := fs.Parse(fsArgs); err != nil {
		return fmt.Errorf("invalid start options: %w", err)
	}
	if len(fs.Args()) != 0 {
		return fmt.Errorf("unexpected start argument %q", fs.Args()[0])
	}

	var config jobConfig
	if configPath != "" {
		if len(command) != 0 {
			return errors.New("--conf cannot be combined with a target program")
		}
		var conflict string
		fs.Visit(func(f *flag.Flag) {
			if f.Name != "conf" && f.Name != "json" {
				conflict = f.Name
			}
		})
		if conflict != "" {
			return fmt.Errorf("--conf cannot be combined with --%s", conflict)
		}
		config, err = readJobConfig(configPath)
		if err != nil {
			return err
		}
		command = append([]string{config.program}, config.args...)
		*cwd, *stdout, *stderr, env = config.cwd, config.stdout, config.stderr, config.env
	}

	store, err := defaultStore()
	if err != nil {
		return err
	}
	if err := state.ValidateID(id); err != nil {
		return err
	}
	paths := store.Paths(id)
	lock, err := state.AcquireLock(paths.Lock)
	if err != nil {
		return err
	}
	defer lock.Release()
	var spec model.Spec
	removeOnFailure := true
	if len(command) == 0 && configPath == "" {
		var conflict string
		fs.Visit(func(f *flag.Flag) {
			if f.Name != "json" {
				conflict = f.Name
			}
		})
		if conflict != "" {
			return fmt.Errorf("starting a registered job uses its saved configuration; --%s requires a target program", conflict)
		}
		var oldState model.State
		spec, oldState, paths, err = store.Load(id)
		if err != nil {
			if _, statErr := os.Stat(paths.Spec); errors.Is(statErr, os.ErrNotExist) {
				return errors.New("start requires a target program or an existing registered job")
			}
			return err
		}
		status := effectiveStatus(oldState)
		if isActive(status) {
			return fmt.Errorf("job %q is %s; use restart to restart it", id, status)
		}
		if spec.ConfigFile != "" {
			config, configErr := readJobConfig(spec.ConfigFile)
			if configErr != nil {
				return configErr
			}
			newSpec, makeErr := makeSpec(id, append([]string{config.program}, config.args...), config.cwd, config.stdout, config.stderr, config.env, paths)
			if makeErr != nil {
				return fmt.Errorf("validate config %q: %w", config.path, makeErr)
			}
			newSpec.ConfigFile = config.path
			spec = newSpec
		} else {
			if strings.TrimSpace(spec.Program) == "" {
				return fmt.Errorf("registered job %q has no saved program", id)
			}
			if err := refreshSpecIdentity(&spec); err != nil {
				return err
			}
		}
		removeOnFailure = false
	} else {
		paths, err = prepareJobLocked(store, id, false)
		if err != nil {
			return err
		}
		spec, err = makeSpec(id, command, *cwd, *stdout, *stderr, env, paths)
		if err != nil {
			if cleanupErr := store.Delete(id); cleanupErr != nil {
				return fmt.Errorf("%w; clean up job directory: %v", err, cleanupErr)
			}
			return err
		}
		spec.ConfigFile = config.path
	}
	st, err := launchSpecLocked(store, paths, spec, removeOnFailure, nil)
	if err != nil {
		return err
	}
	if *jsonOutput {
		st.Token = ""
		return printJSON(st)
	}
	if st.Status == model.StatusExited {
		fmt.Printf("job %s completed (exit code 0)\n", st.ID)
	} else {
		fmt.Printf("started job %s (pid %d, target pid %d)\n", st.ID, st.Supervisor.PID, st.Target.PID)
	}
	fmt.Printf("stdout: %s\nstderr: %s\n", spec.Stdout, spec.Stderr)
	return nil
}

func refreshSpecIdentity(spec *model.Spec) error {
	token, err := randomToken()
	if err != nil {
		return err
	}
	instance, err := randomToken()
	if err != nil {
		return err
	}
	spec.Token = token
	spec.InstanceID = instance
	spec.JobName = `Local\runinbg-job-` + instance[:16]
	spec.CreatedAt = model.Now()
	return nil
}

func makeSpec(id string, command []string, cwd, stdout, stderr string, env envValues, paths state.JobPaths) (model.Spec, error) {
	workingDir := cwd
	if workingDir == "" {
		var err error
		workingDir, err = os.Getwd()
		if err != nil {
			return model.Spec{}, err
		}
	}
	workingDir, err := filepath.Abs(workingDir)
	if err != nil {
		return model.Spec{}, fmt.Errorf("resolve working directory: %w", err)
	}
	info, err := os.Stat(workingDir)
	if err != nil {
		return model.Spec{}, fmt.Errorf("working directory %q: %w", workingDir, err)
	}
	if !info.IsDir() {
		return model.Spec{}, fmt.Errorf("working directory %q is not a directory", workingDir)
	}

	program, err := resolveProgram(command[0], workingDir)
	if err != nil {
		return model.Spec{}, err
	}
	extension := strings.ToLower(filepath.Ext(program))
	if extension == ".bat" || extension == ".cmd" {
		return model.Spec{}, fmt.Errorf("%q is a shell batch file; invoke cmd.exe /d /s /c explicitly", program)
	}

	stdoutPath := paths.Stdout
	if stdout != "" {
		stdoutPath, err = absolutePath(stdout)
		if err != nil {
			return model.Spec{}, fmt.Errorf("resolve stdout path: %w", err)
		}
	}
	stderrPath := paths.Stderr
	if stderr != "" {
		stderrPath, err = absolutePath(stderr)
		if err != nil {
			return model.Spec{}, fmt.Errorf("resolve stderr path: %w", err)
		}
	}
	for _, path := range []string{stdoutPath, stderrPath} {
		if err := ensureLogParent(path); err != nil {
			return model.Spec{}, err
		}
		for _, managed := range []string{paths.Spec, paths.State, paths.Events, paths.Lock, paths.SupLog, paths.Control} {
			if samePath(path, managed) {
				return model.Spec{}, fmt.Errorf("log path %q conflicts with managed state file %q", path, managed)
			}
		}
	}
	token, err := randomToken()
	if err != nil {
		return model.Spec{}, err
	}
	instance, err := randomToken()
	if err != nil {
		return model.Spec{}, err
	}
	return model.Spec{
		SchemaVersion: model.SchemaVersion,
		ID:            id,
		Token:         token,
		Program:       program,
		Args:          append([]string(nil), command[1:]...),
		WorkingDir:    workingDir,
		Env:           env,
		Stdout:        stdoutPath,
		Stderr:        stderrPath,
		CreatedAt:     model.Now(),
		JobName:       `Local\runinbg-job-` + instance[:16],
		InstanceID:    instance,
	}, nil
}

func launchSpecLocked(store *state.Store, paths state.JobPaths, spec model.Spec, removeOnFailure bool, previous *model.Spec) (result model.State, resultErr error) {
	var process *windowsapi.Process
	defer func() {
		if process != nil {
			_ = process.Close()
		}
	}()
	if removeOnFailure {
		defer func() {
			if resultErr == nil {
				return
			}
			if process != nil {
				_, exited, waitErr := process.Wait(0)
				if waitErr != nil {
					resultErr = fmt.Errorf("%w; check supervisor before cleanup: %v", resultErr, waitErr)
					return
				}
				if !exited {
					if terminateErr := process.Terminate(1); terminateErr != nil {
						resultErr = fmt.Errorf("%w; terminate supervisor before cleanup: %v", resultErr, terminateErr)
						return
					}
					_, exited, waitErr = process.Wait(5 * time.Second)
					if waitErr != nil || !exited {
						resultErr = fmt.Errorf("%w; supervisor did not exit before cleanup: exited=%t error=%v", resultErr, exited, waitErr)
						return
					}
				}
			}
			for _, log := range []struct{ name, path string }{
				{"stdout", spec.Stdout},
				{"stderr", spec.Stderr},
				{"supervisor", paths.SupLog},
			} {
				data, readErr := os.ReadFile(log.path)
				if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
					resultErr = fmt.Errorf("%w; read %s log: %v", resultErr, log.name, readErr)
				} else if len(data) > 0 {
					fmt.Fprintf(os.Stderr, "%s log (%s):\n%s\n", log.name, log.path, data)
				}
			}
			if cleanupErr := store.Delete(spec.ID); cleanupErr != nil {
				resultErr = fmt.Errorf("%w; remove failed job directory: %v", resultErr, cleanupErr)
			}
		}()
	}

	now := model.Now()
	st := model.State{
		SchemaVersion: model.SchemaVersion,
		ID:            spec.ID,
		InstanceID:    spec.InstanceID,
		Token:         spec.Token,
		Status:        model.StatusStarting,
		UpdatedAt:     now,
	}
	if previous != nil {
		defer func() {
			if resultErr == nil {
				return
			}
			if process != nil {
				_, exited, err := process.Wait(0)
				if err != nil {
					resultErr = fmt.Errorf("%w; inspect failed supervisor: %v", resultErr, err)
					return
				}
				if !exited {
					if err := process.Terminate(1); err != nil {
						resultErr = fmt.Errorf("%w; terminate failed supervisor: %v", resultErr, err)
						return
					}
					_, exited, err = process.Wait(5 * time.Second)
					if err != nil || !exited {
						resultErr = fmt.Errorf("%w; wait for failed supervisor: exited=%t error=%v", resultErr, exited, err)
						return
					}
				}
			}
			var failed model.State
			if err := state.ReadJSON(paths.State, &failed); err != nil {
				resultErr = fmt.Errorf("%w; read failed launch state: %v", resultErr, err)
				failed = st
			} else if failed.ID != spec.ID {
				resultErr = fmt.Errorf("%w; failed launch state identity mismatch", resultErr)
				failed = st
			}
			failed.Status = model.StatusFailed
			failed.Error = resultErr.Error()
			failed.FinishedAt = model.Now()
			failed.UpdatedAt = failed.FinishedAt
			if err := state.WriteJSON(paths.State, &failed); err != nil {
				resultErr = fmt.Errorf("%w; persist failed state: %v", resultErr, err)
			}
			if err := state.WriteJSON(paths.Spec, previous); err != nil {
				resultErr = fmt.Errorf("%w; restore previous job configuration: %v", resultErr, err)
			}
		}()
	}
	if err := state.WriteJSON(paths.Spec, &spec); err != nil {
		return st, err
	}
	if err := state.WriteJSON(paths.State, &st); err != nil {
		return st, err
	}
	_ = state.AppendEvent(paths, model.Event{Level: "info", Action: "launch-requested", InstanceID: spec.InstanceID})

	executable, err := os.Executable()
	if err != nil {
		return st, fmt.Errorf("locate runinbg executable: %w", err)
	}
	supLog, err := os.OpenFile(paths.SupLog, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return st, fmt.Errorf("open supervisor log: %w", err)
	}
	process, err = windowsapi.StartDetached(windowsapi.StartOptions{
		Program: executable,
		Args:    []string{"__supervise", "--spec", paths.Spec},
		Dir:     filepath.Dir(executable),
		StdOut:  supLog,
		StdErr:  supLog,
	}, false)
	_ = supLog.Close()
	if err != nil {
		st.Status = model.StatusFailed
		st.Error = err.Error()
		st.FinishedAt = model.Now()
		_ = state.WriteJSON(paths.State, &st)
		return st, err
	}
	st.Supervisor = model.ProcessIdentity{
		PID:        process.PID,
		CreatedAt:  process.CreationAt,
		Executable: executable,
	}
	candidate, waitErr := waitForStartup(paths.State, spec.InstanceID, process.Wait, startupObservation, 10*time.Second)
	if !errors.Is(waitErr, errStartupTimeout) {
		return candidate, waitErr
	}
	if err := process.Terminate(1); err != nil {
		return st, fmt.Errorf("terminate supervisor after readiness timeout: %w", err)
	}
	if _, exited, err := process.Wait(5 * time.Second); err != nil || !exited {
		return st, fmt.Errorf("wait for supervisor after readiness timeout: exited=%t: %v", exited, err)
	}
	st.Status = model.StatusFailed
	st.Error = errStartupTimeout.Error()
	st.FinishedAt = model.Now()
	if err := state.WriteJSON(paths.State, &st); err != nil {
		return st, fmt.Errorf("%w; persist failed state: %v", errStartupTimeout, err)
	}
	return st, errStartupTimeout
}

func waitForStartup(statePath, instance string, wait func(time.Duration) (uint32, bool, error), observation, timeout time.Duration) (model.State, error) {
	deadline := time.Now().Add(timeout)
	var runningSince time.Time
	for !runningSince.IsZero() || time.Now().Before(deadline) {
		_, exited, waitErr := wait(0)
		if waitErr != nil {
			return model.State{}, fmt.Errorf("wait for supervisor: %w", waitErr)
		}
		var candidate model.State
		if err := state.ReadJSON(statePath, &candidate); err != nil {
			return candidate, fmt.Errorf("read startup state: %w", err)
		}
		if candidate.InstanceID == instance {
			switch candidate.Status {
			case model.StatusRunning:
				if !exited && runningSince.IsZero() {
					runningSince = time.Now()
				}
				if !exited && time.Since(runningSince) >= observation {
					return candidate, nil
				}
			case model.StatusExited:
				if candidate.ExitCode == nil {
					return candidate, errors.New("target exited during startup without an exit code")
				}
				if *candidate.ExitCode == 0 {
					return candidate, nil
				}
				return candidate, fmt.Errorf("target exited during startup with code %d", *candidate.ExitCode)
			case model.StatusFailed:
				return candidate, fmt.Errorf("supervisor failed: %s", candidate.Error)
			}
		}
		if exited {
			if candidate.Error != "" {
				return candidate, fmt.Errorf("supervisor exited before target was ready: %s", candidate.Error)
			}
			return candidate, errors.New("supervisor exited before target was ready")
		}
		time.Sleep(50 * time.Millisecond)
	}
	return model.State{}, errStartupTimeout
}

func prepareJob(store *state.Store, id string, replace bool) (state.JobPaths, error) {
	if err := state.ValidateID(id); err != nil {
		return state.JobPaths{}, err
	}
	paths := store.Paths(id)
	lock, err := state.AcquireLock(paths.Lock)
	if err != nil {
		return paths, err
	}
	defer lock.Release()
	return prepareJobLocked(store, id, replace)
}

func prepareJobLocked(store *state.Store, id string, replace bool) (state.JobPaths, error) {
	paths, err := store.EnsureJobDir(id)
	if err != nil {
		return paths, err
	}
	_, oldState, _, err := store.Load(id)
	if err == nil {
		active := effectiveStatus(oldState)
		if isActive(active) && oldState.InstanceID != "" {
			return paths, fmt.Errorf("job %q is %s; stop or delete it first", id, active)
		}
		if !replace {
			return paths, fmt.Errorf("job %q already exists with status %s; use restart or delete", id, active)
		}
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return paths, fmt.Errorf("existing job %q has invalid state and must be inspected or deleted: %w", id, err)
	}
	if err != nil {
		_, specErr := os.Stat(paths.Spec)
		_, stateErr := os.Stat(paths.State)
		if specErr == nil || stateErr == nil {
			return paths, fmt.Errorf("job %q is incomplete; inspect or delete it before starting again", id)
		}
		entries, readErr := os.ReadDir(paths.Dir)
		if readErr != nil {
			return paths, readErr
		}
		for _, entry := range entries {
			if entry.Name() != "job.lock" {
				return paths, fmt.Errorf("job %q directory is not empty; inspect it before starting", id)
			}
		}
	}
	return paths, nil
}

func runList(args []string) error {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	jsonOutput := fs.Bool("json", false, "")
	if err := fs.Parse(args); err != nil {
		return err
	}
	store, err := defaultStore()
	if err != nil {
		return err
	}
	ids, err := store.ListIDs()
	if err != nil {
		return err
	}
	type row struct {
		JobID     string       `json:"jobId"`
		Status    model.Status `json:"status"`
		UpdatedAt time.Time    `json:"updatedAt"`
		TargetPID uint32       `json:"targetPid,omitempty"`
		Error     string       `json:"error,omitempty"`
	}
	rows := make([]row, 0, len(ids))
	for _, id := range ids {
		_, st, _, err := store.Load(id)
		if err != nil {
			rows = append(rows, row{JobID: id, Status: model.StatusFailed, Error: err.Error()})
			continue
		}
		rows = append(rows, row{
			JobID:     id,
			Status:    effectiveStatus(st),
			UpdatedAt: st.UpdatedAt,
			TargetPID: st.Target.PID,
			Error:     st.Error,
		})
	}
	if *jsonOutput {
		return printJSON(rows)
	}
	fmt.Printf("%-24s %-12s %-18s %s\n", "JOB", "STATUS", "TARGET PID", "UPDATED (UTC)")
	for _, item := range rows {
		pid := "-"
		if item.TargetPID != 0 {
			pid = strconv.FormatUint(uint64(item.TargetPID), 10)
		}
		fmt.Printf("%-24s %-12s %-18s %s\n", item.JobID, item.Status, pid, item.UpdatedAt.UTC().Format(time.RFC3339))
	}
	return nil
}

func runStatus(args []string) error {
	id, jsonOutput, err := parseOneJob(args, "status")
	if err != nil {
		return err
	}
	store, err := defaultStore()
	if err != nil {
		return err
	}
	_, st, _, err := store.Load(id)
	if err != nil {
		return err
	}
	st.Status = effectiveStatus(st)
	st.Token = ""
	if jsonOutput {
		return printJSON(st)
	}
	data, _ := json.MarshalIndent(st, "", "  ")
	fmt.Println(string(data))
	return nil
}

func runStop(args []string) error {
	id, timeout, err := parseLifecycleArgs(args, "stop")
	if err != nil {
		return err
	}
	store, err := defaultStore()
	if err != nil {
		return err
	}
	return stopJob(store, id, timeout)
}

func stopJob(store *state.Store, id string, timeout time.Duration) error {
	if err := state.ValidateID(id); err != nil {
		return err
	}
	paths := store.Paths(id)
	if _, err := os.Stat(paths.Dir); errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("job %s does not exist", id)
	} else if err != nil {
		return fmt.Errorf("inspect job %s: %w", id, err)
	}
	lock, err := state.AcquireLock(paths.Lock)
	if err != nil {
		return err
	}
	defer lock.Release()
	return stopJobLocked(store, id, timeout)
}

func stopJobLocked(store *state.Store, id string, timeout time.Duration) error {
	paths := store.Paths(id)
	_, st, _, err := store.Load(id)
	if err != nil {
		if _, statErr := os.Stat(paths.Dir); errors.Is(statErr, os.ErrNotExist) {
			return fmt.Errorf("job %s does not exist", id)
		}
		return err
	}
	status := st.Status
	if !isActive(status) {
		fmt.Printf("job %s is already %s\n", id, status)
		return nil
	}
	deadline := time.Now().Add(timeout)
	var response model.ControlResponse
	var requestErr error
	requestSent := false
	for time.Now().Before(deadline) {
		current := st
		if err := state.ReadJSON(paths.State, &current); err != nil {
			return fmt.Errorf("read job state while stopping: %w", err)
		}
		if !isActive(current.Status) {
			fmt.Printf("job %s is already %s\n", id, current.Status)
			return nil
		}
		if current.ControlAddr == "" {
			time.Sleep(50 * time.Millisecond)
			continue
		}
		perRequest := time.Until(deadline)
		if perRequest > 2*time.Second {
			perRequest = 2 * time.Second
		}
		response, requestErr = control.Request(current.ControlAddr, current.Token, "stop", perRequest)
		if requestErr == nil {
			requestSent = true
			break
		}
		alive, _, inspectErr := windowsapi.InspectProcess(current.Supervisor)
		if inspectErr != nil {
			return fmt.Errorf("inspect supervisor while stopping: %w", inspectErr)
		}
		if !alive {
			if err := state.ReadJSON(paths.State, &current); err != nil {
				return fmt.Errorf("read job state while stopping: %w", err)
			}
			if !isActive(current.Status) {
				fmt.Printf("job %s is already %s\n", id, current.Status)
				return nil
			}
			return fmt.Errorf("job %q supervisor is no longer alive; status is interrupted", id)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !requestSent {
		if requestErr != nil {
			return fmt.Errorf("send stop request: %w", requestErr)
		}
		return fmt.Errorf("timed out waiting %s for job %q control endpoint", timeout, id)
	}
	if requestErr != nil {
		return fmt.Errorf("send stop request: %w", requestErr)
	}
	if !response.OK {
		return fmt.Errorf("stop rejected: %s", response.Message)
	}
	for time.Now().Before(deadline) {
		var current model.State
		if state.ReadJSON(paths.State, &current) == nil && !isActive(current.Status) {
			fmt.Printf("stopped job %s (%s)\n", id, current.Status)
			return nil
		}
		alive, _, inspectErr := windowsapi.InspectProcess(st.Supervisor)
		if inspectErr == nil && !alive {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("timed out waiting %s for job %q to stop", timeout, id)
}

func runRestart(args []string) error {
	id, timeout, err := parseRestartArgs(args)
	if err != nil {
		return err
	}
	store, err := defaultStore()
	if err != nil {
		return err
	}
	if err := state.ValidateID(id); err != nil {
		return err
	}
	paths := store.Paths(id)
	lock, err := state.AcquireLock(paths.Lock)
	if err != nil {
		return err
	}
	defer lock.Release()
	spec, oldState, paths, err := store.Load(id)
	if err != nil {
		return err
	}
	previous := spec
	reloaded := false
	if spec.ConfigFile != "" {
		config, configErr := readJobConfig(spec.ConfigFile)
		if configErr != nil {
			return configErr
		}
		newSpec, makeErr := makeSpec(id, append([]string{config.program}, config.args...), config.cwd, config.stdout, config.stderr, config.env, paths)
		if makeErr != nil {
			return fmt.Errorf("validate config %q: %w", config.path, makeErr)
		}
		newSpec.ConfigFile = config.path
		spec = newSpec
		reloaded = true
	}
	if isActive(effectiveStatus(oldState)) {
		if err := stopJobLocked(store, id, timeout); err != nil {
			return err
		}
	}
	if !reloaded {
		if err := refreshSpecIdentity(&spec); err != nil {
			return err
		}
	}
	var restore *model.Spec
	if reloaded {
		restore = &previous
	}
	st, err := launchSpecLocked(store, paths, spec, false, restore)
	if err != nil {
		return err
	}
	if st.Status == model.StatusExited {
		fmt.Printf("job %s completed (exit code 0)\n", st.ID)
	} else {
		fmt.Printf("restarted job %s (pid %d, target pid %d)\n", st.ID, st.Supervisor.PID, st.Target.PID)
	}
	return nil
}

func runDelete(args []string) error {
	id, _, err := parseOneJobWithNoFlags(args, "delete")
	if err != nil {
		return err
	}
	if err := state.ValidateID(id); err != nil {
		return err
	}
	store, err := defaultStore()
	if err != nil {
		return err
	}
	paths := store.Paths(id)
	lock, err := state.AcquireLock(paths.Lock)
	if err != nil {
		return err
	}
	_, st, _, err := store.Load(id)
	if err != nil {
		_ = lock.Release()
		return err
	}
	if isActive(effectiveStatus(st)) {
		_ = lock.Release()
		return fmt.Errorf("job %q is still active; stop it before delete", id)
	}
	defer lock.Release()
	if err := store.Delete(id); err != nil {
		return err
	}
	fmt.Printf("deleted job %s\n", id)
	return nil
}

func runLogs(args []string) error {
	id, stream, lines, follow, err := parseLogsArgs(args)
	if err != nil {
		return err
	}
	store, err := defaultStore()
	if err != nil {
		return err
	}
	spec, _, _, err := store.Load(id)
	if err != nil {
		return err
	}
	path := spec.Stdout
	if stream == "stderr" {
		path = spec.Stderr
	}
	if follow {
		return followFile(path, id, store, lines)
	}
	return printTail(path, os.Stdout, lines)
}

func parseLogsArgs(args []string) (id, stream string, lines int, follow bool, err error) {
	if len(args) == 0 {
		return "", "", 0, false, errors.New("logs requires a job id")
	}
	id = args[0]
	fs := flag.NewFlagSet("logs", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	streamPtr := fs.String("stream", "stdout", "")
	linesPtr := fs.Int("lines", 100, "")
	followPtr := fs.Bool("follow", false, "")
	if err := fs.Parse(args[1:]); err != nil {
		return "", "", 0, false, err
	}
	if *streamPtr != "stdout" && *streamPtr != "stderr" {
		return "", "", 0, false, errors.New("--stream must be stdout or stderr")
	}
	if *linesPtr < 0 {
		return "", "", 0, false, errors.New("--lines cannot be negative")
	}
	return id, *streamPtr, *linesPtr, *followPtr, nil
}

func printTail(path string, writer io.Writer, lines int) error {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	data, _, err := tailFromFile(f, lines)
	if err != nil {
		return err
	}
	_, err = writer.Write(data)
	return err
}

func followFile(path, id string, store *state.Store, lines int) error {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("log %s does not exist yet", path)
	}
	if err != nil {
		return err
	}
	defer f.Close()
	data, offset, err := tailFromFile(f, lines)
	if err != nil {
		return err
	}
	if _, err := os.Stdout.Write(data); err != nil {
		return err
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return err
	}
	reader := bufio.NewReader(f)
	emptySince := time.Now()
	for {
		line, readErr := reader.ReadString('\n')
		if len(line) != 0 {
			fmt.Print(line)
			emptySince = time.Now()
		}
		if readErr == nil {
			continue
		}
		_, st, _, loadErr := store.Load(id)
		if loadErr == nil && !isActive(effectiveStatus(st)) && time.Since(emptySince) >= 250*time.Millisecond {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func tailFromFile(file *os.File, lines int) ([]byte, int64, error) {
	info, err := file.Stat()
	if err != nil {
		return nil, 0, err
	}
	initialSize := info.Size()
	if lines <= 0 || initialSize == 0 {
		return nil, initialSize, nil
	}
	const blockSize = 32 * 1024
	offset := initialSize
	var data []byte
	for offset > 0 {
		size := int64(blockSize)
		if offset < size {
			size = offset
		}
		offset -= size
		chunk := make([]byte, size)
		read, err := file.ReadAt(chunk, offset)
		if err != nil && err != io.EOF {
			return nil, 0, err
		}
		data = append(chunk[:read], data...)
		if bytes.Count(data, []byte{'\n'}) >= lines {
			break
		}
	}
	return selectLastLines(data, lines), initialSize, nil
}

func selectLastLines(data []byte, lines int) []byte {
	if len(data) == 0 || lines <= 0 {
		return nil
	}
	trailingNewline := data[len(data)-1] == '\n'
	segments := bytes.Split(data, []byte{'\n'})
	if trailingNewline {
		segments = segments[:len(segments)-1]
	}
	if len(segments) > lines {
		segments = segments[len(segments)-lines:]
	}
	result := bytes.Join(segments, []byte{'\n'})
	if trailingNewline {
		result = append(result, '\n')
	}
	return result
}

func parseOneJob(args []string, command string) (string, bool, error) {
	if len(args) == 0 {
		return "", false, fmt.Errorf("%s requires a job id", command)
	}
	id := args[0]
	fs := flag.NewFlagSet(command, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	jsonOutput := fs.Bool("json", false, "")
	if err := fs.Parse(args[1:]); err != nil {
		return "", false, err
	}
	return id, *jsonOutput, nil
}

func parseLifecycleArgs(args []string, command string) (string, time.Duration, error) {
	if len(args) == 0 {
		return "", 0, fmt.Errorf("%s requires a job id", command)
	}
	id := args[0]
	fs := flag.NewFlagSet(command, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	timeout := fs.Duration("timeout", 10*time.Second, "")
	if err := fs.Parse(args[1:]); err != nil {
		return "", 0, err
	}
	if *timeout <= 0 {
		return "", 0, errors.New("--timeout must be positive")
	}
	return id, *timeout, nil
}

func parseRestartArgs(args []string) (string, time.Duration, error) {
	if len(args) == 0 {
		return "", 0, errors.New("restart requires a job id")
	}
	fs := flag.NewFlagSet("restart", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	timeout := fs.Duration("timeout", 10*time.Second, "")
	if err := fs.Parse(args[1:]); err != nil {
		return "", 0, err
	}
	if len(fs.Args()) != 0 {
		return "", 0, fmt.Errorf("unexpected restart argument %q", fs.Args()[0])
	}
	if *timeout <= 0 {
		return "", 0, errors.New("--timeout must be positive")
	}
	return args[0], *timeout, nil
}

func parseOneJobWithNoFlags(args []string, command string) (string, bool, error) {
	if len(args) != 1 {
		return "", false, fmt.Errorf("%s requires exactly one job id", command)
	}
	return args[0], false, nil
}

func defaultStore() (*state.Store, error) {
	root := os.Getenv("RUNINBG_HOME")
	if root == "" {
		local, err := os.UserCacheDir()
		if err != nil || local == "" {
			return nil, fmt.Errorf("resolve user cache directory: %w", err)
		}
		root = filepath.Join(local, "runinbg")
	}
	return state.New(root)
}

func effectiveStatus(st model.State) model.Status {
	if !isActive(st.Status) {
		return st.Status
	}
	if st.ControlAddr != "" && st.Token != "" {
		response, err := control.Request(st.ControlAddr, st.Token, "status", 750*time.Millisecond)
		if err == nil && response.OK && isActive(response.Status) {
			return response.Status
		}
	}
	alive, _, err := windowsapi.InspectProcess(st.Supervisor)
	if err != nil {
		return model.StatusFailed
	}
	if !alive {
		return model.StatusInterrupted
	}
	return st.Status
}

func isActive(status model.Status) bool {
	return status == model.StatusStarting || status == model.StatusRunning || status == model.StatusStopping
}

func resolveProgram(program, cwd string) (string, error) {
	if filepath.IsAbs(program) {
		return validateProgram(program)
	}
	if strings.ContainsAny(program, `\/`) {
		return validateProgram(filepath.Join(cwd, program))
	}
	if path := filepath.Join(cwd, program); path != "" {
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return validateProgram(path)
		}
	}
	found, err := exec.LookPath(program)
	if err != nil {
		return "", fmt.Errorf("resolve program %q: %w", program, err)
	}
	return validateProgram(found)
}

func validateProgram(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(absolute)
	if err != nil {
		return "", fmt.Errorf("program %q: %w", absolute, err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("program %q is a directory", absolute)
	}
	return absolute, nil
}

func ensureLogParent(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create log directory for %s: %w", path, err)
	}
	return nil
}

func absolutePath(path string) (string, error) {
	return filepath.Abs(path)
}

func samePath(left, right string) bool {
	leftAbs, leftErr := filepath.Abs(left)
	rightAbs, rightErr := filepath.Abs(right)
	if leftErr != nil || rightErr != nil {
		return false
	}
	return strings.EqualFold(filepath.Clean(leftAbs), filepath.Clean(rightAbs))
}

func randomToken() (string, error) {
	data := make([]byte, 32)
	if _, err := rand.Read(data); err != nil {
		return "", fmt.Errorf("generate security token: %w", err)
	}
	return hex.EncodeToString(data), nil
}

func splitStartArgs(args []string) (options, command []string, err error) {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		name, isOption := strings.CutPrefix(arg, "--")
		if !isOption {
			name, isOption = strings.CutPrefix(arg, "-")
		}
		if isOption {
			inline := false
			if before, _, found := strings.Cut(name, "="); found {
				name = before
				inline = true
			}
			switch name {
			case "json":
			case "cwd", "stdout", "stderr", "env", "conf":
				if !inline {
					if i+1 >= len(args) {
						return nil, nil, fmt.Errorf("start option %s requires a value", arg)
					}
					i++
				}
			default:
				return nil, nil, fmt.Errorf("unknown runinbg start option %q; target options belong after the program", arg)
			}
			continue
		}

		return args[:i], args[i:], nil
	}
	return args, nil, nil
}

func printJSON(value any) error {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}
