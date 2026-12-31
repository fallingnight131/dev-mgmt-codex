# 安装开发管理插件 dev-mgmt

把[仓库链接](https://github.com/fallingnight131/dev-mgmt-codex)发给 Agent，附上这句话即可。

> 请按 INSTALL.md 为当前用户安装或升级 dev-mgmt，使用最新正式版，保留其他插件和项目数据。完成后验证插件，告诉我哪些 Hooks 还需要审核以及在哪里操作。暂不初始化项目。

从 v0.3.1 起，发行包是一个独立的[本地插件市场](https://developers.openai.com/plugins/build/plugins#add-a-marketplace-from-the-cli)。Codex 负责登记、安装和卸载。需要支持插件管理的 Codex、Git 和解压工具。发行包已包含当前平台的程序，无需 Go、MCP 或独立安装器。

## 1. 检查已有安装和存放位置

在源码仓库和解压目录之外运行检查，避免把当前目录的市场误认成已登记的来源。

```sh
git --version
codex plugin --help
codex plugin marketplace --help
codex plugin marketplace list --json
```

对相关市场运行 `codex plugin list --marketplace "<实际市场名>" --json`。记录同名插件的来源、ID、版本和启用状态。已安装目标版本时直接执行第 5 步，仍要核对和报告 Hooks。已有旧版时按[升级与迁移](#升级与迁移)处理。同名市场来自其他位置、目录内存在未知文件或有未确认的路径链接时，先查明归属，勿覆盖或重复登记。

下文 `<CODEX_HOME>` 指当前客户端使用的 [Codex 数据目录](https://learn.chatgpt.com/docs/config-file/environment-variables)，通常是 `~/.codex`。尊重已有配置，不为装一个插件修改全局环境变量。以下目录约定中，插件源的位置可以自选。

| 内容 | 位置 |
| --- | --- |
| 独立市场源 | 优先沿用已核实的专属目录或用户指定的目录。全新安装默认用 `<CODEX_HOME>/marketplaces/dev-mgmt-codex/` |
| 实际加载的副本 | 以 `codex plugin add` 返回的 `installedPath` 为准，由 Codex 管理 |
| 跨项目 Git 身份 | 首次保存时写入 `<CODEX_HOME>/dev-mgmt/git-identities.yaml`，旧库兼容规则见下文 |
| 项目配置、记忆、数据和日志 | 保留在各自工作区，安装过程不创建这些文件 |

例如用户指定 D 盘的工具目录时，可用 `D:\Tools\Codex\marketplaces\dev-mgmt-codex`。这只决定插件源的位置。Codex 自己的配置和缓存仍跟随客户端。不要把文件散放到盘符根目录或用户主目录，不创建或合并 `~/.agents/plugins/marketplace.json`，不手工修改 `config.toml` 或 `plugins/cache/`。

## 2. 下载并验证正式版

从 [GitHub Releases](https://github.com/fallingnight131/dev-mgmt-codex/releases/latest) 下载对应平台的 ZIP 和同版本 `SHA256SUMS`。下表以 v0.18.0 的命名为例，版本以实际标签为准。GitHub 的 Source code 包和未构建的 Git 仓库缺少可执行文件，请勿直接登记它们。

| 系统 | x64 / x86_64 | ARM64 / aarch64 |
| --- | --- | --- |
| Windows | `dev-mgmt_0.18.0_windows_amd64.zip` | `dev-mgmt_0.18.0_windows_arm64.zip` |
| macOS | `dev-mgmt_0.18.0_darwin_amd64.zip` | `dev-mgmt_0.18.0_darwin_arm64.zip` |
| Linux | `dev-mgmt_0.18.0_linux_amd64.zip` | `dev-mgmt_0.18.0_linux_arm64.zip` |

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

- **新装、升级、重装和迁移后都要检查 Hooks 并向用户反馈。** 在源码和市场目录外，从安装回执的 `installedPath` 调用 `bin/dev-mgmt doctor hooks`，Windows 使用 `bin/dev-mgmt.exe doctor hooks`。检查退出码、`ok`、`version` 和 Git 版本。普通目录显示 `initialized: false` 正常。命令通过后仍需按[审核说明](#审核可选的会话钩子)检查 `data.hooks.events`，用用户的语言报告需要处理的项。无需等待用户决定是否信任才能完成安装。
- 在新会话或刷新后的 `skills/list` 核对只有一个启用的 `dev-mgmt:workspace`，技能和图标位于安装副本内。对照安装前记录，确认其他插件的来源、文件、版本和启用状态未变。报告版本、实际来源目录和安装路径。
- Windows 重装遇到 `os error 5`，且提示 `failed to back up plugin cache entry` 或 `failed to detach plugin cache entry` 时，先核对本插件是否被占用和原安装是否完好。确认尚未替换后，稍候最多重试两次。仍失败就保留现场，不强制结束程序或手工清空安装缓存。

### 升级与迁移

先校验新版并备份本插件的原来源，记录原插件 ID、版本、启用状态和相关登记。只处理用户要求升级或迁移的副本。保留其他插件、原个人清单、用户文件和项目数据。

- **同一独立市场升级**。在相同路径整目录替换本插件的已确认来源，保留旧目录备份。复核登记后重新执行第 4、5 步。`marketplace upgrade` 无法替用户下载新版 ZIP。
- **从 v0.1.2 至 v0.3.0 的个人市场迁移**。第 3 步登记新来源后，先核对旧 ID 的项目级引用。用 `codex plugin remove "dev-mgmt@<原市场名>" --json` 只卸载旧 ID，随即执行第 4、5 步，避免两份技能和钩子同时生效。保留原个人市场及源文件，无需改写个人清单。旧条目仍可能显示为可安装。切勿移除共用市场。
- **从 v0.1.0 或 v0.1.1 的独立市场迁移**。旧源一般在 `~/.local/share/dev-mgmt/marketplace`，以实际登记为准。使用上面的旧 ID 迁移流程。仅在用户要求清理、且核实旧市场专属于本插件后，才解除旧登记。
- **失败回退**。核对备份和期间的用户修改。只撤销本次新增的插件安装和专属登记，恢复本次替换的目录。若旧插件已卸载，按原 ID 从原来源重装并核实原状态。不要清空缓存、删除身份库或替换整个个人清单。

**身份库兼容**。`DEV_MGMT_HOME` 指定的绝对目录优先。未指定时，只有旧库 `~/.dev-mgmt/git-identities.yaml` 则沿用，只有新库则使用新库。两处都有时请用户指定 `DEV_MGMT_HOME`，不自动合并。首次安装、检查或卸载不会创建或移除身份库。项目内的 `.dev-mgmt/local/git-identities.yaml` 继续保存绑定。

### 审核可选的会话钩子

`doctor hooks` 包含普通自检，额外通过本机 Codex 的 [App Server](https://learn.chatgpt.com/docs/app-server) 短连接只读查询 `hooks/list`，核对插件 ID、实际安装副本、启用状态和信任状态，无需已接管项目。只返回本插件的审核结论。普通 `doctor` 不启动这项查询，返回 `unchecked` 和检查指引。执行安装或升级的 Agent 负责传达提醒，不能依赖尚未获信任的钩子自行提醒用户。

| 检查结果 | 安装回执中应说明的内容 |
| --- | --- |
| `ready` | 两项均已启用且已信任或受策略管理。无需重复授权。 |
| `review` | 列出 `untrusted` 或 `modified` 项、受影响的自动功能和下面的审核入口。更新后重新检查，勿沿用旧版结果。 |
| `disabled` | 指明哪些功能已由用户禁用，保留选择，不催促信任。 |
| `missing` | 当前客户端没有发现部分钩子。刷新后核对来源、版本和安装副本，仍缺失时指出具体项目。 |
| `unknown` 或缺少结果 | 无法核实，告知手动检查入口。安装成功不代表钩子已经生效。 |

混合状态按 `events` 分项处理，`message` 可供回执参考。旧版没有 `doctor hooks` 时，先运行 `doctor`，如有客户端只读的 `hooks/list` 则按实际安装副本核对，否则按未知处理。不得代替用户信任、改写信任记录或绕过审核。用户决定暂不信任时，说明手动路径即可。

首次安装后两项均待审核时，可这样回复用户。

> 插件已安装。提交审查、运维分派等提示和图册自动收件尚未启用。请在 Codex「设置 → Hooks」或 CLI 的 `/hooks` 核对 `dev-mgmt@dev-mgmt-codex` 的 UserPromptSubmit 和 Stop，确认来源和命令后自行决定是否信任。

本版由 `plugin.json` 声明两个本地命令钩子。它们使用随包的 `bin/dev-mgmt hook`，Windows 复用宿主 PowerShell 直接调用 `bin/dev-mgmt.exe hook`，无需再启动一层 PowerShell。Windows 上需使用 PowerShell 宿主，其他外壳请先核实兼容性。不需要常驻服务，也不修改项目的 `AGENTS.md`。

| 钩子 | 作用 |
| --- | --- |
| `UserPromptSubmit` | 只给当前意图相关的简短指引，例如提交审查、查图、服务分派或用户明确要求的交接。不会替用户提交 |
| `Stop` | 按图册设置暂存可识别的图片和图表，不统计对话或压缩次数 |

钩子从标准输入接收事件。只在已接管项目中按绑定工作，不读取聊天文件，不存提示词或整段答复。`figures.capture_inline` 默认开启，可在接管项目的 `.dev-mgmt/workspace.yaml` 关闭。开启时可提取 Mermaid、SVG 和本地图片链接，暂存能读到的工作区图片原件、代码块、来源会话与轮次，供 Agent 脱敏复核。临时副本位于 `.dev-mgmt/local/figure-inbox/`。无法判断像素内容，受限项目请先关闭自动收件。计数保存在工作区 `.dev-mgmt/state/session-rotations/`。钩子不联网、不发送消息、不执行服务操作、不创建或归档会话。

安装后在 Codex 桌面端打开「设置 → Hooks」或输入框中的审核入口。CLI 使用 `/hooks`。核对来源为已安装的 `dev-mgmt@dev-mgmt-codex` 和命令后，由用户决定是否信任。安装者不代替用户批准。插件更新后如提示重新审核，重复核对。详见 [Codex 插件钩子说明](https://learn.chatgpt.com/docs/hooks#plugin-bundled-hooks)。

未启用时仍可显式使用 `dev-mgmt:workspace`。Agent 按[提交流程](plugins/dev-mgmt/skills/workspace/references/delivery.md#创建正式提交)核对变更、测试和分组。展示前用 `figure save`，历史图片按授权用 `figure collect` 补录。`ops route` 核对运维目标。会话轮换仅按用户明确指令进行。

v0.12.0 移除了 `PostCompact`。安装后在项目外用实际安装副本检查 `doctor hooks`，看两项各自的状态。信任状态由客户端决定。仍加载旧版的长会话先刷新插件或重启客户端，核对版本和生效的技能。

### 旧工作区兼容

**v0.18.0 支持[统一编译方案](README.md#项目编译方案)、进行中任务的[旧缓存复核与预算](README.md#缓存复用和清理)。** 无需重新初始化或改现有脚本。升级本身不扫描、接管、移动或清理旧缓存。原配置、历史任务和未选择缓存的完结计划沿用既有行为。没有 `.dev-mgmt/local/caches.yaml` 时按空索引处理，首次经确认登记才创建。用户要求整理时，先用 `cache inspect` 按项目内路径盘点，再经核实原位登记。不能从目录名、日期或任务号推断可删。解除登记只改索引。

采用新增字段前先确保相关会话均已切至新版。`.dev-mgmt/operations/builds.yaml`、`.dev-mgmt/local/builds.yaml` 和两级 `cache-budget.yaml` 均可选。项目脚本按需接入。旧登记可原位补标签，未绑定的专属叶子可确认后划分为 `group`。旧目录没有可靠记录时逐项复核，禁止按版本或日期批量清理。旧的独立命令和任务继续运行。

回退前保留项目与本机元数据备份，暂停清理并复核新增组、服务配置和字段。旧版无法识别分组，不能把整个组降回可删除的旧叶子。用新版完成已开始的含缓存交接，并用 `cache recover` 核实中断现场。旧程序不处理新票据或索引。保留这些文件和原缓存，切回新版后可继续核对。本次没有新增或修改 Hook 命令，更新后仍按客户端实际信任状态处理。

**v0.16.1 补充[项目成果保存规则](README.md#项目成果保存在哪里)。** 使用新版技能后，已初始化项目同样遵循工作区优先的保存和回复约定，不依赖重新初始化、模板更新或 Hook 信任状态。已有项目目录、文档导航、任务、版本和索引保持原样。新建文档导航会列出报告与交付目录。

原有资料仍可按旧路径使用。需要[补录旧成果](plugins/dev-mgmt/skills/workspace/references/acceptance.md#旧成果补录)时，只核对用户指定范围，先复制并校验正文、附件和链接，同版复用，重名异内容另存。保留外部来源和已归档记录。缺失的原件需明确标出。安装、更新和 `workspace upgrade` 均不会搜索会话目录或自动迁移历史成果。

**v0.16.0 支持[统一任务和按需建树](README.md#统一任务和按需建树)与[跨会话复用任务成果](README.md#跨会话复用任务成果)。** 已有编号、分支、会话绑定、实验和调研文件原位读取。无需重新初始化、补填类型、建立索引或批量搬迁。旧 `non_code` 输入和 `research find` 仍可用。仅在确认新增仓库时才为任务建立新的写入关系。

- 插件安装只更新本机插件，不主动访问业务工作区。遇到旧版插件原样生成的 `AGENTS.md` 时，主会话可从 `status brief` 看到提示。运行 `workspace upgrade` 输入 `{}` 查看拟更新文本，用户同意后传回 `plan` 和 `confirm=true`。旧版自定义规则和团队文件保持原样，冲突由用户决定。详见[更新工作区指引](plugins/dev-mgmt/skills/workspace/references/setup.md#旧工作区的任务指引)。
- 旧任务已有分支时原样复用。原调研任务或其他零仓库任务可直接保存成果、追加仓库或完结。共享讨论会话仍保留。旧任务已完结且专属调研会话尚未归档时，主会话可按[补办步骤](plugins/dev-mgmt/skills/workspace/references/tasks.md#完结与成果留存)复核交接并按授权归档。
- v0.15.0 的调研快照、历史交接和现稿继续可查。没有历史原件时标示缺口。已有项目按实际目录补充主题或指定路径，不把当前文件当成旧版证据。
- 同一工作区的写入会话请统一使用新版。回退前暂停写入，完成在途交接及增减仓库操作，备份整个工作区及 `.dev-mgmt/`。旧程序不识别阶段版本、追加意图和移除记录，避免用旧程序改写新版任务。

**v0.13.0 增加[通用实验目录约定](plugins/dev-mgmt/skills/workspace/references/experiments.md)。** 无需重新初始化、修改配置或迁移数据库。首次需要留存独立实验材料时，Agent 可按需写入 `artifacts/experiments/<主题>/runs/<轮次>/`。旧的实验工作树和 `.dev-mgmt/local/experiments/` 登记继续使用，不用为每轮新建工作树。

原有 `验证/`、调研附件、历史报告和训练输出可留在原位，从新轮次或调研文档引用。升级不扫描、搬移或清理这些文件。用户要求整理时，再核实占用、引用和重名项，按确认范围处理。回退后材料仍是普通文件，可按路径读取。两项 Hooks 的命令不变，安装后仍按客户端实际信任状态处理。

**从 v0.11.x 升到 v0.12.0**。无需重新初始化。先核对运行中的命令、交接、验收和部署，再统一会话、监听和脚本使用的版本。不要重放旧计划。升级时不改既有仓库、项目规则、脚本、已绑定身份、长期记忆和运行服务。

1. 缺少 `guidance` 的旧配置沿用 `standard`。主会话按[项目、仓库和场景](plugins/dev-mgmt/skills/workspace/references/work.md#选择工作方式)选择是否调整。旧项目 `AGENTS.md` 的明确规则继续生效。遇到弃用的插件示例，先核实原意，再只更新获得授权的段落。
2. `session_rotation` 统计、阈值和旧提醒记录不再生效。未完成的交接先 `rotation show`。图片原件、收件与历史记录保留，升级不自动归档会话。
3. 原提交脚本携带的审查范围仍会校验。新调用可省略表单。对外部操作可用 `reconcile` 核实，旧评审回执保留，补录需以实际远端身份和版本为准。
4. 原有服务配置兼容。按[运维指南](plugins/dev-mgmt/skills/workspace/references/operations.md#兼容旧项目)核实已有实例和旧脚本，选择性引入按服务的运行能力，先验证再切换。不会自动迁移数据、重新编译或重启。
5. 正式验收默认保持串行。选择[并发配置迁移](plugins/dev-mgmt/skills/workspace/references/acceptance.md#启用并行批次)前先停止旧版写入端。若要回退，先在新版完成活动批次、恢复未完成的操作、调回上限 1，另存新增记录并核实旧版能识别配置。勿用旧版覆盖新增状态。

**v0.11.0 支持共享分支同步选择和单独授权的安全强推。** 无需重新初始化。保留原项目策略、推送记录和评审链接，不自动获取、变基或推送。升级后重新生成同步和推送计划。原有 `SYNC_PENDING` 先用 `git sync-resume` 核对。已有推送或远端跟踪记录可以用于核实变基前的版本。没有可核实的旧提交、已在插件外改写的历史，均不会自动取得强推资格。存在未完成变基、恢复记录或待核实的强推时，先按[同步和推送指南](plugins/dev-mgmt/skills/workspace/references/delivery.md#同步)处理，再降级。所有会话应使用同一版插件。

**v0.10.0 增加提交增量检查、误报复核和原生 Git 交接。** 旧项目无需重新初始化，已有回执保留。升级后按需重新核对候选，勿重放旧计划。遇到 `SECRET_REVIEW_REQUIRED` 时按[命中复核](plugins/dev-mgmt/skills/workspace/references/delivery.md#敏感内容增量检查)处理 `data.findings`，不要自动填充确认。已使用新版原生交接的项目，在降级或更换会话前先用 `git commit-record` 核实并完成或取消当前交接。旧版无法识别待交接状态。

**v0.9.0 增加目录复查和运行环境交接。** 升级不会搬动已有项目。旧版整理式项目中只有理由的保留项显示为 `review_retention`，可能令 `completion` 暂时回到 `pending`，日常开发仍可继续。需要整理时让主会话按[重新整理](plugins/dev-mgmt/skills/workspace/references/setup.md#已接管项目重新整理)执行。原位或全新模式也可主动选择这条路径。已有仓库、会话和运维配置保持不变。

旧脚本的 `retain` 现在需要逐路径回答 `layout:retain:<路径>`。先处理 `layout_plan.blocked`，再用同版本程序重新计划。已有迁移或回退中断时，先用原版本收尾，再切换各会话。新版本开始整理后，避免由旧程序写回初始化记录。

**v0.8.0 仅按需预览，运行方式按服务保存。** 安装不修改项目，不重启服务。无需重新初始化。所有会话切到同一版本前，先核对正在运行的旧监听器、验收、部署和旧服务。旧程序不会随升级自动退出。对每个已接管项目，按[旧项目交接步骤](plugins/dev-mgmt/skills/workspace/references/operations.md#兼容旧项目)处理。

1. 新程序忽略 `auto_include_new_tasks`，不再维护个人预览主干和汇聚清单。旧的 `preview select`、`preview refresh` 命令已移除。旧全局服务只支持经核对后停止。未指定实例的旧验收申请需明确转到固定实例。
2. 在目标项目用 `ops migrate` 预检，确认范围、占用及备份后才传回 `plan` 与 `confirm:true`。可暂不清理配置。无需删除历史版本、个人分支、旧副本、脚本或数据。不得仅把 `source: preview` 改名后启动。
3. 由运维按[服务运行方式](plugins/dev-mgmt/skills/workspace/references/operations.md#识别与选择服务运行方式)执行 `ops discover`，核实已有容器和进程，冲突或缺失时弹框。`ops choose` 只保存选择。项目还需登记服务、适配脚本和实测 `runtime`，审查后重新信任。既有已确认方案不随任务和会话改变。回退插件前先交接新版实例和队列，防止旧程序再次启用旧配置。

**v0.7.0 新增派生任务主干同步。** 已用 v0.6.0 登记的 `from_task` 和 `origin.tip` 可以继续使用，无需重新初始化。先完成或妥善恢复进行中的 Git 操作，再让各会话使用同一版本。旧脚本按[同步指南](plugins/dev-mgmt/skills/workspace/references/delivery.md#同步)先做 `git sync-plan`，核对 `fetch_base` 和完整提交号，执行时带回 `plan` 和 `base_id`。等待父任务合入时也能同步，不要再把 `origin.tip` 固定写成 `replay_from`。升级后若出现 `SYNC_PENDING`，先核对本地改动和 `git sync-resume`。避免旧版本写回含新字段的任务记录。

**v0.6.0 调整了任务完结接口。** 无需重新初始化项目。旧脚本先停用「先删除再归档」的顺序，改为 `task close` 选择 `tree`、`single` 或 `park`，确认计划并提交各任务的 `notes` 和会话 `turns`。核实交接文件与真实归档后用 `task archived` 提交票据、轮次、归档和解除挂接回执。缺少回执时保留现场。远端删除单独授权。已有 `depends_on` 不自动转成派生关系，按需用 `task link` 核对来源和起点。见[旧项目和中断恢复](plugins/dev-mgmt/skills/workspace/references/tasks.md#旧项目和中断恢复)。

**v0.5.0 至 v0.11.x 的提交脚本**可能要求 `git precommit` 和完整的 `review`。v0.12.0 起可直接核实候选和结果。保留已有审查表的脚本需要使用最新清单，不能复用旧范围。

升级前等前台命令结束，核对进行中的交接和部署。所有参与同一项目的会话应切到同一版本，旧的未执行部署计划需要重新生成。已有运维脚本与本地数据原样保留，运维按需接入新的日志变量。旧项目无需重新初始化，可按[巡检说明](plugins/dev-mgmt/skills/workspace/references/execution.md)建立根目录基准。

升级后原项目可以继续使用，安装本身不触发初始化、改写 `AGENTS.md`、移动仓库、切分支或归档会话。

v0.3.0 增加[项目图册](plugins/dev-mgmt/skills/workspace/references/figures.md)。升级不扫描旧会话，不创建空图册，不重写已有工作区配置。旧工作区未指定 `figures` 时使用默认值。使用图册后，请让各会话统一使用新版 CLI，避免旧版覆写时丢失图册字段。回退前备份 `.dev-mgmt/artifacts/`、`.dev-mgmt/local/figure-inbox*`、`artifacts/figures/` 和关联原件，保留移交记录。旧版不能维护新版图册，禁止用旧 CLI 继续写入含图册数据的成果索引。

已有项目可单独补做交接。需要把原先登记为 `.` 的根仓库迁入 `repos/<仓库ID>/` 时，选择整理式初始化并核对迁移清单。只需同步主会话标题、绑定运维或补做历史交接时，先用 `init sessions` 核对范围和实际回执，无需重复搬迁。

首次接入项目时，按[项目接管指引](plugins/dev-mgmt/skills/workspace/references/setup.md)由用户选择模式并裁决冲突。使用 CLI 的已有脚本也需要先执行 `init plan`，将实际计划标识和选择传给 `init apply`。单独传 `confirm: true` 不足以执行新版初始化。

## 6. 卸载

用户要求卸载时，先核对目标 ID，再执行以下命令。旧版用原市场名替换 `dev-mgmt-codex`。

```sh
codex plugin remove dev-mgmt@dev-mgmt-codex --json
codex plugin list --marketplace dev-mgmt-codex --json
```

若还要求移除专属市场，先确认登记路径属于本插件且没有其他插件依赖它，再运行 `codex plugin marketplace remove dev-mgmt-codex --json` 并核实登记已消失。解除登记后仍可能保留本地源文件。删除文件需要另行确认范围，保留其他插件、身份库、项目和本机数据。
