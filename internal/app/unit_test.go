package app

import (
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"runinbg/internal/control"
	"runinbg/internal/model"
	"runinbg/internal/state"
)

func TestSplitStartArgsWithoutSeparator(t *testing.T) {
	options, command, err := splitStartArgs([]string{"ping.exe", "-t", "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(options) != 0 {
		t.Fatalf("options = %q", options)
	}
	if got, want := strings.Join(command, "\x00"), "ping.exe\x00-t\x00127.0.0.1"; got != want {
		t.Fatalf("command = %q, want %q", got, want)
	}
}

func TestSplitStartArgsStopsParsingAtProgram(t *testing.T) {
	options, command, err := splitStartArgs([]string{
		"--cwd", "D:\\work",
		"--env=MODE=dev",
		"python.exe", "worker.py", "--", "--cwd", "target-value",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(options, "\x00"), "--cwd\x00D:\\work\x00--env=MODE=dev"; got != want {
		t.Fatalf("options = %q, want %q", got, want)
	}
	if got, want := strings.Join(command, "\x00"), "python.exe\x00worker.py\x00--\x00--cwd\x00target-value"; got != want {
		t.Fatalf("command = %q, want %q", got, want)
	}
}

func TestSplitStartArgsRejectsSeparatorBeforeProgram(t *testing.T) {
	for _, args := range [][]string{{"--", "worker.exe"}, {"--cwd", "D:\\work", "--", "-tool.exe"}, {"--"}} {
		if _, _, err := splitStartArgs(args); err == nil || !strings.Contains(err.Error(), `unknown runinbg start option "--"`) {
			t.Fatalf("splitStartArgs(%q) error = %v", args, err)
		}
	}
}

func TestSplitStartArgsRejectsUnknownOptionBeforeProgram(t *testing.T) {
	_, _, err := splitStartArgs([]string{"--rettye", "worker.exe"})
	if err == nil {
		t.Fatal("unknown option was accepted")
	}
}

func TestConfigEnvironmentInterpolation(t *testing.T) {
	t.Setenv("RUNINBG_TEST_VALUE", "hello")
	t.Setenv("RUNINBG_TEST_EMPTY", "")
	t.Setenv("RUNINBG_TEST_UNSET_24601", "")
	if err := os.Unsetenv("RUNINBG_TEST_UNSET_24601"); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		input string
		want  string
		fail  bool
	}{
		{`${RUNINBG_TEST_VALUE} {$RUNINBG_TEST_VALUE}`, "hello hello", false},
		{`${RUNINBG_TEST_EMPTY:-default value}`, "default value", false},
		{`{$RUNINBG_TEST_UNSET_24601:-default value}`, "default value", false},
		{`${RUNINBG_TEST_EMPTY}`, "", false},
		{`$${RUNINBG_TEST_VALUE} {$$RUNINBG_TEST_VALUE}`, `${RUNINBG_TEST_VALUE} {$RUNINBG_TEST_VALUE}`, false},
		{`${RUNINBG_TEST_UNSET_24601}`, "", true},
		{`${BAD-NAME}`, "", true},
		{`${RUNINBG_TEST_VALUE`, "", true},
		{`${RUNINBG_TEST_VALUE:-${OTHER}}`, "", true},
	} {
		got, err := expandConfigEnv(tt.input)
		if (err != nil) != tt.fail || (!tt.fail && got != tt.want) {
			t.Errorf("expandConfigEnv(%q) = %q, %v; want %q, fail=%t", tt.input, got, err, tt.want, tt.fail)
		}
	}
}

func TestReadJobConfigValidation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "job.yaml")
	t.Setenv("RUNINBG_TEST_CONFIG", "expanded")
	t.Setenv("RUNINBG_TEST_UNSET_24601", "")
	if err := os.Unsetenv("RUNINBG_TEST_UNSET_24601"); err != nil {
		t.Fatal(err)
	}
	valid := "program: './bin/worker.exe'\nargs: ['a b', '--conf']\ncwd: work\nstdout: logs/out.log\nstderr: logs/err.log\nenv:\n  MODE: '${RUNINBG_TEST_CONFIG}'\n"
	if err := os.WriteFile(path, []byte(valid), 0o600); err != nil {
		t.Fatal(err)
	}
	config, err := readJobConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	if config.path != path || config.program != filepath.Join(dir, "bin", "worker.exe") ||
		config.cwd != filepath.Join(dir, "work") || config.stdout != filepath.Join(dir, "logs", "out.log") ||
		config.stderr != filepath.Join(dir, "logs", "err.log") || config.env["MODE"] != "expanded" ||
		strings.Join(config.args, "|") != "a b|--conf" {
		t.Fatalf("unexpected config: %+v", config)
	}
	for _, input := range []string{
		"program: x\nunknown: value\n",
		"program: x\nprogram: y\n",
		"program: x\nargs: [1]\n",
		"program: x\nenv: {MODE: null}\n",
		"program: x\nenv: {MODE: one, mode: two}\n",
		"program: x\n---\nprogram: y\n",
		"program: ''\n",
		"program: x\nenv: {MODE: '${RUNINBG_TEST_UNSET_24601}'}\n",
	} {
		if err := os.WriteFile(path, []byte(input), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := readJobConfig(path); err == nil {
			t.Errorf("accepted invalid config %q", input)
		}
	}
}

func TestConfigStartArguments(t *testing.T) {
	options, command, err := splitStartArgs(nil)
	if err != nil || len(options) != 0 || len(command) != 0 {
		t.Fatalf("splitStartArgs(nil) = %q, %q, %v", options, command, err)
	}
	for _, args := range [][]string{
		{"--conf", "job.yaml"},
		{"--json", "--conf=job.yaml"},
	} {
		options, command, err := splitStartArgs(args)
		if err != nil || len(command) != 0 || len(options) != len(args) {
			t.Fatalf("splitStartArgs(%q) = %q, %q, %v", args, options, command, err)
		}
	}
	_, command, err = splitStartArgs([]string{"worker.exe", "--conf", "target.yaml"})
	if err != nil || strings.Join(command, "|") != "worker.exe|--conf|target.yaml" {
		t.Fatalf("target arguments = %q, %v", command, err)
	}
	if _, _, err := splitStartArgs([]string{"--conf"}); err == nil {
		t.Fatal("accepted --conf without a path")
	}
	if _, _, err := parseRestartArgs([]string{"job", "--conf", "other.yaml"}); err == nil {
		t.Fatal("restart accepted a --conf flag after its removal")
	}
	if id, timeout, err := parseRestartArgs([]string{"job", "--timeout", "5s"}); err != nil || id != "job" || timeout != 5*time.Second {
		t.Fatalf("parseRestartArgs(job --timeout 5s) = %q, %v, %v", id, timeout, err)
	}
}

func TestInvalidConfigReloadDoesNotStopJob(t *testing.T) {
	home, dir := t.TempDir(), t.TempDir()
	t.Setenv("RUNINBG_HOME", home)
	configPath := filepath.Join(dir, "job.yaml")
	store, err := state.New(home)
	if err != nil {
		t.Fatal(err)
	}
	paths, err := store.EnsureJobDir("running")
	if err != nil {
		t.Fatal(err)
	}
	spec := model.Spec{SchemaVersion: model.SchemaVersion, ID: "running", ConfigFile: configPath}
	running := model.State{ID: "running", InstanceID: "original", Status: model.StatusRunning}
	if err := state.WriteJSON(paths.Spec, &spec); err != nil {
		t.Fatal(err)
	}
	if err := state.WriteJSON(paths.State, &running); err != nil {
		t.Fatal(err)
	}
	for _, contents := range []string{"unknown: value\n", "program: './missing.exe'\n"} {
		if err := os.WriteFile(configPath, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := runRestart([]string{"running"}); err == nil {
			t.Fatalf("invalid reload unexpectedly succeeded: %q", contents)
		}
		gotSpec, gotState, _, err := store.Load("running")
		if err != nil || !reflect.DeepEqual(gotSpec, spec) || !reflect.DeepEqual(gotState, running) {
			t.Fatalf("invalid reload changed job: spec=%+v state=%+v error=%v", gotSpec, gotState, err)
		}
	}
	if err := os.Remove(configPath); err != nil {
		t.Fatal(err)
	}
	if err := runRestart([]string{"running"}); err == nil {
		t.Fatal("restart without a readable config file unexpectedly succeeded")
	}
	gotSpec, gotState, _, err := store.Load("running")
	if err != nil || !reflect.DeepEqual(gotSpec, spec) || !reflect.DeepEqual(gotState, running) {
		t.Fatalf("missing config changed job: spec=%+v state=%+v error=%v", gotSpec, gotState, err)
	}
}

func TestFailedConfigRestartRestoresPreviousSpec(t *testing.T) {
	home, dir := t.TempDir(), t.TempDir()
	t.Setenv("RUNINBG_HOME", home)
	configPath := filepath.Join(dir, "job.yaml")
	if err := os.WriteFile(filepath.Join(dir, "invalid.exe"), []byte("not an executable"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configPath, []byte("program: './invalid.exe'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := state.New(home)
	if err != nil {
		t.Fatal(err)
	}
	paths, err := store.EnsureJobDir("failed-reload")
	if err != nil {
		t.Fatal(err)
	}
	previous := model.Spec{
		SchemaVersion: model.SchemaVersion,
		ID:            "failed-reload",
		ConfigFile:    configPath,
		Program:       "previous.exe",
		Args:          []string{"original"},
	}
	stopped := make(chan struct{}, 1)
	server, err := control.Listen("test-token", func(request model.ControlRequest) model.ControlResponse {
		switch request.Action {
		case "status":
			return model.ControlResponse{OK: true, Status: model.StatusRunning}
		case "stop":
			exited := model.State{ID: previous.ID, Status: model.StatusExited}
			if err := state.WriteJSON(paths.State, &exited); err != nil {
				return model.ControlResponse{Message: err.Error()}
			}
			stopped <- struct{}{}
			return model.ControlResponse{OK: true}
		default:
			return model.ControlResponse{Message: "unexpected control request"}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	if err := state.WriteJSON(paths.Spec, &previous); err != nil {
		t.Fatal(err)
	}
	running := model.State{ID: previous.ID, Status: model.StatusRunning, ControlAddr: server.Addr(), Token: "test-token"}
	if err := state.WriteJSON(paths.State, &running); err != nil {
		t.Fatal(err)
	}
	if err := runRestart([]string{previous.ID}); err == nil {
		t.Fatal("restart with an invalid executable succeeded")
	}
	select {
	case <-stopped:
	default:
		t.Fatal("restart did not stop the running job")
	}
	got, failed, _, err := store.Load(previous.ID)
	if err != nil || !reflect.DeepEqual(got, previous) || failed.Status != model.StatusFailed || failed.Error == "" {
		t.Fatalf("failed reload: spec=%+v state=%+v error=%v", got, failed, err)
	}
}

func TestPrepareJobRejectsActiveDuplicate(t *testing.T) {
	store, err := state.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	paths, err := store.EnsureJobDir("duplicate")
	if err != nil {
		t.Fatal(err)
	}
	identity := model.ProcessIdentity{PID: uint32(os.Getpid())}
	spec := model.Spec{SchemaVersion: model.SchemaVersion, ID: "duplicate"}
	st := model.State{
		SchemaVersion: model.SchemaVersion,
		ID:            "duplicate",
		Status:        model.StatusRunning,
		Supervisor:    identity,
	}
	if err := state.WriteJSON(paths.Spec, &spec); err != nil {
		t.Fatal(err)
	}
	if err := state.WriteJSON(paths.State, &st); err != nil {
		t.Fatal(err)
	}
	paths, err = prepareJob(store, "duplicate", false)
	if err == nil {
		t.Fatalf("prepareJob(%q) unexpectedly succeeded", paths.Dir)
	}
}

func TestPrepareJobPreservesNonemptyUnregisteredDirectory(t *testing.T) {
	store, err := state.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	paths, err := store.EnsureJobDir("orphan")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(paths.Dir, "keep.txt")
	if err := os.WriteFile(file, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := prepareJob(store, "orphan", false); err == nil {
		t.Fatal("accepted a nonempty unregistered directory")
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "keep" {
		t.Fatalf("existing file changed: %q, %v", data, err)
	}
}

func TestResolveRelativeProgramFromWorkingDirectory(t *testing.T) {
	workingDir := t.TempDir()
	program := filepath.Join(workingDir, "worker.exe")
	if err := os.WriteFile(program, []byte("MZ"), 0o600); err != nil {
		t.Fatal(err)
	}
	resolved, err := resolveProgram(filepath.Join(".", "worker.exe"), workingDir)
	if err != nil {
		t.Fatal(err)
	}
	if resolved != program {
		t.Fatalf("resolved %q, want %q", resolved, program)
	}
}

func TestTailFromLargeFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "large.log")
	var content strings.Builder
	for i := 0; i < 10000; i++ {
		content.WriteString("line-")
		content.WriteString(strconv.Itoa(i))
		content.WriteByte('\n')
	}
	if err := os.WriteFile(path, []byte(content.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	tail, offset, err := tailFromFile(f, 3)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(tail), "line-9997\nline-9998\nline-9999\n"; got != want {
		t.Fatalf("tail = %q, want %q", got, want)
	}
	if offset != int64(content.Len()) {
		t.Fatalf("tail offset = %d, want %d", offset, content.Len())
	}
}

func TestWaitForStartup(t *testing.T) {
	tests := []struct {
		name       string
		exitCode   *uint32
		crash      bool
		wantStatus model.Status
		wantError  string
	}{
		{name: "running", wantStatus: model.StatusRunning},
		{name: "successful short job", exitCode: codePtr(0), wantStatus: model.StatusExited},
		{name: "failed short job", exitCode: codePtr(7), wantError: "code 7"},
		{name: "supervisor crash", crash: true, wantError: "supervisor exited before target was ready"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "state.json")
			st := model.State{ID: "test", InstanceID: "instance", Status: model.StatusRunning}
			if err := state.WriteJSON(path, &st); err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			wait := func(time.Duration) (uint32, bool, error) {
				if time.Since(start) >= 100*time.Millisecond {
					if tt.exitCode != nil && st.Status != model.StatusExited {
						st.Status = model.StatusExited
						st.ExitCode = tt.exitCode
						if err := state.WriteJSON(path, &st); err != nil {
							return 0, false, err
						}
					}
					return 0, tt.crash || tt.exitCode != nil, nil
				}
				return 0, false, nil
			}
			got, err := waitForStartup(path, "instance", wait, startupObservation, 3*time.Second)
			if tt.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantError) {
					t.Fatalf("error = %v, want %s", err, tt.wantError)
				}
				return
			}
			if err != nil || got.Status != tt.wantStatus {
				t.Fatalf("state = %+v, error = %v", got, err)
			}
			if tt.name == "running" && time.Since(start) < 2*time.Second {
				t.Fatal("running job was accepted before the 2-second observation")
			}
		})
	}
}

func codePtr(code uint32) *uint32 {
	return &code
}
