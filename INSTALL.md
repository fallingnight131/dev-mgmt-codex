# 安装开发管理插件 dev-mgmt

把[仓库链接](https://github.com/fallingnight131/dev-mgmt-codex)发给 Agent，附上这句话即可。

> 请按 INSTALL.md 为当前用户安装或升级 dev-mgmt，使用最新正式版，保留其他插件和项目数据。完成后验证插件，暂不初始化项目。

从 v0.3.1 起，发行包是一个独立的[本地插件市场](https://developers.openai.com/plugins/build/plugins#add-a-marketplace-from-the-cli)。Codex 负责登记、安装和卸载。需要支持插件管理的 Codex、Git 和解压工具。发行包已包含当前平台的程序，无需 Go、MCP 或独立安装器。

## 1. 检查已有安装和存放位置

在源码仓库和解压目录之外运行检查，避免把当前目录的市场误认成已登记的来源。

```sh
git --version
codex plugin --help
codex plugin marketplace --help
codex plugin marketplace list --json
```

对相关市场运行 `codex plugin list --marketplace "<实际市场名>" --json`。记录同名插件的来源、ID、版本和启用状态。已安装目标版本时先执行第 5 步，验证通过即可结束。已有旧版时按[升级与迁移](#升级与迁移)处理。同名市场来自其他位置、目录内存在未知文件或有未确认的路径链接时，先查明归属，勿覆盖或重复登记。

下文 `<CODEX_HOME>` 指当前客户端使用的 [Codex 数据目录](https://learn.chatgpt.com/docs/config-file/environment-variables)，通常是 `~/.codex`。尊重已有配置，不为装一个插件修改全局环境变量。以下目录约定中，插件源的位置可以自选。

| 内容 | 位置 |
| --- | --- |
| 独立市场源 | 优先沿用已核实的专属目录或用户指定的目录。全新安装默认用 `<CODEX_HOME>/marketplaces/dev-mgmt-codex/` |
| 实际加载的副本 | 以 `codex plugin add` 返回的 `installedPath` 为准，由 Codex 管理 |
| 跨项目 Git 身份 | 首次保存时写入 `<CODEX_HOME>/dev-mgmt/git-identities.yaml`，旧库兼容规则见下文 |
| 项目配置、记忆、数据和日志 | 保留在各自工作区，安装过程不创建这些文件 |

例如用户指定 D 盘的工具目录时，可用 `D:\Tools\Codex\marketplaces\dev-mgmt-codex`。这只决定插件源的位置。Codex 自己的配置和缓存仍跟随客户端。不要把文件散放到盘符根目录或用户主目录，不创建或合并 `~/.agents/plugins/marketplace.json`，不手工修改 `config.toml` 或 `plugins/cache/`。

## 2. 下载并验证正式版

从 [GitHub Releases](https://github.com/fallingnight131/dev-mgmt-codex/releases/latest) 下载对应平台的 ZIP 和同版本 `SHA256SUMS`。下表以 v0.3.1 的命名为例，版本以实际标签为准。GitHub 的 Source code 包和未构建的 Git 仓库缺少可执行文件，请勿直接登记它们。

| 系统 | x64 / x86_64 | ARM64 / aarch64 |
| --- | --- | --- |
| Windows | `dev-mgmt_0.3.1_windows_amd64.zip` | `dev-mgmt_0.3.1_windows_arm64.zip` |
| macOS | `dev-mgmt_0.3.1_darwin_amd64.zip` | `dev-mgmt_0.3.1_darwin_arm64.zip` |
| Linux | `dev-mgmt_0.3.1_linux_amd64.zip` | `dev-mgmt_0.3.1_linux_arm64.zip` |

1. Windows 用 `[System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture` 判断架构，macOS 和 Linux 用 `uname -sm`。Apple 芯片的 Mac 选 darwin_arm64。
2. 在目标目录旁的专用暂存目录中下载。核对仓库 `fallingnight131/dev-mgmt-codex`、发布标签和完整文件名。用 `Get-FileHash -Algorithm SHA256`、`shasum -a 256` 或 `sha256sum` 计算摘要，要求清单中恰好有一条对应记录且摘要匹配。缺失、重复或不一致时停止。
3. 解压到新的空目录，保留隐藏目录和程序执行位。拒绝越界路径、链接和重复条目。校验 `plugin.json` 的名称、版本及平台，运行包内程序的 `doctor`。仅当解压工具丢失执行位时，给已校验的 macOS 或 Linux 程序补上执行权限。

```text
发行包根目录/
├── .agents/plugins/marketplace.json    专属于本包
├── plugins/dev-mgmt/
│   ├── plugin.json
│   ├── bin/dev-mgmt                   Windows 为 dev-mgmt.exe
│   └── skills/workspace/
├── README.md
├── INSTALL.md
└── THIRD_PARTY_NOTICES.txt
```

## 3. 登记本地市场

检查包内市场名为 `dev-mgmt-codex`，仅含 `dev-mgmt`，`source.source` 为 `local`，`source.path` 为 `./plugins/dev-mgmt`。旧包若含 `.codex/plugins/dev-mgmt/`，请重新核对版本，勿将旧包直接展开到用户目录。

将解压后的**整个目录**放到第 1 步选定的长期位置。把下方占位符换成同时包含 `.agents/` 和 `plugins/` 的绝对路径。首次登记执行第一条命令。已登记同一来源时只执行第二条。

```sh
codex plugin marketplace add "<发行包解压目录的绝对路径>" --json
codex plugin marketplace list --json
```

核实市场名唯一且 `root` 指向选定目录。保留该目录供升级、重新安装及校验来源使用。不要登记用户主目录、下载暂存目录、市场 JSON 文件或单个插件的子目录。

## 4. 安装插件

```sh
codex plugin add dev-mgmt@dev-mgmt-codex --json
codex plugin list --marketplace dev-mgmt-codex --json
```

核对退出码、回执中的 `pluginId`、`version` 和 `installedPath`。列表中应恰有一个该插件的安装条目，来源指向选定目录下的 `plugins/dev-mgmt/`，版本正确，`installed` 和 `enabled` 均为 `true`。如需保留用户原先的禁用状态，请在迁移前与用户确认。

## 5. 验证和回退

- 从安装回执的 `installedPath` 运行 `bin/dev-mgmt doctor`，Windows 使用 `bin/dev-mgmt.exe doctor`。检查退出码、`ok`、`version` 和 Git 版本。普通目录显示 `initialized: false` 正常。
- 在新会话或刷新后的 `skills/list` 核对只有一个启用的 `dev-mgmt:workspace`，技能和图标位于安装副本内。对照安装前记录，确认其他插件的来源、文件、版本和启用状态未变。报告版本、实际来源目录和安装路径。
- Windows 重装若同时遇到 `failed to back up plugin cache entry` 和 `os error 5`，先核对本插件是否被占用，稍候最多重试两次。不要强制结束其他程序。

### 升级与迁移

先校验新版并备份本插件的原来源，记录原插件 ID、版本、启用状态和相关登记。只处理用户要求升级或迁移的副本。保留其他插件、原个人清单、用户文件和项目数据。

- **同一独立市场升级**。在相同路径整目录替换本插件的已确认来源，保留旧目录备份。复核登记后重新执行第 4、5 步。`marketplace upgrade` 无法替用户下载新版 ZIP。
- **从 v0.1.2 至 v0.3.0 的个人市场迁移**。第 3 步登记新来源后，先核对旧 ID 的项目级引用。用 `codex plugin remove "dev-mgmt@<原市场名>" --json` 只卸载旧 ID，随即执行第 4、5 步，避免两份技能和钩子同时生效。保留原个人市场及源文件，无需改写个人清单。旧条目仍可能显示为可安装。切勿移除共用市场。
- **从 v0.1.0 或 v0.1.1 的独立市场迁移**。旧源一般在 `~/.local/share/dev-mgmt/marketplace`，以实际登记为准。使用上面的旧 ID 迁移流程。仅在用户要求清理、且核实旧市场专属于本插件后，才解除旧登记。
- **失败回退**。核对备份和期间的用户修改。只撤销本次新增的插件安装和专属登记，恢复本次替换的目录。若旧插件已卸载，按原 ID 从原来源重装并核实原状态。不要清空缓存、删除身份库或替换整个个人清单。

**身份库兼容**。`DEV_MGMT_HOME` 指定的绝对目录优先。未指定时，只有旧库 `~/.dev-mgmt/git-identities.yaml` 则沿用，只有新库则使用新库。两处都有时请用户指定 `DEV_MGMT_HOME`，不自动合并。首次安装、检查或卸载不会创建或移除身份库。项目内的 `.dev-mgmt/local/git-identities.yaml` 继续保存绑定。

### 审核可选的会话钩子

本版由 `plugin.json` 声明三个本地命令钩子。它们使用随包的 `bin/dev-mgmt hook`，Windows 通过 PowerShell 调用 `bin/dev-mgmt.exe hook`。不需要常驻服务，也不修改项目的 `AGENTS.md`。

| 钩子 | 作用 |
| --- | --- |
| `UserPromptSubmit` | 在已绑定的项目会话中识别服务启停等请求，补充运维分派、查图、收件或交接检查提示 |
| `Stop` | 按轮次 ID 去重记录已完成交互，按项目设置从客户端提供的答复中提取图片片段 |
| `PostCompact` | 辅助统计可见的自动压缩，同一轮只记一次 |

钩子从标准输入接收事件。只在已接管项目中按绑定工作，不读取聊天文件，不存提示词或整段答复。`figures.capture_inline` 默认开启，可在接管项目的 `.dev-mgmt/workspace.yaml` 关闭。开启时可提取 Mermaid、SVG 和本地图片链接，暂存能读到的工作区图片原件、代码块、来源会话与轮次，供 Agent 脱敏复核。临时副本位于 `.dev-mgmt/local/figure-inbox/`。无法判断像素内容，受限项目请先关闭自动收件。计数保存在工作区 `.dev-mgmt/state/session-rotations/`。钩子不联网、不发送消息、不执行服务操作、不创建或归档会话。

安装后在 Codex 桌面端打开「设置 → Hooks」或输入框中的审核入口。CLI 使用 `/hooks`。核对来源为已安装的 `dev-mgmt@dev-mgmt-codex` 和命令后，由用户决定是否信任。安装者不代替用户批准。插件更新后如提示重新审核，重复核对。详见 [Codex 插件钩子说明](https://learn.chatgpt.com/docs/hooks#plugin-bundled-hooks)。

未启用钩子时仍可显式使用 `dev-mgmt:workspace` 技能。展示前由 Agent 执行 `figure save`，历史图片按授权使用 `figure collect` 补录。用 `status` 和 `ops route` 核对运维目标，使用 `rotation check` 补录可核实的已完成轮次。历史不完整时按估算处理。已有会话若仍加载旧版技能，请刷新插件或重启客户端后核对版本。

### 旧工作区兼容

升级后原项目可以继续使用，安装本身不触发初始化、改写 `AGENTS.md`、移动仓库、切分支或归档会话。

v0.3.0 增加[项目图册](plugins/dev-mgmt/skills/workspace/references/figures.md)。升级不扫描旧会话，不创建空图册，不重写已有工作区配置。旧工作区未指定 `figures` 时使用默认值。使用图册后，请让各会话统一使用新版 CLI，避免旧版覆写时丢失图册字段。回退前备份 `.dev-mgmt/artifacts/`、`.dev-mgmt/local/figure-inbox*`、`artifacts/figures/` 和关联原件，保留移交记录。旧版不能维护新版图册，禁止用旧 CLI 继续写入含图册数据的成果索引。

已有工作区自动使用缺省轮换策略，原配置保留。旧版运维计划须由当前运维重新生成并核对授权。升级不会启动或重启业务服务。

从 v0.2.0 起，新工作区默认按需预览。已有项目保留原配置、监听和旧脚本，先让运维核对活动验收、占用、旧部署回执和 `auto_include_new_tasks`。旧版个人集成预览仍可使用。切换多实例前按[运行方案和脚本协议](plugins/dev-mgmt/skills/workspace/references/operations.md)另行适配和复核。禁止把 `source: preview` 直接改名后就运行。升级不会自动创建、覆盖或停止现有实例。回退插件前先由运维核实并按授权交接新版实例和队列，旧 CLI 无法管理这些记录。

已有项目可单独补做交接。需要把原先登记为 `.` 的根仓库迁入 `repos/<仓库ID>/` 时，选择整理式初始化并核对迁移清单。只需同步主会话标题、绑定运维或补做历史交接时，先用 `init sessions` 核对范围和实际回执，无需重复搬迁。

首次接入项目时，按[项目接管指引](plugins/dev-mgmt/skills/workspace/references/setup.md)由用户选择模式并裁决冲突。使用 CLI 的已有脚本也需要先执行 `init plan`，将实际计划标识和选择传给 `init apply`。单独传 `confirm: true` 不足以执行新版初始化。

## 6. 卸载

用户要求卸载时，先核对目标 ID，再执行以下命令。旧版用原市场名替换 `dev-mgmt-codex`。

```sh
codex plugin remove dev-mgmt@dev-mgmt-codex --json
codex plugin list --marketplace dev-mgmt-codex --json
```

若还要求移除专属市场，先确认登记路径属于本插件且没有其他插件依赖它，再运行 `codex plugin marketplace remove dev-mgmt-codex --json` 并核实登记已消失。解除登记后仍可能保留本地源文件。删除文件需要另行确认范围，保留其他插件、身份库、项目和本机数据。
