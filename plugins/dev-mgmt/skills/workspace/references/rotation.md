# 会话轮换与记忆交接

用户反馈会话卡顿、要求换会话，或正式会话达到评估条件时使用。本会话可以发起，主工作会话也可以替项目内其他正式会话协调。轮换保留职责、实际标题、任务、分支、工作树、服务和项目记忆。只创建全新会话，不分叉、不清除聊天历史、不代替任务完结。临时子 Agent 随工作结束，按需重新调用。

## 判断是否建议轮换

| 职责 | 默认策略 | 开始评估 | 强烈建议 | 交接重点 |
| --- | --- | --- | --- | --- |
| 主工作 primary | proactive | 100 轮 | 200 轮 | 计划、需求、任务分配、决策、待办、其他会话关系 |
| 运维 operations | proactive | 100 轮 | 200 轮 | 各实例的来源与版本、方案、进程、订阅、端口、数据和登录占用、队列、未完成部署及回退位置、凭据索引 |
| 开发 development | adaptive | 150 轮 | 300 轮 | 任务、分支、暂存区、本地修改、预览、验证结果、待修复问题 |
| 调研 research | adaptive | 150 轮 | 300 轮 | 最新调研文档、采纳或否决的原因、待讨论问题和实验工作树 |
| 独立审查 review | manual | 手动 | 手动 | 审查版本、问题、修复进度、待复审项 |
| 独立排查 troubleshooting | manual | 手动 | 手动 | 现象、复现、脱敏证据、已排除原因和待验证假设 |

除各角色的完成轮数外，主动型和按需型会话共用四项累计指标。Codex 自行决定何时压缩上下文。插件观察已发生的自动压缩，不要求 Codex 压缩或清空历史。

| 指标 | 评估线 | 强烈建议线 | 可核实的来源 |
| --- | ---: | ---: | --- |
| `compactions` | 3 | 6 | `PostCompact` 的自动压缩事件，每轮最多自动记一次。可按已核实的多次自动压缩补足，排除手动压缩 |
| `tools` | 500 | 1,000 | Agent 核实的工具调用次数。按轮补录，不额外注册逐次工具钩子 |
| `output_chars` | 100,000 | 200,000 | `Stop` 收到的最后答复的 Unicode 字符数。可补足同轮其他可核实的输出，不把字节数或 Token 数当字符数 |
| `images` | 40 | 80 | 最后答复中的 Markdown 图片、Mermaid 和 SVG 图形代码块出现次数。按权限补足其他已核实的图像，图册中的去重数量另算 |

这些是可调的试用阈值。旧项目无需重新初始化。可在 `.dev-mgmt/workspace.yaml` 中覆盖部分字段，以下为完整默认值。

```yaml
session_rotation:
  enabled: true
  require_confirmation: true
  archive_after_handoff: true
  reminder_cooldown_turns: 50
  metrics:
    compactions: {evaluate: 3, recommend: 6}
    tools: {evaluate: 500, recommend: 1000}
    output_chars: {evaluate: 100000, recommend: 200000}
    images: {evaluate: 40, recommend: 80}
  primary: {mode: proactive, evaluate_after_turns: 100, recommend_after_turns: 200}
  operations: {mode: proactive, evaluate_after_turns: 100, recommend_after_turns: 200}
  development: {mode: adaptive, evaluate_after_turns: 150, recommend_after_turns: 300}
  research: {mode: adaptive, evaluate_after_turns: 150, recommend_after_turns: 300}
  review: {mode: manual}
  troubleshooting: {mode: manual}
```

`metrics` 中每项的 `evaluate` 应为正数，`recommend` 不低于它。两项均设为 0 可让该指标不参与判断，已有计数保留。未设置的字段各自继承默认值。手动型不参与主动提醒。`enabled: false` 关闭轮换主动提示和钩子的自动计数，仍可手动请求。图册收件由 `figures.capture_inline` 单独控制。轮换始终需要确认。`archive_after_handoff: false` 强制保留原会话，设为 true 也只有在用户批准本次归档后才能归档。

### 增量统计与提醒

会话事件与工作区写入冲突时，插件将统计与获准收录的图片暂存到 `.dev-mgmt/local/hook-events/`。下一次钩子限量重试，`status brief`、`status`、`rotation check`、图册收件及交接关键步骤会补录。重复送达按会话与轮次去重，图片使用收件编号与原件摘要。发现 `HOOK_PENDING` 或 `event_error` 时检查可用空间、路径、会话绑定和记录完整性，保留未核实文件，不能据此判定交接完成。钩子未获信任、磁盘不可写、进程被强制终止时仍需核对缺失轮次。

轮换准备查看 `audit` 的一级目录检查结果，见[巡检](execution.md)。有 `RUN_ACTIVE` 时先等前台命令结束，再用实际日志核查。

1. 看到提醒、反馈卡顿或阶段结束时按需查 `status brief` 的 `rotation`。`check_required` 仅提示评估，不代表可以轮换。主会话汇总全项目时查看 `status.rotation`。通过 `metrics` 和各会话的 `policy` 核实生效的阈值，`enabled: false` 时不主动发起评估或补录。开发阶段交付、运维部署或验收批次结束、调研得出阶段结论时复查。使用当前会话真实 ID 运行 `rotation check`，默认检查自身。主会话可另传 `session` 指定已绑定的目标。`manual: true` 用于明确的轮换请求。
2. 一次用户交互和完成回复算一轮。已信任的 `Stop` 和 `PostCompact` 在已接管项目的绑定会话中按上表记数。`UserPromptSubmit` 在下一轮提示 Agent 核对。钩子不读取对话文件，不保留提示词或整段答复，不发送消息、不执行服务操作、不批准轮换。图册收件开启时，`Stop` 会另行尝试暂存符合条件的图片和绘图代码。自动记录缺失时可用安装副本的 `doctor hooks` 排查，未信任不阻止手动核查。
3. 阶段结束或遇到工具调用密集的短会话时，即使未达轮数门槛，也按权限核实最近已完成的轮次。无钩子、旧历史或漏记时同样处理。优先用 `read_thread` 的元数据和必要分页。排除进行中、中断、子 Agent 的轮次。同轮工具调用计入 `tools`，不增加轮数。不要为估算而读取整个聊天文件。将新轮次按时间从早到晚分批送入 `rotation check`，每批最多 128 条。`after` 必须等于最新 `usage.last_turn`，首次为空。补足已记录的末轮或旧页时附 `backfill: true` 保持当前游标。相同轮次 ID 只计一轮，明细逐项取该轮可核实的累计最大值，不能只交增量或把整段历史总数填到某一轮。只有完整核实历史后才传 `complete: true`。发生游标冲突时重读，不覆盖并发写入。

```json
{"session":"ops-session","after":"turn-23","turns":[{"id":"turn-24","tools":7,"output_chars":8300,"images":1,"compactions":1}],"milestone":"deployment-24"}
```

4. `estimated: true` 表示轮数不完整。即便轮数完整，其他指标也可能只观测到部分，缺失数据不当作实测的零。不能仅按天数判断。确认用户在反馈本会话的加载慢、历史过大、反复遗忘或混淆决策时，分别传 `signals` 中的 `latency`、`large_history`、`quality`。排除引用示例、业务页面慢等无关情况。现场正写代码、执行 Git、构建、部署、回滚、验收、冲突恢复或深入讨论时，传 `busy` 说明原因。CLI 会检查登记的占用，外部进程和对话状态由 Agent 补查。待安全节点重查，重新传入仍然适用的反馈。
5. `none` 继续工作。任一指标含轮数到达评估线，进入 `evaluate`，通常不打断。两项到评估线、主动型在阶段节点到一项评估线、或用户反馈属实，即为 `recommend`。任一项到达强烈建议线即为 `strong`。例如仅 12 轮但已核实 3 次自动压缩和 500 次工具调用，会得到 `reason: "multiple_metrics"`。已推迟、静默或设为手动时遵循用户选择。`recommend` 或 `strong` 且 `prompt: true` 才提示用户，`blocked_by` 非空先处理占用。
6. 按 `reason` 和 `triggers` 的 `metric`、`value`、`evaluate`、`recommend` 说明触发原因、实测值和门槛。弹框给出已知轮数、估算说明、继承资源和实际操作范围。依次列「立即轮换，接管成功后按授权归档旧会话」「下一阶段结束后再提醒」「再使用配置的轮数后提醒」「本会话不再主动提醒」。允许保留旧会话。若已明确批准全部相关操作，直接落实该范围。未答复、取消或超时不等于同意。
7. 推迟时用 `rotation defer`，`revision` 来自 `usage.revision`。`stage` 等下一个不同的 `milestone`，`later` 默认 50 轮，`mute` 仅对该会话静默，`reset` 清除静默与推迟。手动请求始终可以重新检查。

```json
{"session":"ops-session","revision":2,"choice":"later","confirm":true}
```

## 整理记忆和现场

- 按[项目图册](figures.md)核实 `figure inbox`、`figure maintain` 和本会话展示的原图。保留涉及决策、任务和仍在讨论的版本号、用途和依据。交接文档自动列出图册摘要，长清单继续用 `figure find` 核实。准备交接和接管时比对图片与依据，文件变化需重新核实。未处理收件或相关原件异常时可用 `archive: false` 先交接并保留原会话。

- 先用 `rotation show` 查看自己或主会话可见的交接记录。已有未完成记录优先续办。多会话轮换逐个核对和切换，保留协调者到最后。
- 正常情况下由旧会话[维护记忆](work.md#共享记忆)。分别读取项目、相关任务、仓库和模块的有效、待核实、过期条目。逐条比对最新用户决定、团队规范、代码、验证依据及适用条件。重复主题保留一个权威条目，用 `memory put` 带现有修订号和原因修订，确认被替代的项转入历史。相互矛盾或来源不全的项保持待核实，涉及用户决定要先确认。不得根据代码现状自行推翻用户决定。
- CLI 准备和复核交接时检查文件摘要和引用修订，依赖失效的技术事实标为 `stale`。交接文档列出相关条目的状态、修订和文件位置。已归档、撤销或无关任务的信息不作为当前结论。短期进度、尚未完成的尝试和不确定项写进交接文档，不写成长期规则。
- 交接前核对旧写入者和后台作业已到安全节点。仍有进程在改代码、持有 Git 锁或执行部署时暂缓。正常运行的服务、数据库和预览环境原样保留。新运维按实例核实 `status`、`ops recover`、`acceptance next` 和实际资源。占用不会随轮换释放，未执行的计划须重建。只交接凭据所在位置，省略明文、完整聊天记录和命令输出。旧会话未用完的提交、推送、部署、删除、发送和归档权限不随职责转移。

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
