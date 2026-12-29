# runinbg

English | [简体中文](README.md)

`runinbg.exe` runs command-line programs independently of the current terminal
and provides unified background process management for CMD, Windows PowerShell,
PowerShell 7, and Git Bash.

Each background program is managed as a job with its own name, status, startup
configuration, and logs. You can start, inspect, stop, restart, and delete jobs.

Console programs and their ordinary child processes use a hidden console.
Programs that explicitly create a new console or GUI window can still show one.

This project is distributed under the [MIT license](LICENSE).

It addresses common Windows command-line background-process problems:

- **A process exits when the terminal closes**: closing CMD, PowerShell, or
  Git Bash may unexpectedly terminate a supposedly detached program.
- **Ctrl+C kills a background process**: even with `&`, `nohup`, or similar
  methods, the process may receive console control events.
- **Not truly detached**: `nohup`, `&`, `disown`, or Python-created windows may
  still leave the process dependent on the terminal or launcher.
- **Lost logs**: stdout and stderr may be unavailable after a terminal closes.
- **Orphaned child processes**: ending only the parent can leave Python, Node.js,
  or other child processes running.
- **Unreliable PID tracking**: a PID can later refer to a different process.
- **Multi-level process trees**: launching through `uv`, Python, or shell scripts
  makes it harder to manage the complete tree.
- **Different terminal behavior**: CMD, PowerShell, and Git Bash handle process
  startup, paths, control events, and arguments differently.

**Note: This program does not register a system service. Jobs end when Windows
shuts down and do not start automatically with the system. For startup at boot,
use WinSW; see [Windows services](#windows-services).**

## Installation

### Manual installation

Choose a release from [GitHub Releases](https://github.com/hgx127/runinbg/releases):
download `runinbg_<version>_windows_amd64.zip` for AMD64/x64 or
`runinbg_<version>_windows_arm64.zip` for ARM64. There may be no downloadable version
before the first release.

In PowerShell, run `Get-CimInstance Win32_ComputerSystem | Select-Object SystemType`
to check the system type; Windows Settings under System → About also shows the
architecture.

Extract `runinbg.exe` into a permanent directory, add that directory to your user
`Path` environment variable, and reopen the terminal. Run `runinbg version` to
verify the installation. The package does not require Go or Python. The
`.\bin\runinbg.exe` paths below refer to a source build; replace them with
`runinbg` after adding it to PATH.

`checksums_<version>.txt` contains the SHA256 of each ZIP. For version `1.2.3`, for
example, compare it with `Get-FileHash .\runinbg_1.2.3_windows_amd64.zip -Algorithm SHA256`
in PowerShell.

### Install with Scoop

Add the public bucket and install:

```powershell
scoop bucket add runinbg https://github.com/hgx127/runinbg-scoop-bucket
scoop install runinbg/runinbg
```

Uninstall with `scoop uninstall runinbg`. Job state and logs are outside the
Scoop installation directory, so uninstall leaves data in `%LOCALAPPDATA%\runinbg`
or `RUNINBG_HOME` untouched.

## Get started in 60 seconds

The following example uses `ping.exe` for continuous output.

PowerShell / `pwsh`:

```powershell
.\bin\runinbg.exe start ping-demo ping.exe -t 127.0.0.1
```

CMD:

```bat
bin\runinbg.exe start ping-demo ping.exe -t 127.0.0.1
```

Git Bash:

```bash
./bin/runinbg.exe start ping-demo ping.exe -t 127.0.0.1
```

After the command returns, `ping-demo` is running in the background:

```text
runinbg.exe status ping-demo
runinbg.exe logs ping-demo --lines 20
runinbg.exe logs ping-demo --follow
runinbg.exe stop ping-demo --timeout 5s
```

PowerShell requires `.\` to run a program in the current directory; Git Bash
uses `./`; CMD accepts a relative path directly. If `runinbg.exe` is on `PATH`,
you can run it directly in any terminal.

`start` observes the process for two seconds after launch. A nonzero exit or
crash during this period reports the exit code and logs, and removes the job and
its default logs; explicitly specified logs outside the job directory are not
removed. A short job that exits with code 0 during this period is retained as an
exited job. Exits after the observation period also retain the job record. This
is not a health check and cannot guarantee detection of later errors.

## Passing arguments

The startup syntax is:

```text
runinbg.exe start <job-name> [runinbg options] <program> [program arguments...]
```

`runinbg` only reads options before the target program:

- Arguments before the program belong to `runinbg`.
- The program and everything after it are passed through as the target command.

For example, `-t` is an argument to `ping.exe` and follows it:

```powershell
.\bin\runinbg.exe start ping-demo ping.exe -t 127.0.0.1
```

Do not put target arguments before the program:

```text
runinbg.exe start ping-demo -t ping.exe 127.0.0.1
```

Another example:

```powershell
.\bin\runinbg.exe start worker `
  --cwd "D:\apps\worker" `
  python.exe worker.py --queue normal --retry 3
```

Here `--cwd` is a `runinbg` option; `--queue` and `--retry` belong to the Python
script. Starting with `python.exe`, `worker.py`, `--queue`, `normal`, and the
remaining arguments are passed unchanged and not parsed by `runinbg`.

## Common commands

### Start a job

```text
runinbg.exe start <job-name> [options] <program> [arguments...]
runinbg.exe start <registered-job-name> [--json]
```

For a registered job that is not running, `start` rereads the job's configuration
file when one exists and otherwise reuses its most recently applied saved
configuration. It does not launch an already active job; use `restart` to
stop and launch it again. A new job still requires a program or `--conf`.

Available options:

| Option | Purpose |
| --- | --- |
| `--cwd PATH` | Target working directory; defaults to the current directory |
| `--stdout PATH` | stdout log path |
| `--stderr PATH` | stderr log path |
| `--env KEY=VALUE` | Override an environment variable; repeatable |

Example:

```powershell
.\bin\runinbg.exe start web-dev `
  --cwd "D:\work\my-app" `
  --stdout "D:\logs\web-dev.out.log" `
  --stderr "D:\logs\web-dev.err.log" `
  --env NODE_ENV=development `
  node.exe server.js --port 3000
```

You can also use an absolute program path:

```powershell
.\bin\runinbg.exe start python-worker `
  "D:\Python313\python.exe" "D:\apps\worker.py" --once
```

### Start from YAML configuration

One YAML file defines one job, for example `job.yaml`:

```yaml
program: ping.exe
args:
  - '-t'
  - '127.0.0.1'
cwd: .
stdout: logs/ping.out.log
stderr: logs/ping.err.log
env:
  MODE: '${RUNINBG_MODE:-default}'
```

```powershell
.\bin\runinbg.exe start ping-demo --conf .\job.yaml
.\bin\runinbg.exe start another-job --conf .\job.yaml --json
```

`program` is required; `args` is a list of strings and `env` is a string map.
All other fields are optional. Quote values such as numbers that should be
strings. A configuration file must contain one YAML document; unknown or
duplicate fields, incorrect types, and a missing program produce errors.
`--conf` can be combined with `--json`, but not with other command-line startup
options or a target program.

Relative paths are resolved against the configuration file's directory, which
is also the default `cwd`. A `program` containing path separators is resolved
against that directory; a plain program name is searched for in the working
directory and then `PATH`. `args` are passed unchanged, with no path rewriting
or variable expansion.

Values in `env` support `${NAME}`, `${NAME:-default}`, `{$NAME}`, and
`{$NAME:-default}`. Variables are read from the environment running `runinbg`,
not from other `env` entries in the file. An unset variable without a default is
an error; `:-` uses its default when the variable is unset or empty. Expansion
is performed once and does not support nested expressions. `$$` escapes `$`:
`$${NAME}` and `{$$NAME}` produce literal `${NAME}` and `{$NAME}` respectively.
Expanded values are stored in the job configuration for restart; do not put
secrets in the configuration or environment.

`restart <job-name>` rereads the configuration file originally specified for
the job on every restart; a read or validation failure does not stop a running
job. Jobs started directly without a configuration file reuse their most
recently applied saved configuration instead. For a stopped or exited
registered job, `start <job-name>` also relaunches it from the latest
configuration; if it is still active, `start` directs you to use `restart`.
If the new process fails to start after stopping, an error is reported and the
previous successful configuration is retained where possible for retry. A
termination or rollback failure reports that manual inspection is needed.

### List jobs

```powershell
.\bin\runinbg.exe list
```

JSON output:

```powershell
.\bin\runinbg.exe list --json
```

### Inspect a job

```powershell
.\bin\runinbg.exe status ping-demo
.\bin\runinbg.exe status ping-demo --json
```

### View logs

Show the last 100 stdout lines:

```powershell
.\bin\runinbg.exe logs ping-demo --lines 100
```

Follow new output:

```powershell
.\bin\runinbg.exe logs ping-demo --follow
```

View stderr:

```powershell
.\bin\runinbg.exe logs ping-demo --stream stderr --lines 100
```

Pressing `Ctrl+C` while following stops the log viewer, not the background job.

### Stop a job

```powershell
.\bin\runinbg.exe stop ping-demo
.\bin\runinbg.exe stop ping-demo --timeout 15s
```

`stop` terminates the target program and its child processes to avoid orphaning
children. For ordinary command-line programs without a dedicated stop protocol,
this is a reliable forced stop, not the same as sending `Ctrl+C` to any program.
A missing job is reported as missing; an exited job is reported as already
exited, and stopping it again is not an error.

### Restart and delete

Restart rereads the job's most recently specified configuration file when one
exists, and otherwise reuses the saved program, arguments, working directory,
and environment:

```powershell
.\bin\runinbg.exe restart ping-demo
```

Delete removes only the records and logs of an exited job. Stop an active job
first:

```powershell
.\bin\runinbg.exe stop ping-demo
.\bin\runinbg.exe delete ping-demo
```

## Terminal-specific syntax

`runinbg` does not depend on Git Bash. Terminals differ in how they invoke a
program in the current directory, quote paths, and continue lines.

### CMD

```bat
bin\runinbg.exe start ping-demo ping.exe -t 127.0.0.1
bin\runinbg.exe logs ping-demo --follow
bin\runinbg.exe stop ping-demo
```

Use `^` for line continuation:

```bat
bin\runinbg.exe start worker ^
  --cwd "D:\apps\worker" ^
  python.exe worker.py --queue normal
```

### Windows PowerShell

```powershell
.\bin\runinbg.exe start ping-demo ping.exe -t 127.0.0.1
```

Use a backtick for line continuation:

```powershell
.\bin\runinbg.exe start worker `
  --cwd "D:\apps\worker" `
  python.exe worker.py --queue normal
```

The PowerShell backtick must be at the end of the line.

### PowerShell 7 (`pwsh`)

The syntax is the same as Windows PowerShell:

```powershell
.\bin\runinbg.exe start api node.exe api.js --port 8080
```

### Git Bash

```bash
./bin/runinbg.exe start ping-demo ping.exe -t 127.0.0.1
```

Git Bash/MSYS may convert target arguments beginning with `/` to Windows paths.
If the target must receive literal `/api` or `/foo`, disable conversion for the
command:

```bash
MSYS_NO_PATHCONV=1 ./bin/runinbg.exe start api \
  "D:/tools/my program/app.exe" --base-path /api
```

## Spaces, quotes, and Chinese arguments

Quote each argument according to your shell; do not combine the entire target
command into one string.

PowerShell:

```powershell
.\bin\runinbg.exe start job1 `
  python.exe "D:\work\a b.py" "中文参数" "包含 空格"
```

Git Bash:

```bash
./bin/runinbg.exe start job1 \
  python.exe "D:/work/a b.py" "中文参数" "包含 空格"
```

CMD:

```bat
bin\runinbg.exe start job1 python.exe "D:\work\a b.py" "中文参数"
```

Correct:

```text
runinbg.exe start job1 python.exe "a b.py" "中文参数"
```

Incorrect:

```text
runinbg.exe start job1 "python.exe a b.py 中文参数"
```

The incorrect example combines the program name and all arguments into one
argument.

## Using shell syntax

`runinbg` does not interpret pipes, redirection, `&&`, `||`, wildcards, or shell
built-ins. When needed, start the appropriate shell explicitly:

CMD:

```bat
bin\runinbg.exe start build cmd.exe /d /s /c call build.cmd
```

PowerShell:

```powershell
.\bin\runinbg.exe start build powershell.exe -NoProfile -File .\build.ps1
```

Git Bash:

```bash
./bin/runinbg.exe start build bash.exe -lc 'npm run build && npm test'
```

The shell then interprets pipes and command operators itself.

## State and log locations

The default state directory is:

```text
%LOCALAPPDATA%\runinbg\
```

Each job stores its own state, events, stdout, stderr, and supervisor log.
stdout and stderr are overwritten on every start or restart so they do not
grow without bound across runs; the supervisor log keeps appending. Set
`RUNINBG_HOME` to use a different state directory.

PowerShell:

```powershell
$env:RUNINBG_HOME = "D:\runinbg-data"
.\bin\runinbg.exe list
```

CMD:

```bat
set RUNINBG_HOME=D:\runinbg-data
bin\runinbg.exe list
```

Git Bash:

```bash
RUNINBG_HOME=/d/runinbg-data ./bin/runinbg.exe list
```

Do not save passwords or tokens through `--env KEY=VALUE`; those values are
written to the job configuration so that `restart` can reuse them.

## Windows services

`runinbg` manages background jobs in the current user session, not Windows
services. It does not register a Windows service or restore jobs automatically
after a Windows restart.

For startup at boot, automatic restart on failure, service recovery policies, or
running as a system account, use [WinSW](https://github.com/winsw/winsw) to
register the target program as a Windows service.

Jobs are not guaranteed to continue after shutdown, sign-out, a system crash, or
forced termination of the supervisor.

## Build

Go 1.24 or later is required.

PowerShell:

```powershell
go build -trimpath -ldflags "-s -w" -o .\bin\runinbg.exe .\cmd\runinbg
```

Git Bash:

```bash
go build -trimpath -ldflags '-s -w' -o ./bin/runinbg.exe ./cmd/runinbg
```

Alternatively:

```powershell
.\scripts\build.ps1
```

These builds strip debug symbols to reduce size. Remove `-ldflags` when debugger
symbols are needed.

Test:

```powershell
go test -p=1 ./...
```

### Third-party licenses

YAML parsing uses `go.yaml.in/yaml/v3`. Release archives include the upstream
license, notices, and Apache 2.0 license text under `third_party/go-yaml/`.
Include them when distributing binaries through other means as well.
