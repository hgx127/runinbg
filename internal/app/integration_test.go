package app

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"runinbg/internal/model"
	"runinbg/internal/state"
	"runinbg/internal/windowsapi"
)

func TestVersionCommand(t *testing.T) {
	_, cli, _ := testBinaries(t)
	output := runCLI(t, cli, t.TempDir(), "version")
	for _, want := range []string{"runinbg dev", "commit: unknown", "build date: unknown"} {
		if !strings.Contains(output, want) {
			t.Fatalf("version output %q missing %q", output, want)
		}
	}
	cmd := exec.Command(cli, "version", "extra")
	if err := cmd.Run(); err == nil {
		t.Fatal("version accepted an unexpected argument")
	}
}

func TestDetachedStartArgumentsAndStop(t *testing.T) {
	requireBreakawayHost(t)
	root, cli, helper := testBinaries(t)
	home := t.TempDir()
	record := filepath.Join(home, "arguments 中文.json")
	output := runCLI(t, cli, home, "start", "argument-test",
		"--cwd", root,
		helper, "loop",
		"--record", record,
		"plain", "hello world", `back\slash`, `quote"inside`, "中文参数",
	)
	if !strings.Contains(output, "started job argument-test") {
		t.Fatalf("unexpected start output: %s", output)
	}
	t.Cleanup(func() { _ = runCLIBestEffort(cli, home, "stop", "argument-test", "--timeout", "3s") })
	eventually(t, 5*time.Second, func() bool {
		_, err := os.Stat(record)
		return err == nil
	})
	data, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	want := []string{"--record", record, "plain", "hello world", `back\slash`, `quote"inside`, "中文参数"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("argv changed:\n got %q\nwant %q", got, want)
	}
	st := loadTestState(t, home, "argument-test")
	if st.Status != model.StatusRunning {
		t.Fatalf("status = %s", st.Status)
	}
	runCLI(t, cli, home, "stop", "argument-test", "--timeout", "5s")
	st = loadTestState(t, home, "argument-test")
	if st.Status != model.StatusExited || !st.Forced {
		t.Fatalf("final state = %s forced=%t", st.Status, st.Forced)
	}
}

func TestConfigStartAndRestart(t *testing.T) {
	requireBreakawayHost(t)
	_, cli, helper := testBinaries(t)
	home, configDir := t.TempDir(), t.TempDir()
	configPath := filepath.Join(configDir, "job.yaml")
	quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "''") + "'" }
	writeConfig := func(mode, label string) {
		t.Helper()
		content := fmt.Sprintf("program: %s\nargs: [loop, --record, record.json, %s]\nstdout: logs/out.log\nenv:\n  MODE: '${RUNINBG_INTEGRATION_MODE:-default}'\n", quote(helper), quote(label))
		if mode == "fail" {
			content = fmt.Sprintf("program: %s\nargs: [exit, 100ms, '7']\n", quote(helper))
		}
		if err := os.WriteFile(configPath, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("RUNINBG_INTEGRATION_MODE", "first")
	writeConfig("", "first")
	t.Cleanup(func() { _ = runCLIBestEffort(cli, home, "stop", "configured", "--timeout", "3s") })
	output := runCLI(t, cli, home, "start", "configured", "--conf", configPath, "--json")
	var started model.State
	if err := json.Unmarshal([]byte(output), &started); err != nil || started.ID != "configured" {
		t.Fatalf("start JSON = %q, %v", output, err)
	}
	store, err := state.New(home)
	if err != nil {
		t.Fatal(err)
	}
	loadSpec := func() model.Spec {
		t.Helper()
		spec, _, _, err := store.Load("configured")
		if err != nil {
			t.Fatal(err)
		}
		return spec
	}
	spec := loadSpec()
	if spec.ConfigFile != configPath || spec.WorkingDir != configDir || spec.Stdout != filepath.Join(configDir, "logs", "out.log") || spec.Env["MODE"] != "first" {
		t.Fatalf("initial spec = %+v", spec)
	}
	record := filepath.Join(configDir, "record.json")
	eventually(t, 3*time.Second, func() bool {
		data, err := os.ReadFile(record)
		return err == nil && strings.Contains(string(data), "first")
	})
	t.Setenv("RUNINBG_INTEGRATION_MODE", "second")
	writeConfig("", "second")
	runCLI(t, cli, home, "restart", "configured", "--conf", "--timeout", "5s")
	spec = loadSpec()
	if spec.Env["MODE"] != "second" || spec.Args[len(spec.Args)-1] != "second" {
		t.Fatalf("reloaded spec = %+v", spec)
	}
	if err := os.WriteFile(configPath, []byte("unknown: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := loadTestState(t, home, "configured")
	cmd := exec.Command(cli, "restart", "configured", "--conf")
	cmd.Env = append(os.Environ(), "RUNINBG_HOME="+home)
	if output, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("invalid reload succeeded: %s", output)
	}
	after := loadTestState(t, home, "configured")
	if after.InstanceID != before.InstanceID || effectiveStatus(after) != model.StatusRunning {
		t.Fatalf("invalid reload changed running job: before=%+v after=%+v", before, after)
	}
	runCLI(t, cli, home, "restart", "configured")
	if spec := loadSpec(); spec.Args[len(spec.Args)-1] != "second" || spec.Env["MODE"] != "second" {
		t.Fatalf("ordinary restart did not retain latest config: %+v", spec)
	}
	writeConfig("fail", "")
	cmd = exec.Command(cli, "restart", "configured", "--conf")
	cmd.Env = append(os.Environ(), "RUNINBG_HOME="+home)
	if output, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(output), "code 7") {
		t.Fatalf("failed reload error=%v output=%s", err, output)
	}
	if spec := loadSpec(); spec.Args[len(spec.Args)-1] != "second" || spec.Env["MODE"] != "second" {
		t.Fatalf("failed reload lost previous config: %+v", spec)
	}
	runCLI(t, cli, home, "restart", "configured")
	runCLI(t, cli, home, "stop", "configured", "--timeout", "5s")
	output = runCLI(t, cli, home, "start", "configured", "--json")
	var startedAgain model.State
	if err := json.Unmarshal([]byte(output), &startedAgain); err != nil || startedAgain.ID != "configured" ||
		effectiveStatus(startedAgain) != model.StatusRunning {
		t.Fatalf("start existing job JSON = %q, %v", output, err)
	}
	if spec := loadSpec(); spec.Args[len(spec.Args)-1] != "second" || spec.Env["MODE"] != "second" {
		t.Fatalf("start existing job did not reuse saved configuration: %+v", spec)
	}
}

func TestConfigStartRejectsMixedOptions(t *testing.T) {
	_, cli, helper := testBinaries(t)
	home := t.TempDir()
	for _, args := range [][]string{
		{"start", "mixed", "--conf", "missing.yaml", "--cwd", home},
		{"start", "mixed", "--conf", "missing.yaml", helper},
		{"start", "mixed", "--conf", "one.yaml", "--conf", "two.yaml"},
	} {
		cmd := exec.Command(cli, args...)
		cmd.Env = append(os.Environ(), "RUNINBG_HOME="+home)
		if output, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(output), "--conf") {
			t.Fatalf("mixed arguments %q: error=%v output=%s", args, err, output)
		}
		if _, err := os.Stat(filepath.Join(home, "jobs", "mixed")); !os.IsNotExist(err) {
			t.Fatalf("mixed arguments registered a job: %v", err)
		}
	}
}

func TestGitBashExitDoesNotStopJob(t *testing.T) {
	requireBreakawayHost(t)
	_, cli, _ := testBinaries(t)
	bash, err := exec.LookPath("bash.exe")
	if err != nil {
		t.Skip("bash.exe is not available")
	}
	home := t.TempDir()
	environment := os.Environ()
	environment = append(environment, "RUNINBG_HOME="+home, "MSYS_NO_PATHCONV=1")
	ping := filepath.Join(os.Getenv("SystemRoot"), "System32", "PING.EXE")
	command := quoteBash(cli) + " start bash-parent " + quoteBash(ping) +
		" -t 127.0.0.1; sleep 5"
	cmd := exec.Command(bash, "-lc", command)
	cmd.Env = environment
	var output strings.Builder
	cmd.Stdout = &output
	cmd.Stderr = &output
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = runCLIBestEffort(cli, home, "stop", "bash-parent", "--timeout", "3s")
	})
	eventually(t, 5*time.Second, func() bool {
		info, statErr := os.Stat(filepath.Join(home, "jobs", "bash-parent", "stdout.log"))
		return statErr == nil && info.Size() > 0
	})
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()

	stateAfter := loadTestState(t, home, "bash-parent")
	if effectiveStatus(stateAfter) != model.StatusRunning {
		t.Fatalf("job did not survive bash exit: %s", effectiveStatus(stateAfter))
	}
	before, err := os.Stat(filepath.Join(home, "jobs", "bash-parent", "stdout.log"))
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	after, err := os.Stat(filepath.Join(home, "jobs", "bash-parent", "stdout.log"))
	if err != nil {
		t.Fatal(err)
	}
	if after.Size() <= before.Size() {
		t.Fatalf("target stopped writing after bash exit: before=%d after=%d", before.Size(), after.Size())
	}
	runCLI(t, cli, home, "stop", "bash-parent", "--timeout", "5s")
}

func TestStopTerminatesCompleteProcessTree(t *testing.T) {
	requireBreakawayHost(t)
	_, cli, helper := testBinaries(t)
	home := t.TempDir()
	pidFile := filepath.Join(home, "child.pid")
	runCLI(t, cli, home, "start", "tree", helper, "tree", "--pid-file", pidFile)
	t.Cleanup(func() { _ = runCLIBestEffort(cli, home, "stop", "tree", "--timeout", "3s") })
	eventually(t, 5*time.Second, func() bool {
		_, err := os.Stat(pidFile)
		return err == nil
	})
	data, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 32)
	if err != nil {
		t.Fatal(err)
	}
	identity := model.ProcessIdentity{PID: uint32(pid)}
	alive, _, err := windowsapi.InspectProcess(identity)
	if err != nil || !alive {
		t.Fatalf("child not alive before stop: alive=%t err=%v", alive, err)
	}
	runCLI(t, cli, home, "stop", "tree", "--timeout", "5s")
	eventually(t, 3*time.Second, func() bool {
		alive, _, inspectErr := windowsapi.InspectProcess(identity)
		return inspectErr == nil && !alive
	})
}

func TestChildInheritsHiddenConsole(t *testing.T) {
	requireBreakawayHost(t)
	_, cli, helper := testBinaries(t)
	home := t.TempDir()
	record := filepath.Join(home, "console.json")
	runCLI(t, cli, home, "start", "console-tree", helper, "console-tree", "--record", record)
	t.Cleanup(func() { _ = runCLIBestEffort(cli, home, "stop", "console-tree", "--timeout", "3s") })
	eventually(t, 5*time.Second, func() bool {
		_, err := os.Stat(record)
		return err == nil
	})
	data, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	var report struct {
		Processes []uint32 `json:"processes"`
		Visible   bool     `json:"visible"`
	}
	if err := json.Unmarshal(data, &report); err != nil {
		t.Fatal(err)
	}
	targetPID := loadTestState(t, home, "console-tree").Target.PID
	hasParent := false
	for _, pid := range report.Processes {
		hasParent = hasParent || pid == targetPID
	}
	if !hasParent || report.Visible {
		t.Fatalf("child did not inherit target's hidden console: target=%d report=%+v", targetPID, report)
	}
	runCLI(t, cli, home, "stop", "console-tree", "--timeout", "5s")
}

func TestStartupFailureIsNotRegistered(t *testing.T) {
	requireBreakawayHost(t)
	_, cli, helper := testBinaries(t)
	home := t.TempDir()
	customLog := filepath.Join(home, "custom-stderr.log")
	cmd := exec.Command(cli, "start", "bad", "--stderr", customLog, helper, "exit", "300ms", "7")
	cmd.Env = append(os.Environ(), "RUNINBG_HOME="+home)
	output, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(output), "code 7") ||
		!strings.Contains(string(output), "test process output") ||
		!strings.Contains(string(output), "test process error output") {
		t.Fatalf("start error=%v output=%s", err, output)
	}
	if _, err := os.Stat(filepath.Join(home, "jobs", "bad")); !os.IsNotExist(err) {
		t.Fatalf("failed job directory remains: %v", err)
	}
	if data, err := os.ReadFile(customLog); err != nil || !strings.Contains(string(data), "test process error output") {
		t.Fatalf("custom log: %s, %v", data, err)
	}
	if output := runCLI(t, cli, home, "list"); strings.Contains(output, "bad") {
		t.Fatalf("failed job listed: %s", output)
	}
	cmd = exec.Command(cli, "stop", "bad")
	cmd.Env = append(os.Environ(), "RUNINBG_HOME="+home)
	output, err = cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(output), "job bad does not exist") {
		t.Fatalf("stop missing: error=%v output=%s", err, output)
	}
	runCLI(t, cli, home, "start", "bad", helper, "loop")
	runCLI(t, cli, home, "stop", "bad")
	if output := runCLI(t, cli, home, "stop", "bad"); !strings.Contains(output, "job bad is already exited") {
		t.Fatalf("repeat stop: %s", output)
	}
}

func TestStartupSuccessfulShortJobAndLaterFailure(t *testing.T) {
	requireBreakawayHost(t)
	_, cli, helper := testBinaries(t)
	home := t.TempDir()
	if output := runCLI(t, cli, home, "start", "short", helper, "exit", "100ms", "0"); !strings.Contains(output, "completed") {
		t.Fatalf("short job: %s", output)
	}
	if st := loadTestState(t, home, "short"); st.Status != model.StatusExited || st.ExitCode == nil || *st.ExitCode != 0 {
		t.Fatalf("short job state: %+v", st)
	}
	runCLI(t, cli, home, "start", "later", helper, "exit", "3s", "9")
	eventually(t, 5*time.Second, func() bool {
		st := loadTestState(t, home, "later")
		return st.Status == model.StatusExited && st.ExitCode != nil && *st.ExitCode == 9
	})
	if output := runCLI(t, cli, home, "stop", "later"); !strings.Contains(output, "job later is already exited") {
		t.Fatalf("stop exited job: %s", output)
	}
}

func TestStartPreparationFailureDoesNotRegister(t *testing.T) {
	_, cli, _ := testBinaries(t)
	home := t.TempDir()
	cmd := exec.Command(cli, "start", "missing", filepath.Join(home, "no-such-program.exe"))
	cmd.Env = append(os.Environ(), "RUNINBG_HOME="+home)
	if output, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("start unexpectedly succeeded: %s", output)
	}
	if _, err := os.Stat(filepath.Join(home, "jobs", "missing")); !os.IsNotExist(err) {
		t.Fatalf("failed job directory remains: %v", err)
	}
}

func TestStopMissingAndAlreadyExited(t *testing.T) {
	_, cli, _ := testBinaries(t)
	home := t.TempDir()
	cmd := exec.Command(cli, "stop", "missing")
	cmd.Env = append(os.Environ(), "RUNINBG_HOME="+home)
	output, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(output), "job missing does not exist") {
		t.Fatalf("missing stop: error=%v output=%s", err, output)
	}
	store, err := state.New(home)
	if err != nil {
		t.Fatal(err)
	}
	paths, err := store.EnsureJobDir("done")
	if err != nil {
		t.Fatal(err)
	}
	if err := state.WriteJSON(paths.Spec, &model.Spec{ID: "done"}); err != nil {
		t.Fatal(err)
	}
	if err := state.WriteJSON(paths.State, &model.State{ID: "done", Status: model.StatusExited}); err != nil {
		t.Fatal(err)
	}
	if output := runCLI(t, cli, home, "stop", "done"); !strings.Contains(output, "job done is already exited") {
		t.Fatalf("stop exited job: %s", output)
	}
}

func testBinaries(t *testing.T) (root, cli, helper string) {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	root = filepath.Clean(filepath.Join(wd, "..", ".."))
	temp := t.TempDir()
	cli = filepath.Join(temp, "runinbg.exe")
	helper = filepath.Join(temp, "test process 中文.exe")
	build := func(output, target string) {
		cmd := exec.Command("go", "build", "-o", output, target)
		cmd.Dir = root
		cmd.Env = append(os.Environ(), "GOMAXPROCS=1")
		combined, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("build %s: %v\n%s", target, err, combined)
		}
	}
	build(cli, "./cmd/runinbg")
	build(helper, "./testdata/testprocess")
	return root, cli, helper
}

func runCLI(t *testing.T, cli, home string, args ...string) string {
	t.Helper()
	cmd := exec.Command(cli, args...)
	cmd.WaitDelay = 5 * time.Second
	cmd.Env = append(os.Environ(), "RUNINBG_HOME="+home)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", cli, args, err, output)
	}
	return string(output)
}

func runCLIBestEffort(cli, home string, args ...string) error {
	cmd := exec.Command(cli, args...)
	cmd.Env = append(os.Environ(), "RUNINBG_HOME="+home)
	return cmd.Run()
}

func loadTestState(t *testing.T, home, id string) model.State {
	t.Helper()
	store, err := state.New(home)
	if err != nil {
		t.Fatal(err)
	}
	_, st, _, err := store.Load(id)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func eventually(t *testing.T, timeout time.Duration, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("condition was not satisfied before timeout")
}

func requireBreakawayHost(t *testing.T) {
	t.Helper()
	if windowsapi.CurrentProcessIsInJob() {
		t.Skip("test host is inside a Windows Job; detached breakaway cannot be verified reliably here")
	}
}

func quoteBash(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}
