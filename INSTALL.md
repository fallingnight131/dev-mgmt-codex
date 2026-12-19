# 安装开发管理插件 dev-mgmt

把[仓库链接](https://github.com/fallingnight131/dev-mgmt-codex)发给 Agent，附上这句话即可。

> 请按 INSTALL.md 为当前用户安装或升级 dev-mgmt，使用最新正式版，保留其他插件和项目数据。完成后验证插件，暂不初始化项目。

安装采用 [Codex 个人插件布局](https://developers.openai.com/plugins/build/plugins#install-a-local-plugin-manually)。需要支持插件管理的 Codex、Git 和解压工具。发行包包含当前平台的程序，不需要 Go、MCP 或独立安装器。

## 1. 确认用户目录与已有插件

`~` 指用户主目录，在 PowerShell 和常见 Shell 中可以用 `$HOME`。先确认当前用户、Codex 配置和实际路径。自定义 `CODEX_HOME` 时核对客户端实际发现的市场和安装回执，避免猜测缓存路径。

| 位置 | 用途 |
| --- | --- |
| `~/.agents/plugins/marketplace.json` | 个人市场共享清单，已有文件只合并目标条目 |
| `~/.codex/plugins/dev-mgmt/` | 本插件的稳定来源，包含 `plugin.json`、`skills/` 和 `bin/` |
| `~/.codex/plugins/cache/` | Codex 管理的安装副本，勿手动修改、复制或清空 |

在源码仓库之外的普通目录中运行以下检查。同名仓库市场可能影响发现结果。

```sh
git --version
codex plugin --help
codex plugin marketplace --help
codex plugin marketplace list --json
```

- 读取个人清单，记录市场名、已有插件和各自来源。对相关市场运行 `codex plugin list --marketplace "<实际市场名>" --json`，记录已安装项、版本和启用状态。保留其他插件的配置、清单条目与源文件。
- 已有个人安装且版本一致时先做第 5 步，验证通过即结束。旧版独立市场安装先读第 4 步的迁移说明。
- 修改前将原清单、旧插件目录及相关登记信息备份到用户私有位置。遇到无法解析的清单、重复条目、未知同名目录、其他来源的同名插件、路径穿过链接或用户文件有未核实的修改时，保留原状，先核对归属。

## 2. 下载并验证正式版

从 [最新正式 Release](https://github.com/fallingnight131/dev-mgmt-codex/releases/latest) 下载对应的 ZIP 和同一版本的 `SHA256SUMS`。下表以 [v0.3.0](https://github.com/fallingnight131/dev-mgmt-codex/releases/tag/v0.3.0) 为例。GitHub 的 Source code 压缩包没有编译好的程序。开发仓库的 `plugins/dev-mgmt/` 布局只用于源码开发和构建。

| 系统 | x64 / x86_64 | ARM64 / aarch64 |
| --- | --- | --- |
| Windows | `dev-mgmt_0.3.0_windows_amd64.zip` | `dev-mgmt_0.3.0_windows_arm64.zip` |
| macOS | `dev-mgmt_0.3.0_darwin_amd64.zip` | `dev-mgmt_0.3.0_darwin_arm64.zip` |
| Linux | `dev-mgmt_0.3.0_linux_amd64.zip` | `dev-mgmt_0.3.0_linux_arm64.zip` |

1. Windows 用 `[System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture` 判断架构，macOS 和 Linux 用 `uname -sm`。Apple 芯片的 Mac 选 darwin_arm64。
2. 核对仓库 `fallingnight131/dev-mgmt-codex`、发布标签和完整文件名。用 `Get-FileHash -Algorithm SHA256`、`shasum -a 256` 或 `sha256sum` 计算 ZIP 的摘要，要求校验清单中恰好有一条对应记录且摘要匹配。缺失、重复或不一致时停止。
3. 解压到新的空暂存目录，保留隐藏目录和程序执行位。**不要直接解压到用户主目录**，这会覆盖共享清单和同名文件。拒绝越界路径、链接和重复条目。核对清单版本、程序与平台，运行包内程序的 `doctor`。仅当解压工具丢失执行位时，给已校验的 macOS 或 Linux 程序补上执行权限。

```text
发行包/
├── .agents/plugins/marketplace.json    个人清单模板
├── .codex/plugins/dev-mgmt/
│   ├── plugin.json
│   ├── bin/dev-mgmt                   Windows 为 dev-mgmt.exe
│   └── skills/workspace/
│       ├── SKILL.md
│       ├── agents/
│       ├── assets/
│       └── references/
├── README.md
├── INSTALL.md
└── THIRD_PARTY_NOTICES.txt
```

## 3. 放置插件并合并清单

1. 只将发行包中的 `.codex/plugins/dev-mgmt/` 完整放到 `~/.codex/plugins/dev-mgmt/`。升级时先检查旧版来源、备份并整体替换这一层目录，避免新旧文件混用。不要覆盖整个 `.codex/`、`plugins/` 或 `.agents/`。
2. 个人清单不存在时，创建缺少的父目录，将包内 `.agents/plugins/marketplace.json` 作为初始清单。模板的市场名为 `fallingnight-tools`。
3. 个人清单已存在时，沿用原来的顶层 `name`、展示信息、其他字段和插件顺序。只取模板中名为 `dev-mgmt` 的条目，缺少时追加，已确认是同一来源时仅更新本插件所需字段。保留用户策略和扩展字段，不重复添加。清单中的 `source.source` 为 `local`，`source.path` 为 `./.codex/plugins/dev-mgmt`，相对于个人市场根目录 `~` 解析。
4. 先序列化为 UTF-8 JSON 并校验，复核其他条目未变。写回前校验原文件仍与读入版本一致，发现变化先重新读取合并。使用同目录临时文件原子替换，保留权限。不要直接编辑 Codex 的 `config.toml`。

## 4. 让 Codex 安装

Codex 可自动发现个人清单。用 `codex plugin marketplace list --json` 确认目标市场唯一且 `root` 为用户主目录。无须把主目录再次登记为独立市场。未发现时先核对清单、当前用户与版本，再刷新或重启客户端。

首次采用随包模板时运行下列命令。共用清单请将两处 `fallingnight-tools` 换成清单中实际的 `name`。

```sh
codex plugin add dev-mgmt@fallingnight-tools --json
codex plugin list --marketplace fallingnight-tools --json
```

核对退出码、返回的 `pluginId` 和 `installedPath`。列表可包含其他插件，只要求目标插件恰有一个已安装条目，来源指向本机个人插件目录，版本正确，`installed` 与 `enabled` 均为 `true`。

### 从 v0.1.0 或 v0.1.1 独立市场迁移

旧版一般登记在 `~/.local/share/dev-mgmt/marketplace`。以实际登记和清单为准。只在用户要求迁移或升级该插件时处理。

- 确认旧源确实属于本插件，备份并记录原路径、市场名、清单及启用状态。先在暂存目录验证新版。若旧市场与新个人市场同名，确认旧源为只含本插件的独立本地市场后，在启用个人清单**之前**用 `codex plugin marketplace remove fallingnight-tools --json` 解除该旧登记。保留旧源供回退。不要对个人市场或共用市场执行此命令。
- 继续第 3、4 步。新旧市场同名时，插件 ID 保持不变。已有个人市场使用不同名称时，用其实际名称安装，核对旧 ID 的项目级引用。验证新安装后只处理已确认的旧版插件和专属登记，避免两个 ID 同时生效。其他插件共用旧源时保留整个市场。发现来源冲突或无法单独处理时，先向用户说明影响。
- 用户要求保留的文件、项目记忆、身份、业务仓库和其他插件不随迁移移动。完成验证后可将本插件的旧独立源归入私有备份。未经授权不删除旧文件。

## 5. 验证、升级与回退

- 使用安装回执中的 `installedPath` 运行 `bin/dev-mgmt doctor`，Windows 使用 `bin/dev-mgmt.exe doctor`。检查退出码、`ok`、`version` 和 Git 版本。普通目录显示 `initialized: false` 正常。
- 新会话或刷新后的 `skills/list` 应发现唯一启用的 `dev-mgmt:workspace`，来源和图标位于已安装的副本内。对照迁移前清单，确认其他插件的来源、文件、版本和启用状态未变。报告当前版本、路径和验证结果。
- 后续升级替换个人插件目录并合并本插件条目，然后重新执行第 4、5 步。`marketplace upgrade` 不负责更新本地 ZIP。Windows 快速重复安装若报告 `failed to back up plugin cache entry` 和 `os error 5`，先检查本插件是否被占用，稍候再重试，最多两次。不要强制结束其他程序。
- 升级失败时，只回退本次触及的文件和登记。复核备份及期间的用户修改，保留新增内容。恢复旧目录和本插件原条目，必要时用 `codex plugin marketplace add "<旧独立市场绝对路径>" --json` 恢复原先的独立来源，按原 ID 重新安装并复核。不清空整个个人清单或缓存。

### 审核可选的会话钩子

本版由 `plugin.json` 声明三个本地命令钩子。它们使用随包的 `bin/dev-mgmt hook`，Windows 通过 PowerShell 调用 `bin/dev-mgmt.exe hook`。不需要常驻服务，也不修改项目的 `AGENTS.md`。

| 钩子 | 作用 |
| --- | --- |
| `UserPromptSubmit` | 在已绑定的项目会话中识别服务启停等请求，补充运维分派、查图、收件或交接检查提示 |
| `Stop` | 按轮次 ID 去重记录已完成交互，按项目设置从客户端提供的答复中提取图片片段 |
| `PostCompact` | 辅助统计可见的自动压缩，同一轮只记一次 |

钩子从标准输入接收事件。只在已接管项目中按绑定工作，不读取聊天文件，不存提示词或整段答复。`figures.capture_inline` 默认开启，可在接管项目的 `.dev-mgmt/workspace.yaml` 关闭。开启时可提取 Mermaid、SVG 和本地图片链接，暂存能读到的工作区图片原件、代码块、来源会话与轮次，供 Agent 脱敏复核。临时副本位于 `.dev-mgmt/local/figure-inbox/`。无法判断像素内容，受限项目请先关闭自动收件。计数保存在工作区 `.dev-mgmt/state/session-rotations/`。钩子不联网、不发送消息、不执行服务操作、不创建或归档会话。

安装后在 Codex 桌面端打开「设置 → Hooks」或输入框中的审核入口。CLI 使用 `/hooks`。核对来源为已安装的 `dev-mgmt@实际市场名` 和命令后，由用户决定是否信任。安装者不代替用户批准。插件更新后如提示重新审核，重复核对。详见 [Codex 插件钩子说明](https://learn.chatgpt.com/docs/hooks#plugin-bundled-hooks)。

未启用钩子时仍可显式使用 `dev-mgmt:workspace` 技能。展示前由 Agent 执行 `figure save`，历史图片按授权使用 `figure collect` 补录。用 `status` 和 `ops route` 核对运维目标，使用 `rotation check` 补录可核实的已完成轮次。历史不完整时按估算处理。已有会话若仍加载旧版技能，请刷新插件或重启客户端后核对版本。

### 从 v0.1.2 至 v0.2.0 升级

这些版本均使用个人插件目录。复用现有市场和插件 ID，按上面的步骤只更新本插件，清单条目相同时保留原文件。无需解除个人市场登记。升级后原项目可以继续使用，安装本身不触发初始化、改写 `AGENTS.md`、移动仓库、切分支或归档会话。

v0.3.0 增加[项目图册](https://github.com/fallingnight131/dev-mgmt-codex/blob/v0.3.0/plugins/dev-mgmt/skills/workspace/references/figures.md)。升级不扫描旧会话，不创建空图册，不重写已有工作区配置。旧工作区未指定 `figures` 时使用默认值。使用图册后，请让各会话统一使用新版 CLI，避免旧版覆写时丢失图册字段。回退前备份 `.dev-mgmt/artifacts/`、`.dev-mgmt/local/figure-inbox*`、`artifacts/figures/` 和关联原件，保留移交记录。旧版不能维护新版图册，禁止用旧 CLI 继续写入含图册数据的成果索引。

已有工作区自动使用缺省轮换策略，原配置保留。旧版运维计划须由当前运维重新生成并核对授权。升级不会启动或重启业务服务。

从 v0.2.0 起，新工作区默认按需预览。已有项目保留原配置、监听和旧脚本，先让运维核对活动验收、占用、旧部署回执和 `auto_include_new_tasks`。旧版个人集成预览仍可使用。切换多实例前按[运行方案和脚本协议](https://github.com/fallingnight131/dev-mgmt-codex/blob/v0.3.0/plugins/dev-mgmt/skills/workspace/references/operations.md)另行适配和复核。禁止把 `source: preview` 直接改名后就运行。升级不会自动创建、覆盖或停止现有实例。回退插件前先由运维核实并按授权交接新版实例和队列，旧 CLI 无法管理这些记录。

已有项目可单独补做交接。需要把原先登记为 `.` 的根仓库迁入 `repos/<仓库ID>/` 时，选择整理式初始化并核对迁移清单。只需同步主会话标题、绑定运维或补做历史交接时，先用 `init sessions` 核对范围和实际回执，无需重复搬迁。

首次接入项目时，按[项目接管指引](https://github.com/fallingnight131/dev-mgmt-codex/blob/v0.3.0/plugins/dev-mgmt/skills/workspace/references/setup.md)由用户选择模式并裁决冲突。使用 CLI 的已有脚本也需要先执行 `init plan`，将实际计划标识和选择传给 `init apply`。单独传 `confirm: true` 不足以执行新版初始化。

## 6. 卸载

仅在用户明确要求时，按实际市场名执行 `codex plugin remove dev-mgmt@fallingnight-tools --json`，再用 `codex plugin list --marketplace fallingnight-tools --json` 核实。原生卸载可保留个人清单与源文件。如果用户还要求移除源文件，只处理清单里的本插件条目和确认归属的 `~/.codex/plugins/dev-mgmt/`，保留其他插件、个人清单、工作区、身份和本机数据。
