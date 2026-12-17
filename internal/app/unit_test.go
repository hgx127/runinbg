package app

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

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
