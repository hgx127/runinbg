package app

import (
	"os"
	"testing"
)

// TestMain makes the test binary behave like the runinbg CLI when it is
// re-launched internally as a supervisor.
//
// launchSpecLocked re-executes os.Executable() with the "__supervise"
// argument to spawn a detached supervisor process. In production that
// executable is the runinbg CLI, whose main dispatches "__supervise" to
// runSupervisor. Under `go test`, however, os.Executable() is the compiled
// test binary, whose entry point is the generated test main; it does not
// recognise "__supervise" and would instead run the entire test suite again.
// That causes TestFailedConfigRestartRestoresPreviousSpec (and any test that
// reaches launchSpecLocked) to recursively spawn more detached test-binary
// "supervisors", each of which spawns another, leaking processes and filling
// disk with temporary job directories.
//
// Dispatching "__supervise" to Main here mirrors cmd/runinbg/main.go so the
// re-launched process runs the real supervisor instead of the test suite.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "__supervise" {
		os.Exit(Main(os.Args[1:]))
	}
	os.Exit(m.Run())
}
