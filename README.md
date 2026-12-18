# <img src="plugins/dev-mgmt/skills/workspace/assets/logo.svg" alt="" width="38" height="38"> dev-mgmt

在 Codex 中用一个项目管理多个 Git 仓库。主会话协调任务，开发会话在独立 Git 工作树修改代码，运维会话把多个任务组合成可预览的版本。验收使用同一环境，批次结束后再更新。

## 安装到 Codex

把下面这句话发给 Agent 即可发起安装。

> 请阅读 https://github.com/fallingnight131/dev-mgmt-codex 的 INSTALL.md，为当前用户安装并验证开发管理插件。仅安装，暂不初始化项目。

[下载正式发行包](https://github.com/fallingnight131/dev-mgmt-codex/releases/latest) · [安装、升级与卸载](INSTALL.md)

支持 Windows、macOS 和 Linux 的 x64 与 ARM64。每个 ZIP 都是完整的本地插件市场，已包含对应平台的程序、Skill 和图标。用户只需准备 Git 和支持插件管理的 Codex CLI，无需安装 Go。

手动安装时，按 [安装指南](INSTALL.md) 核对同一发行版的 `SHA256SUMS`，将完整 ZIP 解压到固定目录，保留隐藏的 `.agents`。以推荐目录为例，在 PowerShell 或 Shell 中运行以下命令。

```sh
codex plugin marketplace add "$HOME/.local/share/dev-mgmt/marketplace" --json
codex plugin add dev-mgmt@fallingnight-tools --json
codex plugin list --marketplace fallingnight-tools --json
```

保留解压目录供后续升级使用。安装后用回执中的 `installedPath` 找到 `bin/dev-mgmt`（Windows 为 `bin/dev-mgmt.exe`），运行 `doctor` 自检。直接登记未构建的 GitHub 源码会缺少本地程序。

[接管已有项目](plugins/dev-mgmt/skills/workspace/references/setup.md) · [任务与记忆](plugins/dev-mgmt/skills/workspace/references/work.md) · [预览与运维](plugins/dev-mgmt/skills/workspace/references/operations.md) · [验收成果](plugins/dev-mgmt/skills/workspace/references/acceptance.md) · [Git 交付](plugins/dev-mgmt/skills/workspace/references/delivery.md)

## 在 Codex 中使用

先选择一个项目文件夹。在准备作为主工作会话的聊天里说「用开发管理插件初始化本项目。先盘点仓库、已有会话和未完成工作，给我看接管计划」。确认后，插件按范围整理文档和仓库、绑定身份，接管已有分支，并让原仓库保持在各自的主分支。没有 main 时选择远端已有分支。

| 用户可以说 | 处理方式 |
| --- | --- |
| 给我创建一个分支用于产品选型 | 建议 `feat/product-selection`，弹框选择推荐起点、获取最新基线或输入分支名，确认后再创建 |
| 这条 Work Item 怎么安排 | 核对版本和未完结任务，推荐归入具体任务或另建任务，待用户选择。也可只登记或暂缓 |
| 新建标书导出任务，前后端一起改 | 逐仓库确认基线，按目标建立跨仓库任务，登记各分支、唯一写入者与原生 Git 工作树 |
| 开工，继续上次的本地开发 | 运维核查已登记的端口、容器、数据库和服务版本，优先复用 |
| 看一下我刚手改的评分表 | 从基线重新组合已启用的任务及未提交文件，运行条件允许时刷新并打开实际入口 |
| 导出和选型一起验收，保留第二页 | 在同一预览环境冻结版本，逐任务记录结论、原件和效果图 |
| 比较最近两版，把第二版设为基准 | 并排对比对应页面，确认后固定样本及其适用条件 |
| 先写一份 Work Item 草稿 | 保存可编辑的本地草稿，保留手工调整 |
| 更新导出分支 | 获取登记的远端基线，保护本地变更，私有分支默认变基 |
| 提交导出功能 | 复核范围、身份及测试，按逻辑拆分。英文 `type(scope)` 后的描述和正文默认跟随用户语言 |
| 完结导出任务 | 核对交付、依赖、数据和占用，按授权回收任务资源，保留历史成果 |

新建分支任务由用户决定。Agent 会把本次需求概括成英文分支名，使用 `task plan` 读取本地起点，展示仓库、目标和选择理由。选择“获取并使用最新”只允许获取列出的基线，不会变基其他开发分支。未答复、暂缓或取消时不分配编号，不创建分支、会话或工作树。

收到 Issue 或 Work Item 时，先用 `issue route` 查找已有关系和未完结任务。归入现有任务需确认任务和工单版本。另建任务时接着确认基线。提交标题示例为 `feat(agent): 展示智能体工作流程并按权限区分概况和业务记录`。新工作区的 `commit.language` 为 `user`，已有工作区保留原配置。需要跟随对话语言时，可将原来的 `zh-CN` 改为 `user`，并核对仓库级覆盖。

## 文件和运行方式

```text
项目根/
├── repos/                  内部原仓库
├── references/             外部参考或路径登记
├── docs/                   项目共享文档
│   └── README.md           文档导航，分类目录按需创建
├── worktrees/
│   ├── tasks/任务ID/仓库ID/
│   ├── preview/仓库ID/
│   └── experiments/实验ID/仓库ID/
├── artifacts/              验收、构建、交付和报告
└── .dev-mgmt/
    ├── workspace.yaml      项目规则和默认值
    ├── repositories.yaml   职责、基线、远端和交付目标
    ├── services.yaml       服务、依赖和执行入口
    ├── environments.yaml   目标环境及占用策略
    ├── memory/             生效、待核实、历史记录
    ├── tasks/              需求、进度、分支和交付记录
    ├── operations/         预览清单、运行方案和项目脚本
    ├── acceptance/         批次清单和分项结果
    ├── issues/             问题记录及工单草稿
    ├── artifacts/          成果索引和基准样本
    ├── local/              本机会话、身份绑定、连接和可选凭据
    └── state/              预览、服务、占用和恢复记录
```

### 项目文档

空白工作区初始化后，`docs/` 下只有导航页 `README.md`。首次写入或迁入某类文档时才创建对应目录。已有导航、历史目录和手写内容会保留。若项目根目录本身是 Git 仓库，插件新生成的导航页仅在本机忽略，原有文档的跟踪状态不变。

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

[检查范围](https://github.com/fallingnight131/dev-mgmt-codex/blob/main/cmd/coverage/main.go)涵盖迁移与主分支切换、未提交改动恢复、Git 交付、任务与工作树创建、会话交接和归档、工作树回收、凭据、部署回退、预览和快照、验收、共享记忆、成果清理、成果归档和基准样本、冲突裁决、调研与本地问题记录、平台写入、Git 身份及命令执行、路径与文件锁。使用完整文件或完整函数，按当前平台参与编译的实现计数。每类独立判断，合计值仅供参考。新增会改写代码、凭据或外部状态的入口时，同时维护检查范围和失败用例。

异常中断测试在独立进程持有工作区锁时退出，再由新调用核对磁盘、Git 和模拟服务的实际状态。监听器测试在收到首次预览回执后强制终止测试创建的子进程，验证重启后能保留暂存区和本地编辑。其余故障测试在临时目录拒绝指定写入或 Git 命令，检查用户编辑、部分暂存、旧版数据和外部占用是否保留。需要定位问题时，可单独运行以下用例。覆盖率检查始终使用全量测试生成的报告。

```sh
go test ./internal/dm -count=1 -timeout=30m -run 'ProcessExit|ForcedTermination|Interrupted|Checkpoints|Rollback|Protection|Preserves|Isolation|Recovery|Guards'
```

在支持 Go 竞态检测且已启用 cgo 的开发环境执行 `go test -race ./... -count=1 -timeout=45m`。可另用 `-shuffle=on` 乱序运行，复现时把 `on` 换成测试输出中的种子值。

### 构建和验证原生插件

`go run ./cmd/release` 在 `dist/` 输出六个市场 ZIP 和一份 `SHA256SUMS`，并在 `plugins/dev-mgmt/bin/` 写入当前平台的开发程序。这些产物均不纳入 Git。构建器只打包明确列出的文件，核对平台、插件版本、市场索引、归档内容和执行权限。此命令仅生成本地文件。

正式发布前先构建，再设置环境变量 `DEV_MGMT_TEST_CODEX=1` 并运行 `go test ./cmd/release -run '^TestActualCodex

第三方依赖许可见 [THIRD_PARTY_NOTICES.txt](THIRD_PARTY_NOTICES.txt)。 -count=1 -v`。测试使用临时用户目录和 `CODEX_HOME`，从本机平台 ZIP 两次登记并安装，验证插件列表、缓存程序、图标、Skill 及卸载后的数据保留，不发起模型请求。要复验下载的同一份发行包，可将 `DEV_MGMT_TEST_DIST` 指向包含对应 ZIP 和 `SHA256SUMS` 的绝对路径，保留同一次构建产生的本机程序用于逐字节比对。

发布新版本时同步更新 CLI、插件清单和安装指南。用通过验证的提交创建版本标签，将六个 ZIP 和 `SHA256SUMS` 作为同一 GitHub Release 的附件。

第三方依赖许可见 [THIRD_PARTY_NOTICES.txt](THIRD_PARTY_NOTICES.txt)。
