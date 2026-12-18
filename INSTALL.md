# 安装 dev-mgmt 0.1.0

将 [项目仓库](https://github.com/fallingnight131/dev-mgmt-codex) 发给 Agent，并说明「请按 INSTALL.md 为当前用户安装并验证 dev-mgmt。暂时不要初始化项目」。只安装插件，不启用其他服务，不改动业务仓库。

## 给安装 Agent

1. 核实仓库为 `fallingnight131/dev-mgmt-codex`。检查系统、架构、Git 与 `codex plugin --help`。需要支持本机插件安装的 Codex CLI。检查 `codex plugin list --json` 及用户的 `~/.agents/plugins/marketplace.json`。其他来源的同名插件或个人目录损坏时保留现场。
2. 有对应 [Release](https://github.com/fallingnight131/dev-mgmt-codex/releases) 时，优先使用同一标签下的脚本和发布包。核对 v0.1.0、操作系统和 CPU。下载报错或校验异常应停止，不要运行未核实的文件。标签尚未发布而用户指定了可信源码时，改用下方的源码入口。
3. 已有本地 ZIP 和 `SHA256SUMS` 时直接使用本地包，不重复下载。包里的程序已包含插件清单和完整 Skill。无需安装 Rust、Node.js、Go 或独立 MCP 服务。
4. 若为首次安装，安装器在当前用户目录建立个人插件清单。已有个人清单会备份后合并，保留其他插件。程序从内嵌资源写入 `~/.dev-mgmt/plugins/dev-mgmt/`，调用 `codex plugin add`，核对缓存文件、启用状态和自检结果。无需把 GitHub 地址登记为插件市场来源。重复安装同一个包使用相同来源目录。
5. 输出中的 `plugin_id` 包含实际个人目录名，`cli` 指向已安装的程序。复核安装回执及新会话对 `dev-mgmt:workspace` 的发现情况，并在正常项目目录执行缓存程序的 `doctor`。若当前客户端仍显示旧列表，提示重新加载或新开会话并复验。不要用伪造回执代替。
6. 安装结束后报告版本、核验情况和缺项。仅当用户在具体项目里提出初始化请求，才进入项目接管流程。

## 在下载的源码根目录使用脚本

PowerShell 脚本适用于 Windows，Shell 脚本适用于 macOS 与 Linux。按下表选择一种输入。从可信的 `main` 源码安装且对应版本尚未发布时，使用 `-FromSource` 或 `--source`。不带参数时脚本会下载指定版本的发行包和校验清单。可分别加 `-CheckOnly` 或 `--check` 查看计划。

| 输入 | Windows PowerShell | macOS 和 Linux |
| --- | --- | --- |
| GitHub 发行包 | `./scripts/install.ps1` | `sh ./scripts/install.sh` |
| 本地包目录 | `./scripts/install.ps1 -ArchiveDirectory ./dist` | `sh ./scripts/install.sh --archives ./dist` |
| 可信源码 | `./scripts/install.ps1 -FromSource` | `sh ./scripts/install.sh --source` |

源码方式需要 Go 1.26 或更高版本，以及读取 Go 模块依赖的能力。源码和发布版均关闭 CGO。Shell 发行包方式使用 curl、unzip 和 sha256sum 或 shasum。脚本文件需要在运行前审阅，遵守系统执行策略。校验值用于核对下载完整性，来源信任需单独核实。

## 已解压的 ZIP

在解压目录执行。运行前核对压缩包文件名对应的 SHA-256。Windows 可使用 `Get-FileHash -Algorithm SHA256`。先不传确认参数查看安装位置。

```powershell
./dev-mgmt.exe install
'{"confirm":true}' | ./dev-mgmt.exe install --input -
```

```sh
./dev-mgmt install
./dev-mgmt install --json '{"confirm":true}'
```

## 更新与卸载

更新时先核实当前来源与版本，再用新包执行安装，并检查新会话载入的版本。客户端缓存仍在使用时先结束相应调用并重试。个人目录备份在 `~/.dev-mgmt/catalog-backups/`。

用户明确要求卸载时，先查询实际插件 ID，按客户端帮助运行 `codex plugin remove <实际插件ID>`。卸载后检查个人清单中是否仍有条目。移除本插件的来源登记与本机文件前，核实没有其他安装引用并取得相应授权。不要删除整个个人清单、身份库、凭据、项目工作区或任何业务数据。
