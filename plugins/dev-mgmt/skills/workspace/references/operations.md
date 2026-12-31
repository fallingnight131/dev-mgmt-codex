# 预览、运维与部署

## 工作区整理时交接运行目录

收到目录迁移请求时，先核对原服务、启动入口、真实工作目录、命名卷和绑定挂载。按[运行环境迁移](setup.md#运行环境迁移)分批处理。保留 Compose 项目名、端口和数据源，避免因目录改名生成第二套容器或空库。授权停机、迁移文件、恢复服务分别核实。运维回报脱敏检查结果，主会话按清单执行迁移或回退。

发现 `INIT_RUNTIME_PENDING` 时先用 `init runtime` 回读现场。文件已迁入且状态为 `verify` 时，`ops discover` 会纳入已登记的新目录。核实新配置、外部调用和脚本信任，按原运行方案完成验证后登记回执。不要对未交接的目录重复启动，不把目录存在当成健康检查结果。

## 先区分查看、复用和运维操作

只看页面、核实前端热更新，直接查[现有入口](#在同一工作树改前端)。启停、更新、切版、部署和回滚默认由绑定的运维会话统筹，主会话说明目标、协调授权并转达结果。先复用在途请求。用户明确要求本次由当前会话执行本机操作时，按下文代办，保留长期分工。

1. **先判断意图。** 已知是在请求服务操作时直接使用下一步的 `ops route`，无需先执行 `doctor` 或完整 `status`。纯咨询、编写启动代码、局部单测或打开已就绪页面，不发启动命令。
2. **定位请求。** 在项目根用当前真实会话 ID 运行 `ops route`。复用已有 `request_id`，可选传 `task` 或 `tasks` 和 `existing`。只传脱敏摘要，`origin_task` 是发起会话绑定的任务。

```json
{"request_id":"start-1001-demo","request":"启动自建数据库版","task":"1001","existing":"数据库已就绪，API 正在编译。复用现有进程，只补缺项。"}
```

| 返回的 state | 下一步 |
| --- | --- |
| `existing` | 先看 `existing_request` 中原计划、执行方、阶段和结果。核实现场和 `session receipt`，不重复发送或执行。 |
| `dispatch` | 核对 `target` 的项目归属、实际名称、活跃状态和既有请求。相同请求继续跟踪。需要跨会话时按下面流程授权并发送。 |
| `handover` | [交接](rotation.md)尚未结束，保留请求，查 `rotation show` 或请主会话核实。接管后重新分派。 |
| `unbound` | 建议复用或新建并绑定运维会话。用户明确委托且范围可核实的本次本地操作也可由当前会话代办，不能因目标离线自动接管。 |
| `execute` | 当前为绑定的运维会话。按用户授权检查真实现场、制定方案、执行并回报。不得再转派给自己。 |

3. **确认发送权限。** `requires_send_permission` 表示需要核对跨会话发送授权。用户明确授权了本次目标和内容且客户端允许时，直接发送，无需重复询问。仅说“启动”可识别运维意图，不能据此假定有跨会话发送权限。若缺少授权，先弹框列出「交给『运维管理』并授权发送本次启动请求」「只查看当前运行状态」「暂不启动」。无法弹框就用对话。未获授权前不发送、不运行。共享服务器覆盖等操作仍单独确认。
4. **实际交接。** 发送前再查目标 ID。同一请求使用唯一消息 ID，以 `session record` 登记 `pending`。用客户端 `send_message_to_thread` 向核实后的运维会话发送项目根、任务／版本、环境、请求、已知现场、复用约束与需要回报的检查项。不要传凭据、授权口令或原始日志。不得使用临时子 Agent 替代运维会话。

```json
{"id":"start-1001-demo","target":"实际运维会话ID","status":"pending","summary":"任务 1001 自建数据库版，复用已有进程并核实就绪状态"}
```

5. **跟踪并汇报。** 保持 ID、目标和摘要不变，用真实 `receipt` 按实际状态登记 `sent`、`started`、`done`。已有终态证明时可直接登记，不能虚构中间阶段。工具超时、会话离线或中途轮换时先查目标会话和现有请求，再决定是否续办。只收到消息不代表启动成功。主会话等运维返回实际进程、端口、健康检查、访问地址及遗留问题，再向用户汇报。已有启动器在运行时交接给运维继续跟踪，禁止重跑或擅自终止。缺工具或授权时保留待办，明确说明当前状态。

已接管的成员可只读使用 `ops resolve`、`ops entry`。指定本次代办时，主、开发或运维会话在 `ops plan` 传 `delegate_once:true`、唯一 `request_id`、明确的 `action` 和单个具名实例。仅限本机非共享范围，不能代办跨工作树切换、改绑、共享部署或跳过交接。沿用计划执行方。用户指定已审阅的本机项目脚本时，确认入口、授权和占用，避免与在途操作并发。事后用 `reconcile` 核实已登记实例，未登记或不能证明的结果标明待核实并交回运维。禁止借用会话 ID。

交接后复核旧计划的执行权和现场。已有监听交接期间暂停刷新，验证新绑定后沿用原进程。旧版监听不能识别新绑定时，核对 PID 和启动时间后有序接续。

## 在同一工作树改前端

运维第一次启动项目开发服务器，声明 `launch: watch` 和 `update: hot_reload`，设置第一个 `build_inputs` 为 Web 仓库。服务 `probe` 须从实际进程核实开发目录，按工作区相对路径返回 `directory`，核实真实入口和上游。保存文件后的热更新由项目开发服务器完成。

`ops entry` 可同时指定期望任务和仓库，防止看错工作树。

```json
{"instance_id":"selection","service":"web","task":"1001","repo":"web"}
```

检查 `live`、`worktree`、`url`、`revision` 和 `dependencies`。`page_verified:false` 表示尚未核实页面。对普通文字、样式、布局或组件变更，复用已核实的当前入口，必要时刷新页面并检查目标元素。不必每次派发、编译后端、重启数据库或新增监听。页面未更新先查目录、热更新连接、编译错误、缓存和代理。依赖、锁文件、环境或构建配置改变才考虑安装缺失依赖或仅重启 Web。接口或协议改变时再核实联动的服务。固定版、生产包和集成副本不能当实时目录。

## 识别与选择服务运行方式

收到“启动自建数据库版”，先沿用已确认的 Web、API 和 Worker 运行方式。用户只选了数据库，不能据此把 Docker Worker 改成原生进程。把以下五项分别核对。

| 需要核对的维度 | 配置依据 |
| --- | --- |
| 哪份代码 | 本次 `targets[].source`、工作树或已保存版本 |
| 开发版或测试版 | 方案的 `mode` 标识，如 `development`、`test` |
| 每项服务在哪台主机 | `services.<服务>.host` 对应 `environments.yaml` |
| 连哪个数据库 | 方案的 `database` 脱敏别名、依赖的连接引用和实际资源键。别名不提供访问权限，也不代替实际连接校验 |
| 每项服务怎么运行 | 逐服务的 `native` 本机或目标机进程、`docker` 独立容器、`compose` Compose 服务、`existing` 仅复用外部依赖 |

**首次接管、旧项目首次启动、用户要求切换、方案缺失或与现场不符时**，先读目标方案及运维记忆，再执行 `ops discover`。平时已登记且无歧义的启动直接走 `ops resolve` 和运行计划，避免每轮扫描。示例项目的目标任务为 1001。

```json
{"profile":"local","tasks":["1001"],"containers":true}
```

- 查看 `hints` 的相对文件名、行号及服务名，配合 `candidates`、`conflicts`、`review` 和实际规范核对。静态读取工作区、原仓库、指定任务和运维脚本目录中的部分启动文件，如 Dockerfile、Compose、Justfile、Makefile、README、AGENTS 和启动脚本。每个文件不超过 512 KiB，最多 96 个文件。手动复核遗漏、无法读取、动态生成或命名特殊的入口。禁止执行发现的命令来猜运行方式。
- 允许检查本机 Docker 时传 `containers:true`，读取包含已停止容器的清单。只返回与项目关联的脱敏元数据。`workspace` 来自 Compose 工作目录，`name_only` 仅为同名前缀，需另核归属。`not_checked`、`unavailable` 或 `nonlocal_skipped` 不代表项目使用本机进程。远端服务由运维在相应授权内核实。只发现 Dockerfile 也不能断定某服务应使用 Docker。
- 对照 `declared`、`selected.services`、`missing` 与现场的进程、容器、端口、挂载、卷、队列、回调及数据。原脚本、旧容器或记忆可以过时。没有已确认选择、多种方式互相矛盾、实际与已选方式不符或需改动选择时，先弹框，只问未确定项。示例选项为「按项目规范，Web/API 原生，Worker 用 Docker，保留自建库」「经核实沿用现有原生 Worker」「自定义或暂缓」。只提供当前确实可行的选项。已确认且仍适用的选择优先，存量线索没有变化时无需重复询问。结果未定时保留现场，禁止自行降级、替换容器或重建数据。
- 主会话或运维按真实答复执行 `ops choose`。原样带回本次发现用的 `profile`、`tasks`、`containers` 和返回的 `plan`，传这个方案的完整选择。脚本或证据变化引发 `PLAN_CHANGED` 时重新盘点。下例仅适用于已核实有这四项的方案。

```json
{"profile":"local","tasks":["1001"],"containers":true,"plan":"本次发现返回的 plan","services":{"web":"native","api":"native","worker":"docker","db":"existing"},"confirm":true}
```

选择保存在 `.dev-mgmt/operations/runtimes/<方案>.yaml`，含服务、确认会话和时间。工作区会话共享，轮换后继续读。服务也可在项目方案中显式声明 `runtime`，两处都填写时必须一致。变更前先处理旧实例和活动验收。`existing` 仅搭配 `source: existing`，对应服务只探测和复用。更换库、主机或版本不自动更换服务运行方式。既有脚本若不支持所选方式，先经授权完善适配，再按 `ops inspect`、`ops trust` 复核脚本、依赖与生效配置。

**停止条件**。`setup_required` 或 `SETUP_REQUIRED` 表示没有可运行服务，允许先保存选择，随后补齐服务清单、主机、依赖、方案及脚本。`needs_choice` 或 `RUNTIME_CHOICE_REQUIRED` 先按上面的流程核实。`RUNTIME_MISMATCH` 保留现场，核实真实进程、容器和脚本的回执。不能把发现线索、成功保存选择、路由结果或 `ready` 当成已启动。禁止在失败后直接执行历史脚本、用 `run` 绕过运维计划或擅自换成另一种启动方式。

## 由运维选择代码和运行方案

运维先按本次请求读取适用的运行手册和运维记忆。中断、恢复或需要检查完整现场时再查 `status` 及未完成操作。项目启动后仍由同一运维会话管理多套实例。没有使用 Docker 的项目无需引入 Docker。复用现有容器、Compose 项目、卷、进程和外部数据库前核实归属。重启电脑后不能只凭上次的服务记录认定仍在运行或已经停止。

1. 运维调用 `ops resolve`，可先传 `{}`。查看 `tasks`、`unavailable`、`profiles`（含别名、模式、各服务目标）、`instances` 和 `choice`。此步不生成快照、不运行项目脚本。选择代码、开发或测试模式、主机、数据库是不同问题。「自建数据库版」可以只确定数据库。开发会话说「跑这个」优先采用来源任务。主会话说「启动」有多种候选时，列出相关任务、上次实例和其他方案。不得默认全部集成，也不得默认恢复旧副本。
2. 用户本次明确范围、仍生效的限制、用户保存的适用默认值和现场唯一可行方案共同决定目标。上次成功记录只用于推荐。要求最新时按选定来源重新读取本地内容，不自动拉取、提交或推送。新版本与数据库不兼容时说明证据，提供已验证的隔离库、核实迁移或暂缓。回到旧版需用户明确选择。
3. `needs_choice` 时只问有歧义的项。「启动 1001 和 1002」先弹框提供「分别运行，两个入口」「合起来运行，一个入口」「自定义」。多套环境优先给出可执行的组合，例如「1001 当前工作树 · 本地开发 · 自建库」。运维在后台时由用户所在会话展示同一组问题，带请求编号和候选修订回传。跳过或无法获得答复就保留待办。`blocked` 时解释原因。`ready` 表示来源已解析，仍需运行前检查。
4. 用同一请求编号 `request_id`、返回的 `choice` 和确认的 `targets` 调用 `ops plan`。先核实每个实例的来源、合并成员、方案、实际占用和预期变化。`choice` 变化时重查候选，只复核差异。只选 `services` 中所需服务，程序自动补齐构建和运行依赖。一个服务组可包含 Web、API、Worker 等，多个实例可以使用不同方案。

**两个入口**。以下为 `ops resolve` 和 `ops plan` 的请求示例。实际执行时使用当前 `choice`。用户允许持续更新时才设置 `watch`。

```json
{"request_id":"compare-01","targets":[
  {"instance_id":"selection","name":"产品选型","profile":"local","source":{"kind":"worktrees","items":[{"task":"1001"}],"content":"working"},"watch":true},
  {"instance_id":"access","name":"权限管理","profile":"local","source":{"kind":"worktrees","items":[{"task":"1002"}],"content":"working"}}
]}
```

**一个入口**。组合两个任务，固定输入用于验收。

```json
{"request_id":"joint-01","targets":[{"instance_id":"joint","profile":"local","services":["web"],"fixed":true,"source":{"kind":"worktrees","items":[{"task":"1001"},{"task":"1002"}]}}]}
```

| 来源 | 运维处理 |
| --- | --- |
| `worktrees` | 一个目标内组合多项。省略 `repo` 取该任务与本次服务相关的仓库。只取某个仓库用 `{"task":"1001","repo":"web"}`。缺失仓库可显式加 `{"repo":"api","baseline":true}`。 |
| `all` | 一次性展开当前活动任务，先展示纳入、暂停、待接管和不可用项。对本次服务无关或缺失的成员先澄清。新增任务不会自动加入正在运行的实例。 |
| `baseline` | 只读登记的本地基线，在隔离目录运行，原仓库保持原状。 |
| `saved` | 同时提供 `version`，核实保留引用、任务、配置、数据和制品。含实时目录的版本不能当历史快照恢复。 |

- 同仓库多来源按基线和依赖顺序合并。不同仓库各一份可以直接混用。`fixed:true`、仅提交版、远端及要求固定输入的构建使用固定内容。核实 `scope.instances[].run.directories` 和 `direct`。固定部分使用分离 HEAD 工作树 `worktrees/integration/<实例>/<仓库>/`。冲突时保留原实例和所有成员。
- `instance_id` 用稳定小写标识，最多 64 字节，保留 `legacy`。同版本另开实例时使用不同 ID。按 ID 操作，不能仅凭名字、PID 或端口判断归属。

### 区分启动、重启、更新和切换

先确认入口、当前数据、在途工作流和资源所有者。`ops plan` 的 `action` 与 `only` 都在顶层。首次创建用目标的 `services` 和 `source`，操作已有实例时通常只填实例 ID。仅当唯一候选明确时，启动或恢复可省略 `targets`。

| 意图 | 计划和结果 |
| --- | --- |
| 启动、和上次一样 | `start` 指定已有 ID 且不改来源，或 `restore`。复用健康项，补齐缺项，保留有意关闭的服务。实时目录反映已保存内容。 |
| 只重启 API | `restart` 和 `only:["api"]`，用原产物或原目录。没有可核实的产物时说明原因，不隐含升级、编译、迁移或清缓存。 |
| 启动最新代码 | `update` 重读已选来源，按变化更新。说明工作树、提交或基线。不会自动拉远端。 |
| 重新构建 | `rebuild` 强制重建所选可构建项。数据、卷及无关服务不在范围内。 |
| 切到另一工作树 | `switch` 传原 ID 和完整新来源，保持兼容的方案和服务集合。只切 Web 时可用 `only:["web"]`。输入不同的后端制品只有核实契约、数据和环境后才可用 `compatible:true` 保留。说明各服务实际版本，保留旧版不可作为整套新版验收。其他组合另开实例或明确协调停换。 |
| 停止 | `stop` 可限定 `only`，先核实仍在使用它的依赖。保留数据。 |

```json
{"request_id":"restart-api-01","action":"restart","only":["api"],"targets":[{"instance_id":"selection"}]}
```

实例计划先看每项的动作、保留原因、成本和阻塞项。切换前如需预构建，用 `ops apply` 传 `{"id":"原计划ID","decision":"prebuild"}`，只准备并校验产物，消耗原计划。随后用新请求编号重新计划，核实资源未变并复用产物后切换。构建失败保留原入口。独占端口、消费者和数据迁移先交接。中断后先对账，核实旧进程、容器、端口和作业，不能因旧登记未清就停掉陌生进程或重复消费。
- `instance_id` 用稳定的小写标识，最多 64 字节，保留 `legacy`。未传时由目标生成。另开同版本时使用不同 ID。已运行实例按 ID 操作，不按名字、PID 或端口操作。`ops plan` 输入 `{"action":"restart","targets":[{"instance_id":"selection"}]}`。`restart` 沿用已固定版本或原实时工作树，`update` 重新读取已选成员，`stop` 只停受管服务。更换来源或服务范围时另起实例，或确认后先停原实例再重新计划。停止不删除数据。

生成固定版本时，先将预期提交写入 `state/previews/<版本>.yaml`，再逐仓库建立引用。进程中断后带 `preparing` 的记录不能用于启动或清理。核实原始输入未变后，用同样的目标重试 `ops plan`，只补缺失的引用。已有引用或准备记录不符时保留现场，核对各仓库提交，禁止强制重置。

### 仅生成文件预览

文档、模板等无需服务的项目，用服务为空的方案显式给出 `files_only` 仓库列表。仍由运维走 `ops resolve`、`ops plan` 和 `ops apply`。固定副本在 `worktrees/integration/proof/web/`，不启动服务，不支持 `watch`，不可与服务列表混用。下面以 `web` 为仓库 ID。核对后可为 `proof` 申请验收。结束浏览按实例 ID 停止占用，保留文件和历史依据。

```json
{"targets":[{"instance_id":"proof","profile":"local","files_only":["web"],"source":{"kind":"worktrees","items":[{"task":"1001"}],"content":"working"}}]}
```

## 冲突与排队

运行前读脚本全文和调用链，检查实际连接、自动迁移、缓存、队列投递及消费、定时器、共享目录、回调、账号、内存与外部副作用。在 `operations/runbooks/` 记录启动、探测与回退方法。用 `memory put` 维护已验证的环境组合、用户约束、证据和失效条件。脚本、配置、网络或服务身份变化时重新核实。禁止在这些位置记录秘密。

- `scope.issues` 给出冲突实例、占用者、实际资源和建议。`scope.blocked` 非空时不执行。按真实可行性弹框，例如「保留 A，B 改用独立库和队列」「只启动 B 的 Web 和 API」「等 A 释放后再运行」「暂缓」。精简启动前还要确认 API 不向另一套队列投递。隔离方案会影响数据、成本、功能或外部状态时需用户选择。未经确认不抢占、不自动新建数据库或关闭后台服务。
- 临时联调或人工查看前可用 `ops hold` 输入 `{"instance_id":"selection","reason":"正在联调登录回调","confirm":true}`。核实用户、回调和异步作业已结束后传 `{"instance_id":"selection","release":true,"confirm":true}`。占用阻止插件切换，项目自身的热更新仍可能读取实时目录。需要稳定版本时先用固定副本。
- 登录时才独占的资源可在后台并行启动，真实登录按[验收队列](acceptance.md)交接。启动即覆盖唯一回调、同库迁移或抢占端口时，从启动步骤开始等待。不要以关闭登录检查、模拟用户或改动认证配置代替验收。运维退出或会话轮换不释放占用。
- 已授权的本地实时实例可选 `watch:true`，由运维运行一次 `preview watch`。监听器随实例增减调整范围，文件变更只触发相关订阅，定期复查。未授权自动更新、验收或联调占用时先等待。运行脚本自身已有热更新时优先复用它。默认 600 毫秒防抖，每分钟本地复核，不轮询远端。核对 `state/watcher.yaml` 和实际进程。Windows 后台用隐藏窗口。`{"once":true}` 只检查一次。`preview stop` 传监听 ID 请求退出，业务实例继续运行。
- 收到 `BUSY 资源正在使用 workspace.lock` 时，先等当前刷新或部署完成，再核对监听 ID 和运维绑定。停止监听时用同一 ID 重试，不能删锁或直接杀进程。涉及服务变更时先查操作回执和实际状态，再决定是否重新计划，避免重复执行。

## 兼容旧项目

v0.8.0 统一按实例按需预览。`preview select`、`preview refresh` 已移除。旧开关即使为真也不会创建个人主干、登记新任务或更新旧清单。`watch_user_saves` 仅控制明确订阅的实例。保留旧 `auto_refresh:false` 的禁用意图。`task snapshot` 仍可检查单个任务。

v0.12.0 不改写既有脚本或停止服务。首次使用先核实原方案，旧配置未标注 `launch` 时检查入口是否隐藏编译、写死提交或排期。把任务、版本、启用项改成参数时独立审查和试运行，按新哈希确认信任。旧计划先核实执行方、日志和现场，范围改变再生成计划。

1. 升级前核对各会话版本、旧监听 ID、作业、人工占用、活动验收和部署回执。已经启动的旧二进制不会因安装新版自行退出。按原授权通过 `preview stop` 传 `{"id":"已核实的监听ID"}` 并确认实际退出。保留原分支、`worktrees/preview/`、`operations/preview.yaml`、脚本、数据、旧回执及受保护的版本引用。
2. 已启动的旧服务先核对原配置、归属、修订和工作树。旧全局 `source: preview` 仅支持按登记方案核验后停止，示例 `ops plan` 输入 `{"profile":"local","stop":true}`。旧独立实例按 `action: stop` 和 `instance_id` 处理。核实共享目标并取得授权后才执行 `ops apply`。旧批次先完成或按要求中断。状态不一致时由运维核对，不能强行覆盖。
3. 主会话或运维执行 `ops migrate` 传 `{}`，查看 `changes`、`profiles`、`preserved` 和 `blocked`。活动实例、验收、旧监听、未完成切换或部署先交接。配置清理可选，只有确认后再传 `{"plan":"本次预检返回的 plan","confirm":true}`。程序先按原内容校验备份 `local/migrations/workspace-<摘要>.yaml`，随后原子更新 `workspace.yaml`，清理旧汇聚开关、旧默认个人主干模板并调整验收环境。自定义个人主干模板仅用于历史分支保护。重复检查应为 `current`。不会修改仓库、脚本、实例、验收记录、数据库或卷。
4. 对每个待使用的方案按[识别与选择](#识别与选择服务运行方式)处理。旧入口改为 `source: workspace` 前要适配实例参数、路径、上游路由和运行方式探测，禁止只改字段名。复核真实服务和脚本后重新信任，再由运维按用户要求启动。原运行方式不变时也要补齐旧方案的声明或持久化选择。
5. 旧排队申请保留。无实例标识的请求在 `acceptance next` 中等待。核实真实组合后由运维在 `acceptance start` 同时明确 `instance_id` 及 `requests` 中的原请求 ID。禁止自动转派。已保存的历史版本只通过明确的 `saved` 来源复现。

清理旧版本先用 `preview prune` 读候选。把仍需复现的版本放入 `keep`。程序保护运行、回退、计划、验收、问题及成果所引用的版本。用户确认后传相同 `keep`、`plan` 和 `confirm`，仅释放核实的插件 Git 引用，保留数据、历史记录、现有工作树和成果。

## 复用已验证的启动方案

首次接入由运维确认方案别名、服务依赖、资源约束、运行手册和脚本，按下文审查并试运行。将用户已确认的用途、适用条件、入口和例外写入运维记忆，避免每次重写脚本。只有健康检查通过并登记成功，实例才有 `verified_at`，停止服务保留最近验证记录。旧版没有凭证时按首次核实处理。

已明确来源时将 `targets` 直接交给 `ops resolve`，按 `reuse[实例ID]` 继续。`ready` 只代表输入可解析。`verified_instance` 和 `verified_at` 指上次成功验证，不代表进程仍在线。

| 状态 | 运维下一步 |
| --- | --- |
| `unverified` | 核对适用的方案和脚本，再正常计划。 |
| `reusable` | 复用原方案，按当前代码、版本和资源执行 `ops plan`。业务页面改动仍会按需要重载或重建。 |
| `parameters_changed` | 复用脚本，将新的任务、实例等作为参数。检查端口和共享资源。 |
| `check_at_plan` | 组合、固定版本或已有实例需要在计划阶段核实实际输入，查看 `scope.reuse`。 |
| `structure_changed` | 核查 `changed` 指出的仓库。确认新依赖、入口或 Worker，必要时调整服务定义和脚本。自动更新暂停，执行前确认受影响的主机。 |
| `review_required` | 查看 `ops inspect` 的 `review.changed`，按脚本、服务、主机、部署参数、连接等逐项复核。获得授权后再用当前哈希 `ops trust`。 |
| `binding_changed` | 正在运行的实例绑定与新配置不同。保留现场，按原绑定核实并协商切换，不用新配置强行接管。 |

程序比较已选仓库根的 `package.json`、`pnpm-workspace.yaml`、`go.mod`、`go.work`、`Cargo.toml`、`pyproject.toml`、`Dockerfile` 和常见 Compose 清单。多目录项目在 `services.yaml` 的对应服务下补充必要文件。键须属于 `build_inputs`，只用非敏感、仓库相对的普通文件，不接受通配符。直接运行取当前工作树，固定及集成版本取选定提交。未登记的自定义结构变化仍由运维核对。

```yaml
structure_files:
  web: [frontend/package.json, worker/launch.yaml]
```

方案复用不改变权限。即使 `reusable` 也要核实资源、实际健康、共享覆盖授权和失败回退。升级后首次成功运行才会产生结构记录。验收冻结、交接或脚本变化时按原保护处理。

## 运行方案

以下文件均位于 `.dev-mgmt/`。示例脚本名是需要项目提供的入口。根据现有启动方式核实服务、命令、权限、影响和工作目录，再编写适配脚本。支持本地、专用开发、共享开发和测试环境。生产环境不开放。一个方案可组合多个目标。项目无需服务时见[仅生成文件预览](#仅生成文件预览)。

`services.yaml` 为每个服务设置 `build_inputs`、`paths`、`build_dependencies` 和 `inputs`。包含真实共享协议、锁文件、构建配置、工具链及影响构建的参数。范围不确定时覆盖整个相关仓库。`runtime_inputs` 只描述运行参数，`runtime_dependencies` 决定启动顺序和上游。持久依赖如数据库可设 `persistent:true`，普通应用重启和更新不联动它们。只探测的外部服务使用 `update: reuse`。敏感值使用引用。

`launch` 可选 `source`（直接运行）、`watch`（本地非共享开发服务器）、`artifact`（`build_and_restart`，构建和启动分离）或 `combined`（旧入口含隐式编译）。最后一类若需重新执行，先说明成本并选择更新或拆分脚本。对 `artifact`，构建脚本按 `build_key` 隔离输出，启动入口直接接受校验后的 `output`。构建依赖与运行依赖分开，保留项目已有的增量缓存。

```yaml
services:
  db:
    update: reuse
    actions:
      probe: [db.sh]
  web:
    build_inputs: [web]
    paths:
      web: [src, package.json]
    inputs:
      node: "24"
    runtime_dependencies: [db]
    update: hot_reload
    actions:
      probe: [web.sh]
      start: [web.sh]
      reload: [web.sh]
      deploy: [web.sh]
      stop: [web.sh]
      rollback: [web.sh]
```

`environments.yaml` 中 kind 可选 local、private、shared、test。未知归属不放行。共享测试服务器也要设 `shared: true`。所有部署方必须共同使用同一把目标锁。本地文件锁不能替代这一条件。

```yaml
environments:
  local:
    kind: local
  team:
    kind: shared
    address: dev.example.invalid
    lease:
      acquire: [lease.sh]
      release: [lease.sh]
      pin: [lease.sh]
      unpin: [lease.sh]
```

`operations/profiles/local.yaml` 示例。另建方案时用对应名称，并向运维命令传 profile。更换默认方案需用户明确要求。

```yaml
name: 本地自建库
aliases: [自建数据库版, 本地库]
mode: development
database: local-pg
services:
  db:
    host: local
    source: existing
    runtime: existing
    connection: database
    resources:
      - {kind: database, key: "local/cluster/app", mode: shared}
  web:
    host: local
    source: workspace
    runtime: native
    port: 5173
    port_end: 5199
    resources:
      - {kind: path, key: "cache/{instance}", mode: exclusive}
      - {kind: sso, key: "test/portal/callback", mode: exclusive, stage: acceptance}
```

- `workspace` 使用选定代码，`existing` 仅复用。示例假设双方都可安全共享本地库，实际存在迁移、写入干扰或外部副作用时应设 `exclusive` 或改用独立方案。实例服务和复用依赖均须填写 `resources`，确认没有其他冲突资源后才显式填 `[]`。
- `kind` 用同一项目内统一的小写类型。`key` 是经过核实的物理目标，两个连接别名指向同一数据库时写同一键。`mode` 仅在双方均为 `shared` 时允许共享。`path` 检查父子目录。按实际隔离范围为队列投递者和消费者声明同一 `queue` 键。只有确实按实例隔离的路径、队列等才使用 `{instance}`。`sso` 和 `account` 对应认证入口和账号。省略 `stage` 表示在整个运行期间占用，`acceptance` 表示仅联调或验收时取得占用。启动就会发生的动作不得推迟声明。端口由程序管理，禁止伪造 `kind: port`。
- 本机固定端口省略 `port_end`，有明确授权时传入闭区间上限。程序探测 IPv4 回环可用性，脚本仍需核实实际监听地址、端口绑定、外部进程、远端占用和代理路由。资源身份不明时返回失败，禁止根据名称、目录或端口猜测。

## 项目文件落点

平常重启不清理缓存。切换版本先核实已有程序和回退入口，能复用就直接启动。必须构建时按[构建缓存兼容条件](cache.md#先分清什么可复用)选稳定目录，核对工具实际生效路径。避免仅为启动就改写构建时间戳或创建整套新缓存。混有启动清单和可执行文件的旧目录只作复用入口，具体中间目录分别核实。资源声明使用与真实缓存路径一致的 `path`。空间可能不足时先用 `cache inspect` 传预计需要的 `need_bytes`，无需每次遍历。

依赖、前台命令、日志轮转和低频巡检见[命令与日志](execution.md)。已登记脚本使用注入的目录，无需额外执行 `workspace env`。核实当前工作目录、实例目录、数据库和实际输出。用户指定外部路径及 Docker 自管存储保留原设置。

本地服务启动器将业务进程的标准输出和错误流分别重定向到绝对路径 `DEV_MGMT_STDOUT_LOG`、`DEV_MGMT_STDERR_LOG`，位于实例对应的 `DEV_MGMT_LOG_DIR` 下。先核对两项均已设置，禁止回退到根目录或使用相对日志名。缺少变量的旧启动器要先适配和重新审查。长期进程沿用项目的轮转策略。不要把脚本自身收到的 JSON、凭据、健康回执或控制输出写入业务日志。

## 脚本协议

服务可选 `recipe: api-build` 引用[项目编译方案](builds.md)。需要已有 `build` 动作，方案的 `repo` 在服务的构建仓库内。`recipe` 中的有效命令、工具链、目标、变体及影响结果的选项进入构建标识，按路径限定时补入声明的输入文件。纯并发参数不改变产物键，配置变化仍需重核信任。旧服务无需新增字段。

构建动作从输入的 `recipe` 对象和子进程环境取得本次设置。脚本负责按实际来源目录、`cwd` 和参数数组执行，验证工具链、声明输入及真实产物，不能把 JSON 当命令字符串求值。插件不代跑第二遍。直接工作树可用其登记的专属目录，组合与固定构建不可借用成员任务的专属目录。运维按实例和服务记录直接工作树的构建引用，预构建不能淘汰回退引用。`report_group` 仅用于前台 `run`。制品仍须放在 `artifacts/builds/` 并通过原有内容校验。回退版本确已停用后再复核 `build retire`。

动作值是参数数组。首项必须是 `operations/scripts/` 内的相对文件名。支持原生可执行文件、sh 执行的 .sh 和 pwsh 执行的 .ps1。其余项为静态非敏感参数。默认工作目录为项目根，环境变量 `DEV_MGMT_ROOT` 指向该根。标准输入为单个 UTF-8 JSON 对象。默认超时 120 秒，服务的 timeout 最长 7200 秒。长期服务须由项目自身的进程管理机制托管，操作脚本在就绪后退出。脚本要保证失败重试可核查、无并发覆盖、无秘密回显。

- 适配器按 `runtime` 选择具体执行方式，同时读取可选的 `mode`、`database` 标识。Docker 或 Compose 不可用时报告失败，不得改为原生执行。复用已有部署前查明实例标识、服务、项目、镜像及实际数据归属。
- 输入包括 action、profile、host、address、service、resource、port、connection、revision、previous、preview、heads、lease。revision 为目标服务输入版本，previous 为变更前实测版本，heads 是仓库 ID 到候选提交的映射。动作调用时按需读取。用户已指定凭据引用的服务收到 credential，构建后收到 output。禁止写入日志或命令行。
- 实例协议增加 `instance_id`、`directories`（仓库 ID 到工作区相对目录）、`ports`（实际分配的受管端口）、本服务的 `resources` 及 `dependencies`。上游表按运行依赖 ID 列出 `host`、`address`、`port`，可含 `instance_id`、`connection`。配置 Web 时必须指向这一套 API。`DEV_MGMT_INSTANCE_ID` 标记实例。构建期间尚未切换工作树，`build` 不传 `directories`。实时目录会有未提交修改，不能只用 `heads` 代表当前文件。
- `probe` 只读，标准输出只允许脱敏 JSON。状态可为 absent、healthy、unhealthy。就绪必须包含真实版本和稳定资源 ID，不能用期望值冒充实测值。按实际情况返回 owner、updated、occupied 和无凭据的 url。复用实例时以探测到的真实资源为准。实例探测必须按实际解析结果返回 `port`、同序 `resources` 和 `dependencies`。启动前即使状态为 `absent` 也要验证解析结果。已声明运行方式的受管服务在非 `absent` 状态必须报告实测的 `runtime`，仅接受与生效方式一致的结果。核实进程可执行文件或 Docker 容器标识与 Compose 标签，不能用输入冒充探测。已存在的受管服务 `owner` 必须是实际实例 ID。`resource` 用跨配置唯一的脱敏物理服务标识。核对实际路由、数据库版本和用户角色，禁止原样回显期望值冒充核实。
- `build_and_restart` 先执行 build。固定来源按候选 heads 在隔离目录构建。显式支持直接工作树的制品构建读取 `directories` 指定的真实内容，校验输入漂移，输出不得写入在线目录。脚本仅输出 `{"path":"artifacts/builds/版本/包名","sha256":"完整的十六进制校验值"}`，严禁暗中部署。启动和回退核实真实产物。受管进程尽可能返回稳定 `resource` 和实测 `started_at`，防止 PID 复用。
- `start` 用于缺失实例，`deploy` 更新已有实例，`reload` 刷新热更新实例，`stop` 只停止登记归属的资源，`rollback` 恢复 previous 指定的版本。退出码 0 只表示脚本执行成功，随后由 probe 核实。脚本须保留可用回退材料，不重置数据库或删除数据卷。
- 共享入口的 acquire/release 按 lease 标识取得及释放更新权。pin/unpin 持有及释放跨机器验收占用。脚本应核实所有者、拒绝其他更新者、允许当前所有者幂等重试，返回 `{"ok":true}`。实际部署脚本也要检查同一占用，拒绝过期租约。没有这样的共用入口时只盘点，向用户说明限制。

```json
{"state":"healthy","runtime":"native","revision":"服务实测版本","resource":"local/selection/web","owner":"selection","port":5173,"occupied":false,"url":"http://127.0.0.1:5173",
 "resources":[{"kind":"path","key":"cache/selection","mode":"exclusive"},{"kind":"sso","key":"test/portal/callback","mode":"exclusive","stage":"acceptance"}],
 "dependencies":{"db":{"host":"local","address":"","port":0,"connection":"database"}}}
```

## 核对和执行

1. `ops inspect` 读取配置及脚本哈希。先审查脚本全文及其调用链、运行位置、作用范围和回退能力。确认后 `ops trust` 输入 `{"profile":"local","hash":"返回的配置哈希","automatic":true,"confirm":true}`。脚本或配置变化需复核。automatic 只适用于明确授权的本机或个人专用范围。脚本具有本机用户权限。
2. `ops plan` 按前文传 `targets`。计划先联合检查再逐套执行。查看 `scope.instances` 中的任务、来源、版本、资源、构建、复用、部署与回退范围。计划不能占住真实端口，执行时要重查，变化则重新计划。重复请求先核对真实服务，避免重复创建。
3. **每次实际覆盖共享环境都要重新弹框**，列出服役主机、当前版本、上次部署人和时间、服务和任务、候选、占用、中断影响、回退范围。未知信息标明未知。选项为确认覆盖、暂缓、取消。测试环境只在用户主动要求时操作。任何部署都不包括推送、不可逆迁移或重置数据。
4. `ops apply` 输入计划 id。仅在已获得授权时传 `confirm: true` 和计划要求的完整 `hosts` 列表。没有需确认主机时只需 id。暂缓和取消传 `decision` 为 defer 或 cancel。计划一次有效，15 分钟过期。条件变化后重新计算并确认。切换后查 `state/operations/instances.yaml`、`state/operations/deployments/` 和实际探测结果，失败时检查实际回退情况。不得自动重放授权。

进程突然退出先查 `status.pending_operations`（即 `status` 输出的 `pending_operations`）和 `ops recover`。对照部署日志、工作树和共享占用。核实后用 `ops recover` 传 `{"id":"部署子操作ID","confirm":true}` 按原身份探测，只有与变更前或已完成状态一致时才对账。混合版本、归属异常或处于回滚中时由运维核实。不要重新运行父计划、重复启动或释放他人占用。旧版仍核对 `endpoints.yaml`、原租约和旧脚本。

服务检查失败时按依赖的逆序恢复，随后逐个探测。一套失败时不停止其他已成功实例。检查父计划的 `results` 及对应子计划状态，逐套汇报成功、失败或未执行。`manual_recovery` 或 `unknown` 表示回退未得到核实。发现实例、负责人或版本被他人改变时，保留现状并报告。首次创建的预览工作树以及回退期间的人工修改都需要核对。

## 连接和凭据

`local/connections.yaml` 只放网络条件、主机、别名、端口、日志和引用。优先使用已获授权的 SSH 配置或环境自己的凭据入口。用户明确要求长期保存时才将 workspace.yaml 的 secrets.enabled 设为 true。文件位于 `local/secrets/<环境>.json`，明文可被有读取权限的程序访问。只用本机安全输入方式通过标准输入提供 ref、value 和 confirm。更新已存在项同时传 replace。禁止用命令行、聊天回显、脚本内容、记忆、产物或日志传递值。服务的 credential 只填精确引用。`secret check` 输入 `{"ref":"dev.databases.postgresql"}`，只返回是否存在。不要跨环境尝试备用凭据。

## 浏览器

先复核实测地址、运行版本和本次任务。使用客户端提供的 Browser Use 和可见的侧栏浏览器。主会话保留用户正在浏览的位置，优先复用已有页。开发会话用自己的标签页按实际版本复现和验收。不能假设标签页之间隔离登录态，也不能用同一 URL 切换后端版本。工具不可用时报告可访问地址、已验证范围及缺口。截图和输出按[验收指引](acceptance.md)保留。
