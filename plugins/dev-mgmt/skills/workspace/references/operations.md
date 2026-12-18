# 预览、运维与部署

## 先分派给运维管理会话

在已接管项目，主会话负责理解意图、协调和回报。运维管理会话唯一负责服务启停、运行方案、预览刷新、监听、部署和回滚。任务号、分支、环境和脚本只决定运行范围。用户说「启动自建数据库版」时，即使只有一个本地启动脚本，也走下面的流程。

1. **先只读定位。** 用当前真实会话 ID 查 `status`。核对项目、`sessions.operations_session`、`operations_route`、任务、预览版本和上次运行方案。若“启动”在当前上下文明确指服务，直接按运维请求处理。实际含义、环境、版本有多个可能时只澄清有歧义的项。单纯询问怎样启动、编写启动代码、运行单测或打开已就绪页面，不发启动命令。
2. **生成分派建议。** 运行 `ops route`。只传必要的脱敏信息，`task` 和 `existing` 可省略。不得先直接执行项目命令。操作前重查绑定，轮换后按新 ID 重新核实范围。

```json
{"request":"启动自建数据库版","task":"1001","existing":"数据库已就绪，API 正在编译。复用现有进程，只补缺项。"}
```

| 返回的 state | 下一步 |
| --- | --- |
| `dispatch` | 核对 `target` 的项目归属、实际名称、活跃状态和既有请求。相同请求在执行时继续跟踪。按下面流程授权、发送和回读。 |
| `handover` | [交接](rotation.md)尚未结束，保留请求，查 `rotation show` 或请主会话核实。接管后重新分派。 |
| `unbound` | 先向用户建议复用或新建并绑定运维会话。若项目明确跳过运维，用户明确要求本次由主会话代管且没有其他绑定时，才允许主会话执行。不得因目标离线或权限不足自动降级。 |
| `execute` | 当前为绑定的运维会话。按用户授权检查真实现场、制定方案、执行并回报。不得再转派给自己。 |

3. **确认发送权限。** `requires_send_permission` 表示需要核对跨会话发送授权。用户明确授权了本次目标和内容且客户端允许时，直接发送，无需重复询问。仅说“启动”可识别运维意图，不能据此假定有跨会话发送权限。若缺少授权，先弹框列出「交给『运维管理』并授权发送本次启动请求」「只查看当前运行状态」「暂不启动」。无法弹框就用对话。未获授权前不发送、不运行。共享服务器覆盖等操作仍单独确认。
4. **实际交接。** 发送前再查目标 ID。同一请求使用唯一消息 ID，以 `session record` 登记 `pending`。用客户端 `send_message_to_thread` 向核实后的运维会话发送项目根、任务／版本、环境、请求、已知现场、复用约束与需要回报的检查项。不要传凭据、授权口令或原始日志。不得使用临时子 Agent 替代运维会话。

```json
{"id":"start-1001-demo","target":"实际运维会话ID","status":"pending","summary":"任务 1001 自建数据库版，复用已有进程并核实就绪状态"}
```

5. **跟踪并汇报。** 保持 ID、目标和摘要不变，用真实 `receipt` 依次登记 `sent`、`started`、`done`。工具超时、会话离线或中途轮换时先查目标会话和现有请求，再决定是否续办。只收到消息不代表启动成功。主会话等运维返回实际进程、端口、健康检查、访问地址及遗留问题，再向用户汇报。已有启动器在运行时交接给运维继续跟踪，禁止重跑或擅自终止。缺工具或授权时保留待办，明确说明当前状态。

CLI 在已绑定运维时会拒绝其他会话调用 `ops plan`、`ops apply`、`preview watch`、`preview refresh` 和 `preview stop`。禁止绕过检查直接跑脚本、调用 Docker 或借用运维 ID。交接后重新生成运维计划，先前会话和旧版本留下的计划不能直接执行。已有监听在交接期间暂停刷新，验证新绑定后沿用同一进程。若旧版监听无法识别新绑定，先核对 PID 和状态，再由新运维有序接续。

## 先决定本次实际目标

在项目根运行 `status`。区分开发分支、候选组合、当前预览树、服务实际版本和冻结的验收批次。项目重启先核对活动批次、运行配置、主机、端口、容器、卷、数据库、服务实际版本和账号范围，再考虑操作。用已验证的项目脚本、现有 Compose 项目名及资源标识。没有使用 Docker 的项目无需引入 Docker。不得为每个会话或验收批次另起一套服务。运行说明写到 `.dev-mgmt/operations/runbooks/`，用技术记忆记录依据和复核条件。

## 汇集和实时预览

1. 开发会话用 `task snapshot` 输入 `{"id":"1002"}`。快照含现有提交及本轮仍有效的未提交业务修改，含用户手工保存的文件。读取 `.dev-mgmt/tasks/1002/changes.yaml` 检查范围，每个仓库可在 `exclude` 列出精确相对路径。敏感内容和本机专用文件不进入预览。临时索引及 Git 引用不能代替正式提交或可恢复备份。
2. 主会话按需用 `preview select` 输入 `{"tasks":["1002","1003"],"confirm":true}` 设置**完整、有序**启用清单，空数组仅保留基线。查依赖，说明影响，核实其他任务是否携带被移出改动。开发任务默认登记启用，尚未就绪时不影响其他任务。停用的任务不会因重启自动恢复。
3. 运维会话用 `preview refresh` 从每个仓库登记基线重新计算组合，不隐式获取远端。`prepare_only: true` 只生成候选。指定一次性 `tasks` 及 `bases` 可准备维护版，指定 `version` 可恢复已保留的具体预览，临时覆盖均需 confirm。刷新不会修改原分支、开发树或暂存内容。变动写在 `state/preview.yaml`。
4. `frozen` 仅登记待刷新输入。`prepared` 表示服务仍在旧版，后续走部署计划。`fallback` 或 `conflict` 时查 `conflict list`，说明哪些任务沿用旧版、哪些等待处理。不得把回退结果算到新版本。预览工作树若出现人工修改，保留并核对，禁止直接清空。
5. 用户启动持续预览时，由单一运维会话从项目根运行 `preview watch`。默认 600 毫秒防抖，每分钟本地复核，不轮询远端。常驻命令使用客户端允许的后台进程，Windows 用隐藏窗口。先查 `state/watcher.yaml` 和实际 PID，避免重复启动。传 `{"once":true}` 可单次检查。`preview stop` 传监听 ID 请求退出，随后核实进程状态。停止监听不会停止业务服务。

清理旧预览引用时先用 `preview prune` 读取候选。把仍需调研、审查或复现的其他版本显式放在 keep 数组里。程序保护运行、回退、候选、验收、问题及成果所引用的版本。用户确认后传回相同 keep、plan 和 confirm，仅释放核实的插件 Git 引用，历史记录和成果保留。禁止直接运行激进的 Git 垃圾回收。

## 运行方案

以下文件均位于 `.dev-mgmt/`。示例脚本名是需要项目提供的入口。根据现有启动方式核实服务、命令、权限、影响和工作目录，再编写适配脚本。支持本地、专用开发、共享开发和测试环境。生产环境不开放。一个方案可组合多个目标。项目没有服务时，验收可直接检查实际预览工作树。

`services.yaml` 的构建输入由仓库 ID、可选目录列表、影响产物的依赖版本和参数组成。构建依赖变更会传递给使用该产物的下游服务。运行依赖只规定启动顺序。只复用的已有服务声明 reuse，禁止由本插件停止或重建。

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
name: 本地开发
services:
  db:
    host: local
    source: existing
    connection: database
  web:
    host: local
    source: preview
    port: 5173
```

## 项目文件落点

开发、调研、构建和运维共用以下规则。安装依赖、启动服务、生成测试数据和临时下载前先核对目标路径。项目运行产生的本机文件默认留在工作区。用户指定在外部生成的内容按其目标执行，只覆盖该项。Docker 引擎自行管理镜像、容器、缓存和卷，保留其默认位置。新建的宿主机绑定目录仍按项目规则处理。

1. 直接执行命令时，在已初始化的工作区调用 `workspace env`，可输入 `{"profile":"local","service":"orders"}`。缺省使用工作区默认运行方案，省略服务时使用方案级目录。检查退出码和 `ok`，把返回的 `data.env` 作为键值映射合并到本次子进程，保留 PATH 与原有身份。已登记的运维脚本自动取得同样的变量。不要把响应拼成可执行脚本，不改用户或系统环境变量。
2. 业务命令指定任务工作树为工作目录。运维脚本从项目根运行，再按目标选择预览或服务目录。先解析绝对路径，检查链接和实际写入位置。未初始化时不要擅自初始化，可在用户指定的项目目录下建立本次工作用的临时目录。
3. 临时文件使用 `DEV_MGMT_TMP_DIR`，临时下载和解压使用 `DEV_MGMT_DOWNLOAD_DIR`。前者同步设置 `TMPDIR`、`TEMP`、`TMP`。依赖缓存位于 `DEV_MGMT_CACHE_DIR`，按工具隔离。`XDG_CACHE_HOME` 指向工作区的 `.dev-mgmt/cache/xdg/`。不要在磁盘根、用户主目录、系统临时目录和原仓库散放文件。
4. pnpm 先运行 `pnpm store path`，确认实际位置在 `pnpm_config_store_dir` 内。旧版或项目配置优先时，用 `pnpm install --store-dir "<工作区内的绝对路径>"` 等单次参数显式指定。仍不生效就先核对配置。不要用全局 `config set`。工具固定要求的 `node_modules` 等目录保留在任务工作树内。使用 npm、Yarn、pip、uv、Go、NuGet 时核实返回的缓存变量，其他工具按其支持的参数指定项目内目录。
5. 本地服务脚本用 `DEV_MGMT_DATA_DIR` 解析数据库和持久文件，用 `DEV_MGMT_LOG_DIR` 保存日志。示例订单数据库为 `.dev-mgmt/local/data/local/orders/orders.db`。启动前核对现有实例和连接，不覆盖已配置的数据库地址，不因新默认值另建空库或移动旧库。不了解这些变量的程序需要显式传入数据目录、连接串或输出路径。远端服务沿用远端配置。
6. 确认可复用或需交付的成果归入 `artifacts/` 并登记。工作树回收不清理数据库，缓存清理不能连带删除数据或日志。发现旧的外部散落文件先报告路径和用途，未经授权不迁移或删除。完成后告诉用户需保留的输出放在哪里。

## 脚本协议

动作值是参数数组。首项必须是 `operations/scripts/` 内的相对文件名。支持原生可执行文件、sh 执行的 .sh 和 pwsh 执行的 .ps1。其余项为静态非敏感参数。默认工作目录为项目根，环境变量 `DEV_MGMT_ROOT` 指向该根。标准输入为单个 UTF-8 JSON 对象。默认超时 120 秒，服务的 timeout 最长 7200 秒。长期服务须由项目自身的进程管理机制托管，操作脚本在就绪后退出。脚本要保证失败重试可核查、无并发覆盖、无秘密回显。

- 输入包括 action、profile、host、address、service、resource、port、connection、revision、previous、preview、heads、lease。revision 为目标服务输入版本，previous 为变更前实测版本，heads 是仓库 ID 到候选提交的映射。动作调用时按需读取。用户已指定凭据引用的服务收到 credential，构建后收到 output。禁止写入日志或命令行。
- `probe` 只读，标准输出只允许脱敏 JSON。状态可为 absent、healthy、unhealthy。就绪必须包含真实版本和稳定资源 ID，不能用期望值冒充实测值。按实际情况返回 owner、updated、occupied 和无凭据的 url。复用实例时以探测到的真实资源为准。
- `build_and_restart` 先执行 build，用候选 heads 对应的内容构建。可用 `git archive` 在独立构建目录展开已核实版本，不能直接读取开发树、旧运行树或强制推送。脚本仅输出 `{"path":"artifacts/builds/版本/包名","sha256":"完整的十六进制校验值"}`，程序校验后复用。更新方式还可选 restart、hot_reload。不要让构建脚本暗中部署。
- `start` 用于缺失实例，`deploy` 更新已有实例，`reload` 刷新热更新实例，`stop` 只停止登记归属的资源，`rollback` 恢复 previous 指定的版本。退出码 0 只表示脚本执行成功，随后由 probe 核实。脚本须保留可用回退材料，不重置数据库或删除数据卷。
- 共享入口的 acquire/release 按 lease 标识取得及释放更新权。pin/unpin 持有及释放跨机器验收占用。脚本应核实所有者、拒绝其他更新者、允许当前所有者幂等重试，返回 `{"ok":true}`。实际部署脚本也要检查同一占用，拒绝过期租约。没有这样的共用入口时只盘点，向用户说明限制。

```json
{"state":"healthy","revision":"服务实测版本","resource":"已有实例标识","occupied":false,"url":"http://127.0.0.1:5173"}
```

## 核对和执行

1. `ops inspect` 读取配置及脚本哈希。先审查脚本全文及其调用链、运行位置、作用范围和回退能力。确认后 `ops trust` 输入 `{"profile":"local","hash":"返回的配置哈希","automatic":true,"confirm":true}`。脚本或配置变化需复核。automatic 只适用于明确授权的本机或个人专用范围。脚本具有本机用户权限。
2. `ops plan` 输入 `{"profile":"local"}`。主动重启另传 `restart` 服务 ID 数组，停止整套受管服务传 `stop: true`。核对 blocked、任务、当前版本、各服务实测值、依赖、构建和动作。缺项或占用先解决。部署前可以复用匹配服务，不能重复新建。
3. **每次实际覆盖共享环境都要重新弹框**，列出服役主机、当前版本、上次部署人和时间、服务和任务、候选、占用、中断影响、回退范围。未知信息标明未知。选项为确认覆盖、暂缓、取消。测试环境只在用户主动要求时操作。任何部署都不包括推送、不可逆迁移或重置数据。
4. `ops apply` 输入计划 id。仅在已获得授权时传 `confirm: true` 和计划要求的完整 `hosts` 列表。没有需确认主机时只需 id。暂缓和取消传 `decision` 为 defer 或 cancel。计划一次有效，15 分钟过期。条件变化后重新计算并确认。切换后查 `state/operations/endpoints.yaml` 和 `deployments/` 中各服务结果，失败时检查实际回退情况。不得自动重放授权。

进程突然退出后，先用部署 ID 核对服务探测结果、共享占用、预览树和 `deployments/` 记录。`switching` 或 `applying` 表示动作可能已经发生。只凭进程退出不能释放占用或重发命令。`endpoints.yaml` 最后写入，辅助清单可能尚未更新完。核实原租约和真实版本后再重新计划，覆盖共享目标仍需本次授权。

服务检查失败时按依赖的逆序恢复，随后逐个探测。`manual_recovery` 或 `unknown` 表示回退未得到核实。发现实例、负责人或版本被他人改变时，保留现状并报告。首次创建的预览工作树以及回退期间的人工修改都需要核对。

## 连接和凭据

`local/connections.yaml` 只放网络条件、主机、别名、端口、日志和引用。优先使用已获授权的 SSH 配置或环境自己的凭据入口。用户明确要求长期保存时才将 workspace.yaml 的 secrets.enabled 设为 true。文件位于 `local/secrets/<环境>.json`，明文可被有读取权限的程序访问。只用本机安全输入方式通过标准输入提供 ref、value 和 confirm。更新已存在项同时传 replace。禁止用命令行、聊天回显、脚本内容、记忆、产物或日志传递值。服务的 credential 只填精确引用。`secret check` 输入 `{"ref":"dev.databases.postgresql"}`，只返回是否存在。不要跨环境尝试备用凭据。

## 浏览器

先复核实测地址、运行版本和本次任务。使用客户端提供的 Browser Use 和可见的侧栏浏览器。主会话保留用户正在浏览的位置，优先复用已有页。开发会话用自己的标签页按实际版本复现和验收。不能假设标签页之间隔离登录态，也不能用同一 URL 切换后端版本。工具不可用时报告可访问地址、已验证范围及缺口。截图和输出按[验收指引](acceptance.md)保留。
