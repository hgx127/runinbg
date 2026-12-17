# 发布维护指南

## 发布流程

GoReleaser 2.20.6 构建 Windows AMD64/ARM64（CGO 关闭），注入版本、提交和构建时间，
分别打包 ZIP 并生成 SHA256。GitHub Actions 只在推送 `v*` tag 时先运行测试和
`go vet`，再由 GoReleaser 创建 Release 草稿、上传制品，最后公开草稿。
普通 push/PR 不发布。GitHub Release 是二进制来源；ZIP 各含一个 EXE、README
和 MIT 许可证。

在已提交、已推送且经过审查的提交上执行：

```powershell
git tag v0.1.0
git push origin v0.1.0
```

查看 Actions 中的 Release 工作流及 [Releases](https://github.com/hgx127/runinbg/releases)
确认结果。用户可运行 `runinbg version` 查询发布信息；源码直接构建默认显示
`dev` / `unknown`。预发布 tag 会标为 prerelease，不会生成 WinGet 清单。
为便于 Scoop 和 WinGet 使用，正式版本采用 `vMAJOR.MINOR.PATCH`。

## 安全与失败恢复

发布 job 使用仓库内置 `GITHUB_TOKEN` 的 `contents: write`；其他权限关闭。
工作流拒绝已有 Release，包括已有草稿，不会自动覆盖资产；同 tag 工作流串行。
编译、测试、上传或公开草稿失败均为失败状态。未公开草稿不应提供给用户：
先检查 Actions 日志与草稿资产；若草稿确由这次失败产生且可以安全丢弃，
维护者手动删除该草稿后，在 Actions 中重跑发布 job。不要删除已经公开的
Release 或覆盖已分发资产：修复后发布新版本，避免破坏已记录的 SHA256。
如果 Release 已公开、仅后续 WinGet job 失败，只重跑失败的 WinGet job，
不要重跑全部 job；公开的 Release 不受该 job 失败影响。

本地检查（GoReleaser 版本与工作流一致）：

```powershell
go test -p=1 ./...
go vet ./...
.\scripts\test-winget-manifests.ps1
goreleaser check
goreleaser release --snapshot --clean
Get-FileHash .\dist\runinbg_windows_amd64.zip -Algorithm SHA256
```

Snapshot 不创建远程 Release；`--clean` 会清空本地 `dist`，不要把需要保留的
文件放在那里。与 `dist\checksums.txt` 比较哈希，并检查两个 ZIP 内容及 EXE。

## Scoop

尚无实际 bucket。发布首个稳定版本后，创建独立 bucket 仓库，将
[`runinbg.json.template`](../packaging/scoop/runinbg.json.template) 复制为其
`bucket/runinbg.json`：用版本号（不含 `v`）和已发布 ZIP 的 SHA256 替换
三个占位符，核对 URL、安装及卸载。将
[`excavator.yml.template`](../packaging/scoop/excavator.yml.template) 复制到该
bucket 的 `.github/workflows/excavator.yml`。这是 Scoop 官方 BucketTemplate 的
定时更新方式，四小时检查一次稳定 Release，也可手动触发；在 bucket 自身使用
`GITHUB_TOKEN` 的 `contents: write`，不需要向本仓库配置跨仓库 PAT。需允许
Actions 在 bucket 写入，并检查工作流结果；更新并不等于验证安装成功。

真实 bucket 创建、首版清单验证后，用户可以执行：

```powershell
scoop bucket add runinbg <实际的bucket仓库URL>
scoop install runinbg/runinbg
```

模板没有卸载钩子或 `persist` 指向作业数据。运行状态默认位于
`%LOCALAPPDATA%\runinbg` 或 `RUNINBG_HOME`，不在 Scoop 安装目录；仍需在真实
Scoop 环境验证安装、更新、卸载不会影响数据。

## WinGet

PackageIdentifier 为 `mksense.runinbg`，发布者暂按标识前缀填写为 `mksense`，
许可证为 `MIT`；尚未提交社区仓库。正式稳定版本公开成功后，同一工作流会下载
Release 的两个 ZIP 和 checksums，校验 SHA256，生成 WinGet 1.12.0 多文件清单，执行 `winget validate`，
并作为 Actions artifact 上传供人工检查。若生成或校验失败，该 job 失败；
已经公开的 GitHub Release 不会自动撤回。

如果需要为已有版本重新生成，可在 PowerShell 7 中下载该版本资产，手动运行
`scripts/new-winget-manifests.ps1`（参数见脚本），然后执行
`winget validate --manifest <生成目录>`；也可等待下一次发布。CI 需要可用的
`winget` 命令，若 runner 不提供它，生成 job 会失败，需先修复环境。

首次提交前须检查 ZIP portable 安装、别名、升级和卸载，按
[微软提交指南](https://learn.microsoft.com/windows/package-manager/package/repository)
将清单提交到 `microsoft/winget-pkgs` 并等待审核。此工作流不自动提交 PR，
也不表示包已收录。现有包后续可使用微软
[wingetcreate update](https://github.com/microsoft/winget-create/blob/main/doc/update.md)
生成更新 PR；如自动提交，使用仅限目标 fork 的 GitHub App 或 fine-grained PAT，
并单独确认 PR 实际创建与审核状态。不要在仓库提交凭据。

## 维护

- 调整架构：修改 `.goreleaser.yaml` 的 `goarch`，同步归档、Scoop 和 WinGet
  映射及验证；交叉编译成功不等于实际设备运行通过。
- 更新 Go：核对 `go.mod` 的最低版本、README 与 Actions 使用的 Go 版本，
  在 Windows 运行测试。
- 更新 GoReleaser 或 Actions：审查官方变更，更新固定版本及 Action 完整 SHA，
  重新运行 `check`、snapshot 和工作流验证。
- 添加渠道：使用相同已发布 ZIP 和 SHA256；先验证安装、更新、卸载和授权范围，
  再启用自动发布。不要把跨仓库凭据放在源码中。
