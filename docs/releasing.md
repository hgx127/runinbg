# 发布维护指南

## 发布流程

GoReleaser 2.20.6 构建 Windows AMD64/ARM64（CGO 关闭），注入版本、提交和构建时间，
分别打包带版本号的 ZIP 并生成带版本号的 SHA256 文件。ZIP 包含 EXE、中英文 README、
MIT 许可证及 YAML 依赖的许可证和声明。Scoop 和 WinGet 的文件保留，但本次发布不启用
这两个渠道。

先将变更提交、推送到 `dev`。该分支的 push 和指向 `main` 的 PR 会执行 Windows
测试、`go vet`、GoReleaser 检查和 snapshot 归档验证，不创建标签或 Release。
审查 README、CHANGELOG 和版本信息，确认 PR CI 通过后，使用 GitHub 的
**Create a merge commit** 合并 `dev` 到 `main`。

拉取合并后的 `main`，确认标签不存在，再执行：

```powershell
git switch main
git pull --ff-only origin main
git tag v0.1.0
git push origin v0.1.0
```

标签必须指向 `main` 上的提交。标签工作流先执行 CI，然后创建 Release 草稿、
上传并下载验证制品和校验和，最后公开草稿。查看 Actions 中的 Release 工作流及
[Releases](https://github.com/hgx127/runinbg/releases) 确认结果；snapshot 无法
预先验证 GitHub Release 的创建和上传。用户可运行 `runinbg version` 查询发布信息；
源码直接构建默认显示 `dev` / `unknown`。正式版本采用 `vMAJOR.MINOR.PATCH`，
预发布 tag 会标为 prerelease。

发布验证后，将 `main` 同步回 `dev` 并推送：

```powershell
git switch dev
git merge origin/main
git push origin dev
```

## 安全与失败恢复

发布 job 使用仓库内置 `GITHUB_TOKEN` 的 `contents: write`；其他权限关闭。
工作流拒绝已有 Release，包括已有草稿，不会自动覆盖资产；同 tag 工作流串行。
编译、测试、上传或公开草稿失败均为失败状态。未公开草稿不应提供给用户：
先检查 Actions 日志与草稿资产；若草稿确由这次失败产生且可以安全丢弃，
维护者手动删除该草稿后，在 Actions 中重跑发布 job。若标签上的工作流有缺陷，
先通过 PR 修复 `main` 上的工作流，再从 `main` 手动触发该工作流并指定原标签：

```powershell
gh workflow run release.yml --ref main -f tag=v0.1.0
```

手动运行会检出原标签，重新执行 CI，并验证该提交在 `main` 的历史中；不会移动标签。
工作流仍拒绝已有 Release。不要删除已经公开的 Release 或覆盖已分发资产：
修复后发布新版本，避免破坏已记录的 SHA256。
本地检查（GoReleaser 版本与工作流一致）：

```powershell
go test -p=1 ./...
go vet ./...
goreleaser check
goreleaser release --snapshot --clean
.\scripts\check-release-assets.ps1 -AssetsDirectory .\dist
.\scripts\test-scoop-manifest.ps1
```

Snapshot 不创建远程 Release；`--clean` 会清空本地 `dist`，不要把需要保留的
文件放在那里。与 `dist\checksums_<version>.txt` 比较哈希，并检查两个 ZIP 内容及 EXE。

## Scoop

Scoop is distributed through the public
[`hgx127/runinbg-scoop-bucket`](https://github.com/hgx127/runinbg-scoop-bucket)
repository. The initial `bucket/runinbg.json` is generated from the published
version and checksums with `scripts/new-scoop-manifest.ps1`. The template is
[`packaging/scoop/runinbg.json.template`](../packaging/scoop/runinbg.json.template);
its versioned archive and checksum names must match the GoReleaser assets.

For example, download the `v0.1.2` assets and generate the initial manifest:

```powershell
git clone https://github.com/hgx127/runinbg-scoop-bucket ..\runinbg-scoop-bucket
New-Item -ItemType Directory -Force .\scoop-assets | Out-Null
gh release download v0.1.2 --repo hgx127/runinbg `
  --pattern 'runinbg_0.1.2_windows_*.zip' `
  --pattern 'checksums_0.1.2.txt' `
  --dir .\scoop-assets
.\scripts\new-scoop-manifest.ps1 -Version 0.1.2 `
  -AssetsDirectory .\scoop-assets `
  -OutputPath ..\runinbg-scoop-bucket\bucket\runinbg.json
```

The bucket repo also contains
[`packaging/scoop/excavator.yml.template`](../packaging/scoop/excavator.yml.template)
as `.github/workflows/excavator.yml`. Excavator checks for GitHub releases every
four hours and can also be run manually. Its workflow uses the bucket's
`GITHUB_TOKEN` with `contents: write`; do not add a PAT. Ensure the repository
allows Actions write access and confirm the workflow updates the manifest.

The manifest has no uninstall hook or `persist` entry for job data. Job state
normally lives under `%LOCALAPPDATA%\runinbg` or `RUNINBG_HOME`, outside the
Scoop install directory. Test install and uninstall on Windows to confirm data
survives. An end-to-end upgrade requires a newer release than the current `v0.1.2`.

## WinGet

PackageIdentifier 为 `mksense.runinbg`，发布者暂按标识前缀填写为 `mksense`，
许可证为 `MIT`；尚未提交社区仓库。清单生成脚本、测试和工作流 job 保留，
但当前工作流禁用该 job，也不运行清单生成测试。将来启用前需重新验证现行
WinGet schema、工具和发布步骤。

如果需要为已有版本重新生成，可在 PowerShell 7 中下载该版本资产，手动运行
`scripts/new-winget-manifests.ps1`（参数见脚本），然后执行
`winget validate --manifest <生成目录>`。启用该 job 后 CI 需要可用的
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
