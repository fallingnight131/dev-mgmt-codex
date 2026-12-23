# 会话轮换与记忆交接

用户反馈会话卡顿、要求换会话，或正式会话达到提醒阈值时使用。本会话可以发起，主工作会话也可以替项目内其他正式会话协调。轮换保留职责、实际标题、任务、分支、工作树、服务和项目记忆。只创建全新会话，不分叉、不清除聊天历史、不代替任务完结。临时子 Agent 随工作结束，按需重新调用。

## 判断是否建议轮换

| 职责 | 默认策略 | 第一阶段 | 第二阶段 | 交接重点 |
| --- | --- | --- | --- | --- |
| 主工作 primary | proactive | 100 轮 | 200 轮 | 计划、需求、任务分配、决策、待办、其他会话关系 |
| 运维 operations | proactive | 100 轮 | 200 轮 | 各实例的来源与版本、逐服务运行方式、方案、进程、订阅、端口、数据和登录占用、队列、未完成部署及回退位置、凭据索引 |
| 开发 development | adaptive | 150 轮 | 300 轮 | 任务、分支、暂存区、本地修改、预览、验证结果、待修复问题 |
| 调研 research | adaptive | 150 轮 | 300 轮 | 最新调研文档、采纳或否决的原因、待讨论问题和实验工作树 |
| 独立审查 review | manual | 手动 | 手动 | 审查版本、问题、修复进度、待复审项 |
| 独立排查 troubleshooting | manual | 手动 | 手动 | 现象、复现、脱敏证据、已排除原因和待验证假设 |

除完成轮数外，主工作、运维、开发和调研还共用以下四项指标。任一项达到阈值就进入对应阶段，无需等待其他指标或里程碑。已达第二阶段时只问第二阶段。每阶段的所有指标共用一个决定。

| 指标 | 第一阶段 | 第二阶段 | 统计口径 |
| --- | ---: | ---: | --- |
| `compactions` | 10 | 20 | `PostCompact` 只处理 `trigger: auto`，同一轮自动记一次，已核实的多次自动压缩可按轮补足。排除手动压缩和来源不明的压缩 |
| `tools` | 2,000 | 4,000 | Agent 按权限补录的独立工具调用。开始、进度、结果和同一事件的重放只算一次，不注册逐次工具钩子 |
| `output_chars` | 200,000 | 400,000 | `Stop` 收到的最终答复的 Unicode 码点数。排除推理、工具输出、日志和普通进度提示 |
| `image_turns` | 30 | 60 | 最终答复中出现 Markdown 图片、Mermaid、SVG 或其他已核实图片的轮数。同轮多张只算一轮。原始 `images` 总数和图册收件单独保留 |

Codex 自行管理上下文压缩。插件在 `.dev-mgmt/workspace.yaml` 读取以下默认设置。

```yaml
session_rotation:
  enabled: true
  require_confirmation: true
  archive_after_handoff: true
  metrics:
    compactions: {evaluate: 10, recommend: 20}
    tools: {evaluate: 2000, recommend: 4000}
    output_chars: {evaluate: 200000, recommend: 400000}
    image_turns: {evaluate: 30, recommend: 60}
  primary: {mode: proactive, evaluate_after_turns: 100, recommend_after_turns: 200}
  operations: {mode: proactive, evaluate_after_turns: 100, recommend_after_turns: 200}
  development: {mode: adaptive, evaluate_after_turns: 150, recommend_after_turns: 300}
  research: {mode: adaptive, evaluate_after_turns: 150, recommend_after_turns: 300}
  review: {mode: manual}
  troubleshooting: {mode: manual}
```

- `evaluate` 和 `recommend` 分别对应第一和第二阶段，第二阶段阈值不得低于第一阶段。两者均为 0 可停用该项，已有统计保留。`proactive` 和 `adaptive` 均遵循两阶段规则，默认完成轮数不同。`manual` 只响应手动请求。`enabled: false` 关闭主动提醒和自动计数，图册仍按 `figures.capture_inline` 独立工作。
- 已有项目无需重新初始化，读取时补齐缺省值。保留旧版 `metrics.images` 的配置按旧模板识别，仍是旧默认值的完整数值对升级为新默认值，其他自定义数值对保留并按新口径解释。旧图片门槛现在按含图轮数计算。若有意保留旧版数值，可把 `images` 改为 `image_turns` 并显式填写。新旧键不要并存。升级不会改写配置。旧记录按已保存的逐轮明细还原含图轮数，不从图片总数推算。
- `require_confirmation` 必须开启。`archive_after_handoff: false` 要求保留原会话。即使为 true，归档仍需获得本次授权。

### 增量统计与提醒

1. 已接管项目的正式会话按实际 ID 独立维护。用 `status brief` 的 `rotation` 查看当前会话的 `stage`、`completed_stage` 和 `check_required`。主会话可用 `status.rotation` 查看项目全貌。统计和状态查询都不会代替弹框或回答。检查自己时省略 `session`，主会话协调其他已绑定会话时传目标 `session`，执行身份始终使用自己的真实 ID。
2. 一轮指一次用户交互和最终答复。已信任的 `Stop` 和 `PostCompact` 按表记录。`UserPromptSubmit` 在下轮提醒 Agent 检查，不直接弹窗。钩子不读取对话文件，不保存提示词或整段答复，不发送消息，也不执行交接。图册开启时另行提取收件。锁竞争时只暂存统计与允许的图片到 `.dev-mgmt/local/hook-events/`，后续钩子限量重试，`status brief`、`status`、`rotation check`、`rotation decide`、图册和交接关键步骤补录。遇到 `HOOK_PENDING` 或 `event_error`，保留文件并核对磁盘、权限和绑定。
3. 开发交付、验收或部署结束、形成调研结论、工具调用密集时按需增量核实。钩子未信任或事件缺失时，用安装副本的 `doctor hooks` 排查，在授权范围内用 `read_thread` 的元数据和必要分页补录。排除未完成、中断和子 Agent 轮次。避免扫描聊天文件。若禁用自动提醒，勿主动补录。
4. 用 `rotation check` 从旧到新补录，每批最多 128 轮。`after` 必须等于最新 `usage.last_turn`，首次为空。补早期页或补全末轮时传 `backfill: true` 保留游标。游标变化后重读。每轮各项取已核实的累计最大值，不能只交增量或把整段历史总数填到一轮。工具可传该轮完整的 `tool_call_ids`，程序去重后只保留数量，也可直接传已去重的 `tools` 总数。两者选一。只在完整核实历史后传 `complete: true`。`estimated: true` 表示轮次不完整，其他指标也可能缺失，不能把未观测值说成实测的零。

```json
{"after":"turn-23","turns":[{"id":"turn-24","tool_call_ids":["call-a","call-a","call-b"],"output_chars":8300,"images":5,"compactions":1}]}
```

上例共计两次工具调用和一轮含图答复。轮换准备还要查看 `audit` 的一级目录检查结果，见[巡检](execution.md)。遇到 `RUN_ACTIVE`，等待前台命令结束，再核对实际日志。

### 弹框和答复

1. **先确认意图。** 用户直接要求轮换时传 `manual: true`，始终可以手动检查，不受阶段、静默或禁用配置限制。核对实际对象、授权和安全状态后走交接流程。用户本轮主动反馈当前会话卡顿、历史太长或反复遗忘时，分别用 `signals` 中的 `latency`、`large_history`、`quality`。必须先核实语义，排除举例、引用、否定、业务页面慢和第三方会话。不要根据关键词直接登记或复用上轮反馈。
2. **在安全节点检查。** 正在写代码、执行 Git、构建、部署、回滚、验收、冲突恢复或深入讨论时，传 `busy` 说明原因。CLI 核实已登记的占用，Agent 补查外部进程与实际情况。`blocked_by` 非空时不弹框，待安全后复查。只有准备实际询问时，在 `rotation check` 传当前用户轮次的 `prompt_turn`，取 Hook 提示或桌面当前轮次 ID。不能使用上一条已完成轮次、时间戳或临时编造的 ID。没有可靠 ID 时不登记，下一轮核实。
3. **只在 `claimed: true` 时询问一次。** 普通查询的 `prompt: true` 只说明具备条件。传 `prompt_turn` 后，程序在工作区锁内记录本轮弹框，重复请求返回 `already_prompted`。使用弹框工具说明已完成轮数、`triggers` 的实测值与门槛、估算范围、项目记忆和工作树如何保留。缺少弹框工具时用同样的文字选项明确询问。选择顺序如下。

| 返回阶段 | 第一个选项 | 第二个选项 |
| --- | --- | --- |
| `stage: 1`，建议轮换 | 立即轮换 | 继续使用，达到第二阶段时再提醒 |
| `stage: 2`，强烈建议轮换 | 立即轮换 | 继续使用，本会话不再主动提醒 |
| `stage: 0`，仅回应本次明确反馈 | 立即轮换 | 继续使用，保留原提醒设置 |

4. **只登记明确答复。** 使用 `rotation decide`，提交同一个目标会话、`prompt_turn`、原弹框的 `stage` 和 `usage.revision`，以及 `choice: "continue"` 或 `"rotate"`、`confirm: true`。旧弹框的迟到答复、重复答复或跨会话代答会被拒绝。出现 `STALE_REVISION` 时核对当前记录，不代用户改答。选择轮换后按下文办理，登记选择本身不创建或归档会话，不改变写入者。
5. **漏答留待下一轮。** 用户关闭、跳过、超时、没有明确作答，或 Agent 未展示弹框时，不能调用 `rotation decide` 或 `rotation defer`。下一用户轮次用新 ID 重试，期间达到第二阶段就直接问第二阶段。第一阶段已明确选择后，其他指标再到第一阶段均不提醒。第二阶段已选择后，后续轮数再高也不主动提醒。此时仍可在用户明确反馈时建议一次，反馈本身不重开任何阶段，也不在下一轮追问。

例如，发起第一阶段弹框时使用 `rotation check`。

```json
{"prompt_turn":"turn-69"}
```

若返回 `claimed: true`、`stage: 1`、`usage.revision: 72`，且用户明确选择继续使用，再调用 `rotation decide`。

```json
{"prompt_turn":"turn-69","revision":72,"stage":1,"choice":"continue","confirm":true}
```

`.dev-mgmt/state/session-rotations/activity.yaml` 按会话 ID 记录统计和 `rotation_reminder`，包括已决定阶段、待提醒阶段、上次选择、时间、当时轮数和触发依据。重启、压缩和升级保留记录，接管者按新 ID 从零开始，交接进度单独写入 `index.yaml`。仅为兼容旧版保留 `rotation defer` 的 `stage`、`later`、`mute`。已明确推迟的约定仍生效。只有用户主动要求恢复提醒时，才用 `rotation defer` 传当前 `revision`、`choice: "reset"` 和 `confirm: true`。新弹框不用里程碑或固定轮数作为重试条件。

## 整理记忆和现场

- 按[项目图册](figures.md)核实 `figure inbox`、`figure maintain` 和本会话展示的原图。保留涉及决策、任务和仍在讨论的版本号、用途和依据。交接文档自动列出图册摘要，长清单继续用 `figure find` 核实。准备交接和接管时比对图片与依据，文件变化需重新核实。未处理收件或相关原件异常时可用 `archive: false` 先交接并保留原会话。

- 先用 `rotation show` 查看自己或主会话可见的交接记录。已有未完成记录优先续办。多会话轮换逐个核对和切换，保留协调者到最后。
- 正常情况下由旧会话[维护记忆](work.md#共享记忆)。分别读取项目、相关任务、仓库和模块的有效、待核实、过期条目。逐条比对最新用户决定、团队规范、代码、验证依据及适用条件。重复主题保留一个权威条目，用 `memory put` 带现有修订号和原因修订，确认被替代的项转入历史。相互矛盾或来源不全的项保持待核实，涉及用户决定要先确认。不得根据代码现状自行推翻用户决定。
- CLI 准备和复核交接时检查文件摘要和引用修订，依赖失效的技术事实标为 `stale`。交接文档列出相关条目的状态、修订和文件位置。已归档、撤销或无关任务的信息不作为当前结论。短期进度、尚未完成的尝试和不确定项写进交接文档，不写成长期规则。
- 交接前核对旧写入者和后台作业已到安全节点。仍有进程在改代码、持有 Git 锁或执行部署时暂缓。正常运行的服务、数据库和预览环境原样保留。新运维先核实 `operations/runtimes/`、运行方案与真实进程或容器。保留已确认选择，发现不符时按[服务运行方式](operations.md#识别与选择服务运行方式)交接。再按实例核实 `status`、`ops recover`、`acceptance next` 和实际资源。占用不会随轮换释放，未执行的计划须重建。只交接凭据所在位置，省略明文、完整聊天记录和命令输出。旧会话未用完的提交、推送、部署、删除、发送和归档权限不随职责转移。

## 正常交接

下列 JSON 只展示字段。替换示例 ID、版本、摘要、路径、标题和回执。`confirm` 只能表示已核实的当前授权。客户端操作与本地登记逐步核对，不能用示例内容代替真实证据。

1. 一次说明并确认目标职责、原会话、创建全新会话、必要的交接消息、标题和归档范围。客户端缺少工具或权限时保留现场。由原会话或主会话调用 `rotation prepare`。`stopped` 表示旧写入者已停笔。`last_turn` 取实际最后核对的原会话轮次。旧会话在准备后只读。

```json
{"from":"old-dev","mode":"normal","title":"产品选型","stopped":true,"last_turn":"turn-218","evidence":"已核对任务、工作树和原写入者停止","archive":true,"confirm":true,"note":{"progress":"任务 1001 列表已完成，排序尚有未提交修改","decisions":"推荐结果允许手动排序","open":"排序接口待联调","next":"核对排序接口和复验样本","memory_review":"已复核选型规则与 API 依据，旧试验结论已失效","references":["docs/research/选型/调研.md"]}}
```

2. 同一 Codex 项目内经授权用 `create_thread` 的本地环境创建空白会话，沿用职责、实际标题和可用的模型设置。开场仅给交接 ID、工作区路径、核实步骤和只读约束。禁止分叉、复制长历史、创建托管工作树或重启服务。新会话在 `assign` 前不得自行接管。创建回执丢失时先查已创建的会话，防止重复创建。用 `rotation assign` 登记真实新 ID 和创建依据。

```json
{"id":"rotation-id","revision":1,"next":"new-dev","receipt":"已回读同项目的新会话和标题","confirm":true}
```

3. 由**新会话**以自己的真实 ID 运行 `rotation show`，传 `{"id":"rotation-id"}`。依序读取项目配置和规范、返回的 `document`、当前职责的有效记忆文件，核对真实 Git、任务、分支、暂存区、未提交文件、服务与资源状态。补读原会话最近有效轮次，有疑问才追溯更早历史。仅将历史当作证据。对每棵应接管的现有任务或实验工作树，在新会话用 `attach_worktree` 挂接并确认 `managed: false`。已临时释放的工作树保持原状态。没有工作树时传空数组。用桌面工具核实标题，需要且获授权时改名并回读。
4. 再查原会话最后轮次、旧写入者和交接内容。若发现新增消息、代码变化或记忆差异，保持两端只读，用同一 `id` 与当前 `revision` 重做 `rotation prepare`，补齐内容并复核新文档，不重复创建新会话。`STALE_HANDOVER` 同样处理。无法解决的分歧交用户决定。核实后由新会话提交 `rotation accept`，取最新的 `note_hash`，`trees` 逐一填真实绝对路径和挂接结果。

```json
{"id":"rotation-id","revision":2,"last_turn":"turn-218","title":"产品选型","note_hash":"填写刚复核的摘要","stopped":true,"evidence":"已回读标题、末轮、原树和本地修改","trees":[{"path":"/project/worktrees/tasks/1001/web","managed":false}],"confirm":true}
```

5. CLI 先持久化 `switching`，只移交原负责人的仓库与实验，最后切换会话绑定。用 `status` 和 `task show` 复核新写入者、预览、资源和旧会话退出。用新会话的 `memory read` 完整获取当前范围，应用变更后以返回的游标执行 `memory ack`。不要复制原会话游标。运维重新核查监听和计划，主会话重新核实未结交接，不复用初始化阶段的历史归档授权。

## 异常和中断恢复

- 旧会话卡死时，主会话先核实无残留写入。按 `mode: "recovery"` 准备恢复，明确 `note.gaps` 中的缺失项。指派后由新会话分批提取原会话的必要历史，结合任务、工作树、测试、调研、部署和现有记忆重建进度。以同一交接 ID 刷新文档，保留尚未核实的分歧。接管后再将已确认的长期结论写入 [共享记忆](work.md#共享记忆)。
- 原主会话也不可用时，用户明确授权的同项目新空白会话可用自己的真实 ID 指定 `from` 为原主会话并以 `recovery` 准备，自动进入 `assigned`。若原主会话在准备后、指派前中断，从 `status.rotation.recoverable_primary` 取原 `id` 和 `revision`，明确授权后用 `rotation prepare` 的恢复模式续办同一记录。已指派的接管者不得被另一会话覆盖。历史不可读时 `last_turn` 留空、`archive: false`，保留原会话。无法确认旧写入者停止则不切换。
- `prepared` 或 `assigned` 期间原会话或主会话可用 `rotation cancel` 解除冻结，保留交接文档。已新建的空白会话不自动删除。`switching` 中断时先读 `rotation show`，复核现场，由接管者或主会话运行 `rotation recover` 向前完成已核验的切换。两条命令均传当前 `{"id":"rotation-id","revision":3,"confirm":true}`。不得借用旧 ID、手改绑定或再次创建接管者。只剩归档失败时，仅续办归档。
- 交接文档按序保存在 `.dev-mgmt/handovers/<角色>/` 或 `.dev-mgmt/handovers/tasks/<任务ID>/<角色>/`，每次刷新新建文件。轮次和交接进度在 `.dev-mgmt/state/session-rotations/`，当前绑定在 `.dev-mgmt/local/sessions.yaml`。状态损坏时保留现场，核对备份和实际写入者，禁止凭空补写成功回执。

## 确认接管后再归档

新会话按交接文档中的图片 ID 和版号核实原件、源码和待确认草稿。按授权补录失联会话可取得的图片。归档计划和归档回执还会复核图片缺口。若只有线索或仍有收件，保留旧会话，不能用新图顶替旧图。

`retained` 表示保留原会话。仅在 `accepted` 后，且本次已获授权，由新会话或主会话处理 `rotation archive`。

1. 核实项目、旧 ID、最后轮次、资源、子会话和未交付成果。若有新消息，先补提取并复核，用 `action: "supplement"` 传新 `last_turn` 和 `evidence`。决定保留时用 `action: "keep"`，不得删除原会话。
2. 确认安全后执行 `action: "plan"`。核实返回 `archive_ready`，再按权限用桌面 `set_thread_archived` 指定唯一原会话和 `archived: true`。不能归档接管者、其他任务或仍持有写入权的会话。

```json
{"id":"rotation-id","revision":4,"session":"old-dev","last_turn":"turn-218","action":"plan","safe_to_archive":true,"evidence":"已核对项目、子会话和未交付内容","confirm":true}
```

3. 从桌面归档列表逐一回读。用最新修订号登记 `action: "record"` 和真实回执。归档请求超时先查实际结果，已归档只补登记。只有 `archived` 才能汇报归档完成。

```json
{"id":"rotation-id","revision":5,"session":"old-dev","last_turn":"turn-218","action":"record","safe_to_archive":true,"archived":true,"receipt":"已在本项目归档列表核实旧会话","confirm":true}
```
