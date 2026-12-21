# <img src="plugins/dev-mgmt/skills/workspace/assets/logo.svg" alt="" width="38" height="38"> dev-mgmt

在 Codex 中用一个项目管理多个 Git 仓库。主会话协调任务，开发会话在独立 Git 工作树修改代码，运维会话按需启动一个工作树、多个独立实例或一套组合。真实登录入口受限时，排队验收，其他任务继续开发。

## 安装到 Codex

把下面这句话发给 Agent 即可发起安装。

> 请阅读 https://github.com/fallingnight131/dev-mgmt-codex 的 INSTALL.md，为当前用户安装或升级开发管理插件。验证安装，告诉我哪些 Hooks 还需要审核。暂不初始化项目。

[下载正式发行包](https://github.com/fallingnight131/dev-mgmt-codex/releases/latest) · [安装、升级与卸载](INSTALL.md)

支持 Windows、macOS 和 Linux 的 x64 与 ARM64。发行包自带当前平台的程序，使用 [Codex 原生市场命令](https://developers.openai.com/plugins/build/plugins#add-a-marketplace-from-the-cli)安装。需要 Git、解压工具和支持插件管理的 Codex，无需安装 Go。

1. 先在源码仓库外用 `codex plugin marketplace list --json` 检查已有来源。已安装旧版的用户请看[升级与迁移](INSTALL.md#升级与迁移)。
2. 下载对应平台的 ZIP 和同版本 `SHA256SUMS`，核验后将整包解压到稳定的专用目录。默认用现有 Codex 数据目录下的 `marketplaces/dev-mgmt-codex/`，也可以放到指定的其他磁盘。保留包内隐藏目录 `.agents/`。GitHub 源码包缺少可执行文件。
3. 首次安装时，把下方占位符换成包含 `.agents/` 和 `plugins/` 的解压目录绝对路径。登记一次后保留这个目录。

```sh
codex plugin marketplace add "<发行包解压目录的绝对路径>" --json
codex plugin add dev-mgmt@dev-mgmt-codex --json
codex plugin list --marketplace dev-mgmt-codex --json
```

首次安装、重装及升级后，从安装回执的 `installedPath` 调用 `bin/dev-mgmt doctor hooks`，Windows 使用 `bin/dev-mgmt.exe doctor hooks`。核对版本、`dev-mgmt:workspace` 和 `data.hooks`，将审核结果告诉用户。旧版仅支持 `doctor` 时按[安装后的检查](INSTALL.md#审核可选的会话钩子)核实。安装不会初始化项目，也无需创建或改写 `~/.agents/`。插件缓存由 Codex 管理。

**新装或更新时可能需要审核 Hooks。** 对待审核的项目，在 Codex「设置 → Hooks」或 CLI 的 `/hooks` 核对 `dev-mgmt@dev-mgmt-codex` 的来源和命令，自行决定是否信任。未信任的钩子不会执行，对应的提交审查提示、运维分派、轮换提醒、轮次及压缩统计或图册收件会受影响。技能和 CLI 仍可手动使用。已信任的项无需重复操作，主动禁用的项保持禁用。

[接管已有项目](plugins/dev-mgmt/skills/workspace/references/setup.md) · [任务与记忆](plugins/dev-mgmt/skills/workspace/references/work.md) · [项目图册](plugins/dev-mgmt/skills/workspace/references/figures.md) · [会话轮换](plugins/dev-mgmt/skills/workspace/references/rotation.md) · [预览与运维](plugins/dev-mgmt/skills/workspace/references/operations.md) · [验收成果](plugins/dev-mgmt/skills/workspace/references/acceptance.md) · [Git 交付](plugins/dev-mgmt/skills/workspace/references/delivery.md)

## 在 Codex 中使用

在准备作为主工作会话的聊天里说「用开发管理插件初始化本项目，先盘点，让我选择模式和冲突处理方式」。安装插件、升级插件和普通咨询都不会自动接管项目。

### 选择初始化模式

| 模式 | 适合的项目 | 确认后执行的操作 |
| --- | --- | --- |
| 整理式初始化 `organize` | 仓库和资料需要重新归类 | 优先将根仓库迁入 `repos/<仓库ID>`，逐项确认资料迁移、路径修正及空目录清理 |
| 全新初始化 `fresh` | 空白项目 | 建立标准目录和配置，缺少时补齐项目入口和文档导航 |
| 原位接入 `in_place` | 已有成熟的协作流程、文档或管理脚本 | 在原路径登记仓库，建立 `.dev-mgmt/` 和 `worktrees/` 下的管理目录，不生成规范文件或文档导航 |

初始化弹框按操作力度从强到弱排列。推荐理由单独说明，第一项仍需用户确认。目录整理、侧栏改名、运维会话和历史归档分别选择。用户可以选择整理整个工作区，同时保留指定的旧会话。

**插件独立于项目的 `AGENTS.md` 运行。** 仓库内已有规范与正式文档随原仓库移动，内容保留。工作区里的文档、脚本与配置如果引用旧路径，Agent 会列出原引用、新路径和匹配次数，确认后只替换指定路径。涉及业务仓库代码时通过开发任务调整。`.workspace/`、已有工作树、历史资料和秘密目录分别核对，保留项可记录原因。

第一次接入由用户在 Codex 弹框中选模式。项目规范与默认值有差异时，Agent 展示各项依据和影响，用户分别选择最终做法。例如，前端仓库可以使用团队指定的 merge，其他仓库继续用 rebase。未答、取消或计划失效时暂停执行。客户端没有弹框时改为对话确认。

**项目根本身是 Git 仓库时**，选择整理式并确认迁入，项目根路径保持不变。原仓库的 `.git`、代码、未提交改动和仓库本地忽略文件进入 `repos/<仓库ID>/`。程序修复已核实的工作区内关联工作树，检查分支、暂存区和改动。目标冲突、外部工作树等情况会提示处理原因。选择原位接入则继续沿用 `.`，在本机 Git 排除文件中登记管理目录。[查看根仓库迁移及中断恢复流程](plugins/dev-mgmt/skills/workspace/references/setup.md#主要文件夹本身是-git-仓库)。

迁移后，工作区脚本仍引用旧源码路径时，可用已验证的迁移记录单独修正引用，无需重搬文件。旧路径被其他文件占用或 JSON、YAML 修改后无法解析时，插件会提示重新核对。

干净的非主分支也可能存在未完成工作。确认没有待办时可以直接切回主分支。有未提交改动时先提供「登记为待接管任务」，也可暂缓。登记后需按授权用 `task adopt` 继续交接，确认任务工作树和原仓库实际分支。没有 main 时先由用户选择远端已有分支。

**会话交接有单独的核验清单。** 用户可以选择将当前聊天改名为「主工作会话」、复用或创建运维管理会话，以及核实后归档全部、仅归档选中项或保留旧会话。Agent 在 Codex 中实际操作并回读，CLI 在 `init sessions` 中记录结果。历史会话先提取记忆、核实原图、交接未完成任务，再按范围归档。`status` 的 `completion` 会反映未完成的目录、分支及会话交接。工具或权限不足时保留待处理项。[已有项目可单独补做会话交接](plugins/dev-mgmt/skills/workspace/references/setup.md#历史与会话)。

升级不会要求旧项目立即重新初始化。使用 CLI 的脚本请迁移至[先计划、再确认](plugins/dev-mgmt/skills/workspace/references/setup.md#逐项选择冲突处理方式)流程。只传 `confirm: true` 无法执行新版初始化。

### 日常操作

按当前意图调用 CLI。普通对话、技术咨询和查文件无需主动运行插件命令。日常开发用 `status brief` 看自己的职责、任务、工作树登记、轮换提示和图册待办。再按任务增量读取相关记忆。`registered_only: true` 表示没有启动 Git 或核实分支，写入前仍要按实际操作核对。

启动直接用 `ops route`，查图直接用 `figure find`。全项目检查、初始化和异常恢复使用完整 `status`。它先读取共享状态，再释放工作区锁去逐仓库检查 Git，结果用于了解现场。交接、回收和部署仍在执行时重新核对。

| 用户可以说 | 处理方式 |
| --- | --- |
| 给我创建一个分支用于产品选型 | 建议 `feat/product-selection`，弹框选择推荐起点、获取最新基线或输入分支名，确认后再创建 |
| 这条 Work Item 怎么安排 | 核对版本和未完结任务，推荐归入具体任务或另建任务，待用户选择。也可只登记或暂缓 |
| 新建标书导出任务，前后端一起改 | 逐仓库确认基线，按目标建立跨仓库任务，登记各分支、唯一写入者与原生 Git 工作树 |
| 启动自建数据库版 | 主会话先定位绑定的运维会话，缺少发送授权时先询问。运维接手现有进程，回报就绪检查和访问地址 |
| 这个会话太卡了，帮我轮换 | 先检查占用，确认范围后交接到新会话，接管成功再按授权归档 |
| 帮我接管那个打不开的开发会话 | 主会话协调恢复，新会话核实任务、工作树与可读历史。缺失处列为待确认 |
| 开工，继续上次的本地开发 | 运维核查已登记的端口、容器、数据库和服务版本，优先复用 |
| 看一下我刚手改的评分表 | 从基线重新组合已启用的任务及未提交文件，运行条件允许时刷新并打开实际入口 |
| 导出和选型一起验收，保留第二页 | 在同一固定组合上组批，逐任务记录结论、原件和效果图 |
| 比较最近两版，把第二版设为基准 | 并排对比对应页面，确认后固定样本及其适用条件 |
| 先写一份 Work Item 草稿 | 保存可编辑的本地草稿，保留手工调整 |
| 更新导出分支 | 获取登记的远端基线，保护本地变更，私有分支默认变基 |
| 提交导出功能 | 主动审查无用实现和测试，清理并验证。按独立意图拆分，每组带上对应的回归用例 |
| 完结导出任务 | 核对交付、依赖、数据和占用，按授权回收任务资源，保留历史成果 |

新建分支任务由用户决定。Agent 会把本次需求概括成英文分支名，使用 `task plan` 读取本地起点，展示仓库、目标和选择理由。选择“获取并使用最新”只允许获取列出的基线，不会变基其他开发分支。未答复、暂缓或取消时不分配编号，不创建分支、会话或工作树。

收到 Issue 或 Work Item 时，先用 `issue route` 查找已有关系和未完结任务。归入现有任务需确认任务和工单版本。另建任务时接着确认基线。提交标题示例为 `feat(agent): 展示智能体工作流程并按权限区分概况和业务记录`。新工作区的 `commit.language` 为 `user`，已有工作区保留原配置。需要跟随对话语言时，可将原来的 `zh-CN` 改为 `user`，并核对仓库级覆盖。

### 说「提交一下」时会检查什么

在已接管的项目中，任务负责会话先用插件 `git precommit` 盘点暂存、未暂存、新增和删除的改动。Agent 对照需求和调用关系查废弃实现、调试输出及一次性脚本，逐项审查变更用例，确认断言能发现哪种业务错误，检查是否重复、过时或只匹配源码。默认在授权范围内清理，保留有效回归和用户的其他工作。涉及可能丢失成果或需要额外授权的改动时集中核对。

导出功能和独立的导入修复通常各成一组，分别带上对应测试。一个完整功能可以一次提交。用户说「只提交暂存区」时保留未暂存部分。Agent 汇报清理与保留依据、各提交 ID、验证结果及剩余改动。只要求提交时不会推送。

插件 `git commit` 要求与当前清单匹配的审查记录，核实测试文件是否有用例和断言依据、分组理由及剩余路径去向。现场变化后重新审查。从 v0.5.0 起，旧调用需先运行 `git precommit` 并补充 `review`，详见[提交步骤和示例](plugins/dev-mgmt/skills/workspace/references/delivery.md#创建正式提交)。`workspace.yaml` 中 `commit.cleanup_before_commit` 和 `commit.verify_before_commit` 默认开启，`commit.split_strategy` 默认 `auto`，可设 `single`。仓库 `overrides.commit` 可覆盖这些设置。

已信任的消息 Hook 只提示 Agent 进入流程，日常对话不会因此扫描仓库。程序检查范围与审查记录，测试是否确有价值、改动能否独立回退由 Agent 阅读代码判断。直接在终端运行原生 Git 不经过插件检查。

### 让运维会话负责启动

已接管项目中，用户只需说「启动」「本地跑一下」「重启」或指明版本。主会话先用 `ops route` 查当前运维绑定，识别任务和环境。若尚未授权本次跨会话发消息，先询问用户，获准后才交接。若已有启动器、数据库或容器在运行，运维先核实现场并复用。找不到运维时先讨论复用或创建，全程保留主会话作为进度和结果入口。

`ops route` 返回分派建议，实际发送和回读由 Codex 桌面工具完成。已绑定运维时，其他会话调用运维计划、执行和预览刷新、监听、停止命令会收到 `OPERATIONS_REQUIRED`。直接运行外部脚本不经过 CLI，技能也要求遵循同一分工。用户只问操作方法时不启动服务。

运维在 `ops resolve` 查看 `reuse`，按经过健康检查的实例复用已审查脚本。换任务或实例可沿用方案。修改启动清单、服务依赖、数据库绑定或脚本时按 `ops inspect` 和 `ops plan` 的变化范围复核。可用 `structure_files` 补充子目录的启动清单。复用仍需检查当前版本、端口、资源、健康状况及共享覆盖授权，详见[方案复用](plugins/dev-mgmt/skills/workspace/references/operations.md#复用已验证的启动方案)。

### 按需预览与并行运行

新工作区不再把所有未提交改动持续合在一起。先由运维用 `ops resolve` 查可选工作树、方案别名、服务、已运行实例和占用。只问尚未确定的部分，例如要几个入口、在哪运行和连接哪个数据库。

| 你可以这样说 | 运维会话会怎么做 |
| --- | --- |
| 跑一下产品选型，使用自建库 | 确认任务和适用的运行方案，优先直接用指定开发工作树 |
| 再开一套权限管理，别停选型 | 先检查端口、目录、数据库、队列、登录回调和外部影响，再提供两个入口 |
| 看选型的前端和权限的后端合起来的效果 | 只取指定仓库。一个仓库有多份输入时才在隔离位置合并 |
| 看全部开发任务合起来的版本 | 展示本次成员、依赖与不可用项。后续新任务不加入已运行实例 |
| 先验收选型，权限管理等登录入口 | 固定本批版本并保护必要资源。另一套可继续独立运行、构建或测试 |

`ops plan` 对一组目标联合预检，`ops apply` 逐套执行并复核。`status` 返回各实例的来源、服务、健康记录和入口。`ops hold` 登记人工联调，`ops recover` 按操作编号核实中断。资源冲突时由运维提出可行方案，用户可选择隔离、精简、排队或暂缓。每个工作区同时保留一个正式验收批次，按 `acceptance next` 复核下一项。单点登录可以只在登录阶段独占，也可能在启动时就要互斥，取决于项目的真实配置。

安装不会改变现有项目。已有个人集成分支、`source: preview` 和旧清单继续使用原协议。启用多实例前由运维适配并核实脚本、真实资源键和上游路由。程序无法识别未声明的副作用。详见[配置、示例和旧版接入](plugins/dev-mgmt/skills/workspace/references/operations.md)与[验收队列](plugins/dev-mgmt/skills/workspace/references/acceptance.md)。

### 项目图册

在已接管项目中可以直接说「找一下上月画的蓝色选型图」「对比前两版」「从第二版源码加一个审批节点」或「补录产品选型会话的历史图片」。Agent 通过版本、别名、特征、任务、分支、日期或最近展示记录找原件。多张相似图由用户看缩略图选择。找不到原件时说明现有线索，重新绘制的图另作标记。

- **先保存再展示。** Agent 把可取得的原图、源码与同次预览保存在工作区。首次收录后，直接打开 `artifacts/figures/index.html` 可离线筛选、看原图、切换历史版、下载源码和并排对比。`artifacts/figures/README.md` 提供文字导航。验收和交付图片保留在原成果中，稳定的文档附图可以原位登记。
- **当前版由确认决定。** 新图先记草稿，显式采用后上一个当前版自动归档。需求、文件或记忆依据变化时先标为待核实。历史图只有源码时记录源码，后续渲染的结果不冒充原图。调研和开发会话可以共用同一张图，轮换按 ID 和版号接续。原图尚待核实时保留旧会话。
- **保留和清理分开处理。** 用户明确要求的图及确认采用的版本长期保留。维护时默认归档 30 天未使用的探索草稿、90 天未使用的普通草稿，归档保留原路径。最近 5 版及关联证据等受到清理保护。删除需用户发起并确认实际候选清单。
- **收件范围可控。** 启用钩子后，客户端若提供最后一条答复，插件可暂存其中的 Mermaid、SVG 围栏和可读取的工作区 Markdown 图片。敏感项目可将 `.dev-mgmt/workspace.yaml` 的 `figures.capture_inline` 设为 `false`。不会自动遍历历史会话或访问外链。图册含项目资料、来源会话、轮次及相对路径，留在本地，勿将整份图册直接发布。

详见[图册使用、补录与恢复](plugins/dev-mgmt/skills/workspace/references/figures.md)。运行 `figure gallery` 可重新核对并生成图册。缺少本地渲染器时仍可保存已经生成的原图或源码，插件无需常驻图片服务。

### 会话轮换

Codex 自行决定何时压缩上下文。插件在安全时机建议换到新会话，始终由用户决定。独立审查和故障排查默认手动轮换，临时子 Agent 不参与。其余会话采用下列默认值。

| 累计指标 | 第一阶段 | 第二阶段 |
| --- | ---: | ---: |
| 主工作、运维完成轮数 | 100 | 200 |
| 开发、调研完成轮数 | 150 | 300 |
| 自动压缩次数 | 10 | 20 |
| 工具调用次数 | 2,000 | 4,000 |
| 最终答复字符数 | 200,000 | 400,000 |
| 含图片或图表的轮数 | 30 | 60 |

**同一阶段只需要做一次决定。** 任一指标达标，Agent 就会在安全时机弹框。比如第 68 轮累计自动压缩 10 次，选择继续使用后，第 100 轮不会再问。之后工具调用达到 4,000 次，才会触发第二阶段。首次检查已达第二阶段会直接问第二阶段。

- 第一阶段可选择「立即轮换」或「继续使用，达到第二阶段时再提醒」。第二阶段选择继续使用后，本会话停止主动提醒。跳过、关闭、超时或漏弹都保留待提醒状态，下一用户轮次再问，同一轮最多一次。构建、部署、Git 操作、验收冻结和冲突处理期间先完成现场操作。
- 用户随时可以说「帮我轮换这个会话」。明确反馈当前会话卡顿、历史过长或反复遗忘时，Agent 也可针对本次反馈提出建议，原有静默选择继续有效。
- 工作区按会话 ID 在 `.dev-mgmt/state/session-rotations/activity.yaml` 保存统计和决定，新会话重新计数。可在 `.dev-mgmt/workspace.yaml` 的 `session_rotation` 下调整阈值。已有项目无需重新初始化，详见[轮换配置和旧版兼容](plugins/dev-mgmt/skills/workspace/references/rotation.md#判断是否建议轮换)。
- `Stop` 统计完成轮数、最终答复的 Unicode 字符和含图轮数。同轮多张图片、Mermaid 或 SVG 只计一轮。图册收件仍逐图处理。`PostCompact` 只自动记录自动压缩，同轮重复事件去重。工具调用和缺失数据由 Agent 按权限增量补录，历史不完整时注明估算。Hook 向 Agent 提示检查，弹框由 Agent 发起。
- 遇到写锁竞争时，统计和符合设置的图片暂存到项目的 `.dev-mgmt/local/hook-events/`。后续钩子、轻量查询和交接检查会补录、去重。事件不含提示词或整段答复。遇到 `HOOK_PENDING` 请保留记录并核实原因，磁盘故障和未启用的钩子仍可能需要手动补录。
- 原会话复核长期记忆，写入独立的交接文档，停止业务写入。新会话使用同一项目、原职责和原有工作树，核对最后轮次、分支、未提交改动及服务现场。确认接管后才能归档旧会话。操作授权不继承。
- 原会话失联时按可读历史和实际工作状态重建交接。若无法读取历史，保留原会话并标明缺失项。中断后以 `rotation show` 核对阶段，切换前可取消，写入权切换中断用 `rotation recover` 续办，归档失败仅补办归档。

完整配置、轮次补录和交接示例见[会话轮换与记忆交接](plugins/dev-mgmt/skills/workspace/references/rotation.md)。

## 文件和运行方式

下面展示完整布局。原位接入沿用原项目的仓库和文档路径，其他目录随实际使用创建。

```text
项目根/
├── repos/                  内部原仓库
├── references/             外部参考或路径登记
├── docs/                   项目共享文档
│   └── README.md           文档导航，分类目录按需创建
├── worktrees/
│   ├── tasks/任务ID/仓库ID/
│   ├── integration/实例ID/仓库ID/   固定版本与组合按需检出
│   ├── preview/仓库ID/              兼容原个人集成预览
│   └── experiments/实验ID/仓库ID/
├── artifacts/              验收、构建、交付、图册和报告
│   └── figures/            离线图册与分版原件，按需创建
└── .dev-mgmt/
    ├── workspace.yaml      项目规则和默认值
    ├── conventions.yaml    规范来源、文件摘要与用户裁决
    ├── repositories.yaml   职责、基线、远端和交付目标
    ├── services.yaml       服务、依赖和执行入口
    ├── environments.yaml   目标环境及占用策略
    ├── memory/             生效、待核实、历史记录
    ├── handovers/          按职责和任务编号保存的交接文档
    ├── tasks/              需求、进度、分支和交付记录
    ├── operations/         运行方案、项目脚本和原预览清单
    ├── acceptance/         批次清单和分项结果
    ├── issues/             问题记录及工单草稿
    ├── artifacts/          成果、图册索引和基准样本
    ├── cache/              临时文件、下载和依赖缓存
    ├── local/              本机身份、连接、凭据、日志和持久数据
    └── state/              实例、服务、占用、会话轮换和恢复记录
```

### 项目文档

全新初始化后，`docs/` 下只有导航页 `README.md`。首次写入或迁入某类文档时才创建对应目录。已有导航和手写内容保留。工作区根仓库迁入 `repos/` 时，仓库跟踪的 `docs/` 随仓库移动，独立的工作区导航另行维护。

| 分类 | 收录内容 |
| --- | --- |
| `requirements/` | 业务规则、功能需求和已确认的变更 |
| `research/` | 按主题维护的调研、技术验证和附件 |
| `design/` | 功能设计、交互流程和数据库设计 |
| `architecture/` | 系统边界、技术栈和跨仓库依赖 |
| `interfaces/` | 接口、消息和数据契约 |
| `decisions/` | 重要决策、备选方案、取舍依据和生效范围 |
| `testing/` | 验收标准、测试用例和回归清单 |
| `operations/` | 环境说明、部署、回退和故障处理手册 |
| `manuals/` | 用户和管理员使用手册 |

例如，第一次调研标书导出时，`research write` 会创建 `docs/research/标书导出/调研.md`。需要记录复现步骤时补充 `技术验证.md`，有附件时再建 `assets/`。其他分类由 Agent 保存实际文档或按确认清单迁移时创建，已有的项目分类也可以继续使用。

业务仓库里已经随代码维护的正式说明保留原位，在导航页引用。外部资料放在 `references/`，任务进度记录到 `.dev-mgmt/tasks/`，实际生成的验收样本和报告放在 `artifacts/`。例如，评分表应显示哪些字段写入验收标准，导出的评分表原件作为验收成果保留。

### 临时文件、依赖与本地数据

已初始化项目中的前台命令可以直接使用随包 CLI。开发会话默认选择自己唯一可用的任务工作树，多个工作树时用 `--repo` 选择并用 `--cwd` 指定子目录。其他会话用于工作区级工具。长期运行的服务交给运维。

```sh
dev-mgmt run --service web -- pnpm install
dev-mgmt run --service api -- go test ./...
dev-mgmt run --repo ui --cwd frontend --service web --timeout 15m -- pnpm test
dev-mgmt workspace audit
```

`run` 自动注入项目路径，默认超时 30 分钟。退出后返回退出码及 `stdout_logs`、`stderr_logs`。每路最多保留本次运行最近 3 个 4 MiB 的日志分段，旧运行的文件独立保留。开发任务默认按 `task-任务ID` 隔离临时目录、数据和日志，可用 `--instance` 指定实例。项目脚本可直接使用 `DEV_MGMT_STDOUT_LOG`、`DEV_MGMT_STDERR_LOG` 设置业务进程重定向。前台程序继承用户权限及大部分环境，自动脱敏有局限，请勿用来记录凭据。

初始化盘点目录，轮换准备和任务完结预检检查根目录与所涉工作树。`workspace audit` 可按需传 `{"task":"1001","deep":true}` 深入检查。只提示可能散落的日志、缓存、数据库等并建议去向，未经核实不移动、不删除。旧项目建立基准、兼容工具的 `workspace env` 和故障排查见[命令和日志](plugins/dev-mgmt/skills/workspace/references/execution.md)。

| 内容 | 默认位置 | 使用方式 |
| --- | --- | --- |
| 临时文件 | `.dev-mgmt/cache/tmp/` | `TEMP`、`TMP`、`TMPDIR` |
| 临时下载和解压 | `.dev-mgmt/cache/downloads/` | `DEV_MGMT_DOWNLOAD_DIR` |
| 包管理器缓存 | `.dev-mgmt/cache/packages/` | pnpm、npm、Yarn、pip、uv、Go、NuGet 分开保存 |
| 应用缓存 | `.dev-mgmt/cache/xdg/` | `XDG_CACHE_HOME` |
| 本地数据库和持久数据 | `.dev-mgmt/local/data/<运行方案>/<服务>/` | 服务配置显式使用 `DEV_MGMT_DATA_DIR` |
| 本地日志 | `.dev-mgmt/local/logs/<运行方案>/<服务>/` | 脚本使用 `DEV_MGMT_LOG_DIR` |

例如 `workspace env` 输入 `{"profile":"local","service":"orders"}`，订单服务可将 SQLite 文件放到 `DEV_MGMT_DATA_DIR` 下，重启时复用原路径。不指定服务时省略最后一级，运行方案默认取工作区配置。要保留的交付件和验收样本继续归入 `artifacts/`。

不要在盘符根目录、用户目录或原仓库中散放项目文件。数据库与日志独立于可重建缓存，清理缓存或回收任务不能删除持久数据。用户明确指定外部目标时遵循该指令，只改变对应输出。Docker 自行管理的镜像、容器和卷保持原设置。配置写死路径或不读取环境变量的工具需要在调用时明确传参，详见[运维脚本约定](plugins/dev-mgmt/skills/workspace/references/operations.md#项目文件落点)。

### 运行约定

- CLI 用 Go 实现，依赖本机 Git。需要支持 `git merge-tree --write-tree` 的 Git，空仓库任务另需支持 `git worktree add --orphan`。本机程序不依赖后台管理服务器。
- Codex 负责对话、弹框、工作树挂接、会话读写、临时子 Agent 和侧栏浏览器。依客户端能力与用户授权使用。真实 GitHub、GitLab 工单及 PR/MR 通过已授权的连接器、gh、glab 或目标 API 执行。CLI 保存回执，不保存平台登录口令。
- 使用内置 Git 预览无需 Docker。启动、探测、构建和部署由已审查的项目脚本完成，必须按项目接入。共享目标还需要部署方共同遵守的占用机制。共享开发服务器每次实际覆盖前都要重新确认。测试环境仅按用户要求更新。首版未开放生产发布。
- 验收结论绑定实际组合。冻结时仍能开发和生成快照。未交付、未确认归属、存在忽略文件或被其他任务占用时保留资源。同步、提交、推送、创建或合并请求、完结以及成果清理分别按用户指令执行。
- 项目级配置不包含明文凭据。用户可主动启用本地 JSON 存储，具有文件读取权限的进程可以读取内容。不得把秘密交给仓库、共享记忆、预览、日志和发布包。自动筛查不能保证发现所有秘密。只在可信工作区运行，脚本和 Git 钩子拥有当前用户的本地权限。
- 会话角色检查用来协调写入。能够编辑本机配置或指定会话 ID 的进程仍具有本地权限。多台电脑不共享本地文件锁和记忆。部署期间按实际目标处理跨机器占用。

## 开发与验证

Go 1.26+。在源码仓库根执行以下命令。开发版可用 `go run . --help` 获取命令清单，`go run . doctor` 自检。框架统一接受 `--root`、`--session` 和 `--input 文件或-` 或 `--json`。返回一个 JSON 对象，检查退出码和 ok。涉及凭据只从本地标准输入录入。

```sh
go mod verify
go vet ./...
go test ./... -count=1 -timeout=45m -coverprofile=coverage.out
go run ./cmd/coverage -profile coverage.out
go run ./cmd/release
```

测试通过后再检查覆盖率。在同一份源码、同一平台上使用刚生成的 `coverage.out`。`go run ./cmd/coverage` 根据 Go 覆盖率文件中的语句数加权统计，直接用整数判断，打印时保留三位小数。`internal/dm` 整体至少 85%，每一类高风险操作至少 95%。任一项不足、缺少函数记录或选取范围与源码不匹配都会返回非零退出码。可用 `go tool cover -html=coverage.out -o coverage.html` 查看未执行的代码。

[检查范围](https://github.com/fallingnight131/dev-mgmt-codex/blob/main/cmd/coverage/main.go)涵盖初始化模式、规范索引、冲突选择、迁移与主分支切换、未提交改动恢复、Git 交付、任务与工作树创建、会话交接和归档、会话轮换与运维分派、工作树回收、凭据、前台命令及日志保护、方案复用与部署回退、按需预览、并行实例、资源占用与恢复、快照、验收、共享记忆、图册版本与清理保护、成果清理、成果归档和基准样本、冲突裁决、调研与本地问题记录、平台写入、Git 身份及命令执行、路径与文件锁。使用完整文件或完整函数，按当前平台参与编译的实现计数。每类独立判断，合计值仅供参考。新增会改写代码、凭据或外部状态的入口时，同时维护检查范围和失败用例。

异常中断测试在独立进程持有工作区锁时退出，再由新调用核对磁盘、Git 和模拟服务的实际状态。监听器测试在收到首次预览回执后强制终止测试创建的子进程，验证重启后能保留暂存区和本地编辑。其余故障测试在临时目录拒绝指定写入或 Git 命令，检查用户编辑、部分暂存、旧版数据和外部占用是否保留。需要定位问题时，可单独运行以下用例。覆盖率检查始终使用全量测试生成的报告。

```sh
go test ./internal/dm -count=1 -timeout=30m -run 'ProcessExit|ForcedTermination|Interrupted|Checkpoints|Rollback|Protection|Preserves|Isolation|Recovery|Guards'
```

在支持 Go 竞态检测且已启用 cgo 的开发环境执行 `go test -race ./... -count=1 -timeout=45m`。可另用 `-shuffle=on` 乱序运行，复现时把 `on` 换成测试输出中的种子值。

### 构建和验证原生插件

`go run ./cmd/release` 在 `dist/` 生成六个独立市场 ZIP 和 `SHA256SUMS`，并在 `plugins/dev-mgmt/bin/` 写入当前平台的开发程序。构建器只打包允许的文件，原样保留仓库市场清单和插件相对路径，核对平台、版本、内容及执行权限。构建不会写入用户的插件目录或发布到远端。

正式发布前先构建，再设置环境变量 `DEV_MGMT_TEST_CODEX=1` 并运行以下测试。

```sh
go test ./cmd/release -run '^Test(ActualCodex|WindowsHookCommands)$' -count=1 -v
```

测试使用隔离的用户目录和 `CODEX_HOME`，覆盖全新安装、已有个人市场、旧版迁移和自定义目录，检查本地市场登记、重复安装、启用、缓存、图标、Skill、三个待审核的插件钩子和审核提醒、身份库、卸载和其他插件保留。复验已下载的同一发行包时，将 `DEV_MGMT_TEST_DIST` 指向 ZIP 和 `SHA256SUMS` 所在的绝对路径，并保留同次构建的本机程序用于比对。 Windows 还用可用的 Windows PowerShell 和 PowerShell 7 运行随包命令，在含中文与空格的项目里校验三项事件的输入输出。

发布新版本时同步更新 CLI、插件清单和安装指南。用通过验证的提交创建版本标签，将六个 ZIP 和 `SHA256SUMS` 作为同一 GitHub Release 的附件。

第三方依赖许可见 [THIRD_PARTY_NOTICES.txt](THIRD_PARTY_NOTICES.txt)。
