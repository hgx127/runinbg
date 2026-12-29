# runinbg

[English](README.en.md) | 简体中文

`runinbg.exe` 让命令行程序脱离当前终端独立运行，并提供统一的后台进程管理，支持 CMD、PowerShell、PowerShell 7 和 Git Bash 等终端。

它将每次启动的后台程序作为一个 Job（作业）进行管理。每个作业拥有独立的名称、运行状态、启动配置和日志，支持启动、查看、停止、重启及删除。

命令行程序及其普通子进程使用隐藏控制台；程序若主动创建新控制台或图形窗口，仍可能显示窗口。

本项目采用 [MIT 许可证](LICENSE)。

彻底告别 Windows 命令行后台运行的常见烦恼与陷阱：

- **终端关闭，后台进程跟着退出**：关闭 CMD、PowerShell 或 Git Bash 窗口，原本以为已经脱离终端的程序却意外终止。
- **Ctrl+C 误杀后台程序**：即使使用 `&`、`nohup` 等方式启动，后台进程仍可能收到终端广播的 Ctrl+C 控制事件。
- **伪后台运行**：使用 `nohup`、`&`、`disown` 或 Python 创建新命令行窗口，看似实现了后台运行，实际上进程仍可能依赖原终端或启动器。
- **输出日志丢失**：终端关闭后无法继续查看程序输出，stdout/stderr 没有妥善保存，出错后难以排查。
- **子进程残留，无法彻底停止**：只结束父进程，却留下 Python、Node.js 等实际工作进程，甚至形成孤儿进程。
- **进程 PID 管理不可靠**：启动器退出后，记录的 PID 可能不再对应实际工作进程，导致状态判断和停止操作失效。
- **多层进程启动与停止困难**：通过 `uv`、Python、Shell 脚本等启动目标程序时，可能形成多层父子进程关系，难以统一管理整个进程树。
- **不同终端行为不一致**：CMD、PowerShell、Git Bash 对进程启动、控制事件、路径和参数的处理存在差异，同一套后台运行脚本未必能在不同终端可靠工作。

**注意：本程序不注册系统服务，系统关机相应的Job（作业）随之终止，亦不会随系统启动自动启动，如需随系统启动，请使用winSW，详见：[Windows 服务](#windows-服务)**

## 安装

### 手动安装

在 [GitHub Releases](https://github.com/hgx127/runinbg/releases) 页面选择正式版本：
AMD64/x64 下载 `runinbg_<版本>_windows_amd64.zip`，ARM64 下载
`runinbg_<版本>_windows_arm64.zip`。首次发布前该页面可能没有可下载版本。
在 PowerShell 中运行 `Get-CimInstance Win32_ComputerSystem | Select-Object SystemType`
可查看系统类型；Windows 设置中的“系统 → 关于 → 系统类型”也会显示架构。

解压后将 `runinbg.exe` 放在长期保留的目录中，把该目录加入用户 `Path`
环境变量，然后重新打开终端。输入 `runinbg version` 验证；安装包不需要
Go 或 Python。以下使用说明里的 `.\bin\runinbg.exe` 是从源码构建时的路径；
加入 PATH 后可替换为 `runinbg`。

`checksums_<版本>.txt` 包含每个 ZIP 的 SHA256。例如，选择版本 `1.2.3` 时，可在
PowerShell 中使用 `Get-FileHash .\runinbg_1.2.3_windows_amd64.zip -Algorithm SHA256`
核对。

### Scoop 安装

添加公开 bucket 并安装：

```powershell
scoop bucket add runinbg https://github.com/hgx127/runinbg-scoop-bucket
scoop install runinbg/runinbg
```

卸载命令为 `scoop uninstall runinbg`。作业状态和日志位于 Scoop 安装目录之外，
卸载不会删除 `%LOCALAPPDATA%\runinbg` 或 `RUNINBG_HOME` 中的数据。

## 60 秒上手

以持续输出的 `ping.exe` 为例。

PowerShell / `pwsh`：

```powershell
.\bin\runinbg.exe start ping-demo ping.exe -t 127.0.0.1
```

CMD：

```bat
bin\runinbg.exe start ping-demo ping.exe -t 127.0.0.1
```

Git Bash：

```bash
./bin/runinbg.exe start ping-demo ping.exe -t 127.0.0.1
```

命令返回后，`ping-demo` 已经在后台运行：

```text
runinbg.exe status ping-demo
runinbg.exe logs ping-demo --lines 20
runinbg.exe logs ping-demo --follow
runinbg.exe stop ping-demo --timeout 5s
```

PowerShell 中需要使用 `.\` 调用当前目录的程序；Git Bash 使用 `./`；CMD
可以直接使用相对路径。如果 `runinbg.exe` 已在 `PATH` 中，任意终端都可直接
运行 `runinbg.exe`。

`start` 在进程启动后观察 2 秒：期间非零退出或崩溃会报告退出码和日志，并清理
该作业及其默认日志；显式指定的目录外日志不会删除。期间以退出码 0 正常结束的
短任务保留为已退出作业。观察结束后才发生的退出会保留作业记录；这不是健康检查，
不能保证发现稍后发生的错误。

## 参数怎么传

启动语法很简单：

```text
runinbg.exe start <作业名> [runinbg 参数] <目标程序> [目标程序参数...]
```

`runinbg` 只读取目标程序之前的选项：

- 目标程序之前的参数属于 `runinbg`
- 从目标程序开始，后面的内容全部属于目标程序

例如，`-t` 是 `ping.exe` 的参数，直接跟在 `ping.exe` 后面：

```powershell
.\bin\runinbg.exe start ping-demo ping.exe -t 127.0.0.1
```

不要把目标参数放到目标程序前面：

```text
runinbg.exe start ping-demo -t ping.exe 127.0.0.1
```

再例如：

```powershell
.\bin\runinbg.exe start worker `
  --cwd "D:\apps\worker" `
  python.exe worker.py --queue normal --retry 3
```

这里：

- `--cwd` 是 `runinbg` 的参数
- `--queue` 和 `--retry` 是 Python 脚本的参数

从 `python.exe` 开始，`worker.py`、`--queue`、`normal` 等参数都会原样传给
Python，不会被 `runinbg` 解析。

## 常用命令

### 启动作业

```text
runinbg.exe start <作业名> [选项] <目标程序> [参数...]
runinbg.exe start <已注册作业名> [--json]
```

对已注册且未运行的作业，`start` 会重新读取该作业的配置文件（如有），否则使用最近一次
成功应用的保存配置；活动作业不会重复启动，需要停止并重启时请使用 `restart`。启动新作业
仍需指定目标程序或 `--conf`。

可用选项：

| 选项 | 作用 |
| --- | --- |
| `--cwd PATH` | 设置目标程序的工作目录，默认为当前目录 |
| `--stdout PATH` | 指定 stdout 日志文件 |
| `--stderr PATH` | 指定 stderr 日志文件 |
| `--env KEY=VALUE` | 覆盖目标程序的环境变量，可重复使用 |

示例：

```powershell
.\bin\runinbg.exe start web-dev `
  --cwd "D:\work\my-app" `
  --stdout "D:\logs\web-dev.out.log" `
  --stderr "D:\logs\web-dev.err.log" `
  --env NODE_ENV=development `
  node.exe server.js --port 3000
```

也可以把程序写成绝对路径：

```powershell
.\bin\runinbg.exe start python-worker `
  "D:\Python313\python.exe" "D:\apps\worker.py" --once
```

### 使用 YAML 配置启动

一个 YAML 文件定义一个作业，例如 `job.yaml`：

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

`program` 必填；`args` 为字符串列表，`env` 为字符串映射，其他字段均可省略。
字符串形式的数字等值应加引号。配置文件只能包含一个 YAML 文档；未知字段、
重复字段、类型错误和缺少程序均会报错。`--conf` 可与 `--json` 一起使用，
但不能与命令行启动选项或目标程序混用。

配置中的相对路径以配置文件所在目录为基准，省略 `cwd` 时也使用该目录。
带路径分隔符的 `program` 相对配置文件目录解析；普通程序名先从工作目录再从
PATH 查找。`args` 原样传给目标程序，不进行路径改写或变量展开。

`env` 的值支持 `${NAME}`、`${NAME:-默认值}`、`{$NAME}` 和
`{$NAME:-默认值}`，从运行 `runinbg` 的环境读取变量，不引用配置内其他 `env`
字段。无默认值且变量未设置时报错；使用 `:-` 时，变量未设置或为空均使用默认值。
展开只进行一次，不支持嵌套表达式；`$$` 可转义 `$`，例如 `$${NAME}` 和
`{$$NAME}` 分别得到字面量 `${NAME}` 和 `{$NAME}`。
展开后的环境值会写入作业配置以支持重启，不要在配置或环境中提供需要保密的值。

`restart <作业名>` 每次重启都会重新读取作业最初指定的配置文件（如有）；读取或校验
失败时不会停止正在运行的作业。通过普通命令启动、没有配置文件的作业则沿用最近一次
成功应用的保存配置。若停止后新进程启动失败，会报告错误并尝试保留上一次成功的配置
供重试；若终止或回滚失败，错误信息会提示需要人工检查。

### 查看全部作业

```powershell
.\bin\runinbg.exe list
```

输出 JSON：

```powershell
.\bin\runinbg.exe list --json
```

### 查看单个状态

```powershell
.\bin\runinbg.exe status ping-demo
.\bin\runinbg.exe status ping-demo --json
```

### 查看日志

显示 stdout 最近 100 行：

```powershell
.\bin\runinbg.exe logs ping-demo --lines 100
```

持续跟随新输出：

```powershell
.\bin\runinbg.exe logs ping-demo --follow
```

查看 stderr：

```powershell
.\bin\runinbg.exe logs ping-demo --stream stderr --lines 100
```

`--follow` 结束时按 `Ctrl+C` 只会停止查看日志，不会停止后台作业。

### 停止作业

```powershell
.\bin\runinbg.exe stop ping-demo
.\bin\runinbg.exe stop ping-demo --timeout 15s
```

`stop` 会终止目标程序及其子进程，避免只结束父进程而留下孤儿。对于没有专用
停止协议的普通命令行程序，这是可靠的强制停止方式，不等同于向任意程序发送
`Ctrl+C`。
作业不存在时会提示不存在；已退出的作业会提示已经退出，重复停止不会报错。

### 重启与删除

重启会重新读取作业最近一次指定的配置文件（如有），否则复用上次保存的程序、参数、
工作目录和环境变量：

```powershell
.\bin\runinbg.exe restart ping-demo
```

如果作业已停止或已退出，也可以用 `start ping-demo` 按最新配置重新启动；如果作业仍在运行，
`start` 会提示使用 `restart`。

删除只移除已经退出作业的记录和日志；活动作业需要先停止：

```powershell
.\bin\runinbg.exe stop ping-demo
.\bin\runinbg.exe delete ping-demo
```

## 不同终端中的写法

`runinbg` 不依赖 Git Bash。各终端只在调用当前目录程序、路径引用和续行语法上
不同。

### CMD

```bat
bin\runinbg.exe start ping-demo ping.exe -t 127.0.0.1
bin\runinbg.exe logs ping-demo --follow
bin\runinbg.exe stop ping-demo
```

长命令使用 `^` 续行：

```bat
bin\runinbg.exe start worker ^
  --cwd "D:\apps\worker" ^
  python.exe worker.py --queue normal
```

### Windows PowerShell

```powershell
.\bin\runinbg.exe start ping-demo ping.exe -t 127.0.0.1
```

长命令使用反引号续行：

```powershell
.\bin\runinbg.exe start worker `
  --cwd "D:\apps\worker" `
  python.exe worker.py --queue normal
```

PowerShell 的反引号必须位于行尾。

### PowerShell 7 (`pwsh`)

语法与 Windows PowerShell 相同：

```powershell
.\bin\runinbg.exe start api node.exe api.js --port 8080
```

### Git Bash

```bash
./bin/runinbg.exe start ping-demo ping.exe -t 127.0.0.1
```

Git Bash/MSYS 可能把以 `/` 开头的目标参数转换为 Windows 路径。如果目标程序
需要实际收到 `/api`、`/foo`，可关闭该次转换：

```bash
MSYS_NO_PATHCONV=1 ./bin/runinbg.exe start api \
  "D:/tools/my program/app.exe" --base-path /api
```

## 空格、引号和中文参数

按当前 shell 的正常方式分别引用每个参数，不要把整个目标命令合成一个字符串。

PowerShell：

```powershell
.\bin\runinbg.exe start job1 `
  python.exe "D:\work\a b.py" "中文参数" "包含 空格"
```

Git Bash：

```bash
./bin/runinbg.exe start job1 \
  python.exe "D:/work/a b.py" "中文参数" "包含 空格"
```

CMD：

```bat
bin\runinbg.exe start job1 python.exe "D:\work\a b.py" "中文参数"
```

正确：

```text
runinbg.exe start job1 python.exe "a b.py" "中文参数"
```

错误：

```text
runinbg.exe start job1 "python.exe a b.py 中文参数"
```

错误示例把程序名和所有参数合并成了一个参数。

## 需要 shell 语法时

`runinbg` 不解释管道、重定向、`&&`、`||`、通配符或 shell 内建命令。确实需要
这些功能时，显式启动对应 shell：

CMD：

```bat
bin\runinbg.exe start build cmd.exe /d /s /c call build.cmd
```

PowerShell：

```powershell
.\bin\runinbg.exe start build powershell.exe -NoProfile -File .\build.ps1
```

Git Bash：

```bash
./bin/runinbg.exe start build bash.exe -lc 'npm run build && npm test'
```

这时 shell 自身会解释管道或续接符。

## 状态与日志位置

默认状态目录：

```text
%LOCALAPPDATA%\runinbg\
```

每个作业独立保存运行状态、事件记录、标准输出（stdout）、标准错误（stderr）及
Supervisor 日志。stdout 和 stderr 日志在每次启动或重启时覆写，
避免日志随多次运行不断膨胀；Supervisor 日志则持续追加。也可以通过
`RUNINBG_HOME` 改变状态目录。

PowerShell：

```powershell
$env:RUNINBG_HOME = "D:\runinbg-data"
.\bin\runinbg.exe list
```

CMD：

```bat
set RUNINBG_HOME=D:\runinbg-data
bin\runinbg.exe list
```

Git Bash：

```bash
RUNINBG_HOME=/d/runinbg-data ./bin/runinbg.exe list
```

不要通过 `--env KEY=VALUE` 保存密码或 token；这些值会写入作业配置，以便
`restart` 复用。

## 与 Windows Service 的区别

`runinbg` 管理的是当前用户会话中的后台 Job（作业），而不是 Windows Service（系统服务）。
它不注册 Windows Service，也不会在 Windows 重启后自动恢复作业。

如果需要开机启动、失败自动重启、Service 恢复策略或以系统账户运行，请使用
[WinSW](https://github.com/winsw/winsw) 将目标程序注册为 Windows 服务。

关机、注销、系统崩溃或强制结束 supervisor 后，作业不能保证继续运行。

## 构建

需要 Go 1.24 或更高版本。

PowerShell：

```powershell
go build -trimpath -ldflags "-s -w" -o .\bin\runinbg.exe .\cmd\runinbg
```

Git Bash：

```bash
go build -trimpath -ldflags '-s -w' -o ./bin/runinbg.exe ./cmd/runinbg
```

或运行：

```powershell
.\scripts\build.ps1
```

上述构建去除调试符号以减小体积；需要调试器符号时可去掉 `-ldflags` 参数。

测试：

```powershell
go test -p=1 ./...
```

### 第三方许可证

YAML 解析使用 `go.yaml.in/yaml/v3`。发行归档包含 `third_party/go-yaml/`
下的上游许可证、声明及 Apache 2.0 许可证文本；其他方式分发编译产物时也请一并提供。
