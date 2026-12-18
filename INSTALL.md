# 安装开发管理插件 dev-mgmt

把 [GitHub 仓库](https://github.com/fallingnight131/dev-mgmt-codex) 发给 Agent，并说明以下要求即可。

> 请按 INSTALL.md 为当前用户安装并验证 dev-mgmt。使用对应平台的正式发行包，暂不初始化项目。

插件使用 Codex 原生的本地插件市场。发行包包含 Skill、图标、操作指引和对应系统的 CLI。使用发行包只需要支持插件管理的 Codex CLI、Git 和解压工具，无需安装 Go 或启动 MCP 服务。安装成功后保留解压目录，Codex 将它作为本地市场来源。

## 1. 确认目标和已有安装

在项目以外的普通用户目录执行。检查 `git --version`、`codex plugin --help` 和 `codex plugin marketplace --help`，确认支持下文命令。用 `codex plugin marketplace list --json` 查找 `fallingnight-tools`，记录已有的 `root`。

- 首次安装建议把市场根目录固定为 `~/.local/share/dev-mgmt/marketplace`。Windows 的 `~` 对应当前用户目录。不要解压到业务仓库、临时目录或 Codex 缓存中。
- 已有本市场时，使用 `codex plugin list --marketplace fallingnight-tools --json` 查看插件、版本及来源。来源正确且版本一致时，先做第 4 步的自检，已经可用就结束。
- 同名市场指向其他项目、已有同名插件来自其他来源，或目的目录已有不明内容时，保留原文件和登记，向用户说明冲突。不要自动移除市场、改写个人插件清单或覆盖用户目录。
- 如曾用试验版安装器登记过插件，先查清旧来源。经用户同意才移除旧插件及其专属登记，保留其他条目、用户数据和备份。

## 2. 选择并校验发行包

从 [最新正式 Release](https://github.com/fallingnight131/dev-mgmt-codex/releases/latest) 选择平台 ZIP，同时下载同一版本的 `SHA256SUMS`。已下载文件时直接核对。下表以 [v0.1.1](https://github.com/fallingnight131/dev-mgmt-codex/releases/tag/v0.1.1) 为例。GitHub 自动生成的 Source code 压缩包不含编译好的程序。

| 系统 | x64 / x86_64 | ARM64 / aarch64 |
| --- | --- | --- |
| Windows | `dev-mgmt_0.1.1_windows_amd64.zip` | `dev-mgmt_0.1.1_windows_arm64.zip` |
| macOS | `dev-mgmt_0.1.1_darwin_amd64.zip` | `dev-mgmt_0.1.1_darwin_arm64.zip` |
| Linux | `dev-mgmt_0.1.1_linux_amd64.zip` | `dev-mgmt_0.1.1_linux_arm64.zip` |

Windows 可用 `[System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture` 查看系统架构，macOS 与 Linux 可用 `uname -sm`。Apple 芯片的 Mac 选 darwin_arm64。

1. 核对仓库名 `fallingnight131/dev-mgmt-codex`、发布标签和文件名。按完整文件名匹配校验清单中的唯一一行。
2. 在 Windows 用 `Get-FileHash -Algorithm SHA256`，macOS 用 `shasum -a 256`，Linux 用 `sha256sum` 计算所选 ZIP 的摘要。清单缺失、下载失败或摘要不一致时停止。校验值用于检查完整性，仍应核实发布来源。
3. 解压到新的空目录，保留隐藏目录 `.agents` 和程序的执行权限。核实以下结构后把整个目录放到第 1 步选定的稳定路径。以下路径均相对于市场根目录。

```text
.agents/plugins/marketplace.json
plugins/dev-mgmt/
├── plugin.json
├── bin/dev-mgmt              # Windows 为 dev-mgmt.exe
└── skills/workspace/
    ├── SKILL.md
    ├── agents/
    ├── assets/
    └── references/
```

确保 `plugin.json` 版本与发行版一致，市场中的 `source.path` 指向 `./plugins/dev-mgmt`。macOS 或 Linux 解压工具若未保留权限，只对已核验的 `plugins/dev-mgmt/bin/dev-mgmt` 恢复执行位，遵守系统安全提示。

## 3. 用 Codex 安装

以下命令适用于 PowerShell 和 Shell。第一条命令使用**同时包含 `.agents` 和 `plugins` 的目录**。选择其他位置时换成实际的绝对路径。GitHub 在此流程中只用于分发文件。

```sh
codex plugin marketplace add "$HOME/.local/share/dev-mgmt/marketplace" --json
codex plugin add dev-mgmt@fallingnight-tools --json
codex plugin list --marketplace fallingnight-tools --json
```

检查每条命令的退出码和 JSON。登记结果的 `marketplaceName` 应为 `fallingnight-tools`，`installedRoot` 应为核验过的市场根目录。安装结果的 `pluginId` 应为 `dev-mgmt@fallingnight-tools`，记下 `installedPath`。仅查询这个市场，避免其他市场响应慢导致误判。

## 4. 验证后交付

- 列表中应当只有一个对应的安装条目，`installed` 和 `enabled` 均为 `true`。检查版本和来源目录。
- 使用安装回执中 `installedPath` 下的 `bin/dev-mgmt`（Windows 为 `bin/dev-mgmt.exe`）运行 `doctor`。在普通目录里检查退出码、`ok`、`version` 和 Git 版本。`initialized: false` 表示该目录尚未接管，属于正常结果。
- 重新加载插件或使用新会话确认 `dev-mgmt:workspace` 可用。必要时用 Codex 的 `skills/list` 查询。无法验证的项目需如实说明。
- 向用户报告已安装版本、来源、验证结果和待处理问题。用户单独要求接管项目时，才进入工作区初始化流程。

## 升级与回退

用户要求升级时，先确认已有市场确实属于本插件。将新版本解压到独立目录，完成校验并运行其中的 `doctor`。确认相关命令与监听进程已结束，备份当前市场目录，用完整新目录替换原路径下的内容。保持市场根路径不变，不把新文件覆盖混入旧目录。再执行第 3、4 步，确认新版本已进入缓存。

Windows 上快速重复安装时，若 Codex 明确报告 `failed to back up plugin cache entry` 和 `os error 5`，可能有进程仍占用旧缓存。先检查目标市场的安装状态，确认相关命令、监听和会话已退出。需要重装时稍候再试，最多重试两次。仍失败时保留原目录并报告错误，不自行强制终止进程或删除缓存。

本地目录市场的升级需要更换发行包。`codex plugin marketplace upgrade` 用于刷新 Git 来源，不能替本地目录下载 ZIP。若升级失败，保留失败信息和原包，恢复旧目录到原路径，重新添加插件并核对版本。不要修改 Codex 的缓存来恢复插件。

## 卸载

仅在用户要求时执行，先结束相关命令和监听进程。

```sh
codex plugin remove dev-mgmt@fallingnight-tools --json
codex plugin list --marketplace fallingnight-tools --json
```

确认已安装列表中没有该插件。若用户也要取消市场登记，并确认没有其他插件共用该来源，再运行 `codex plugin marketplace remove fallingnight-tools --json`。市场源目录仍留在本机。卸载不应清理项目工作区、任务、记忆、身份库、秘密或其他插件。

## 从源码开发

只有开发者需要 Go 1.26 或更高版本。在源码仓库根目录运行 `go run ./cmd/release`，生成 `dist/` 下的六个完整市场 ZIP 和 `SHA256SUMS`，再按第 2 步开始验证。也可以在构建成功后用当前仓库作为开发用的本地市场。开发目录和正式包使用同一市场名，测试时请使用隔离的用户目录。直接登记未经构建的源码目录会缺少 `bin` 中的 CLI。
