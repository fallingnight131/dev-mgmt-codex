# 手动会话轮换与记忆交接

只有用户明确要求“会话轮换”“换个新会话继续”等操作时才执行。默认处理当前会话，点名其他会话就只处理指定对象。适用于主工作、运维、开发、调研、独立审查和故障排查。临时子 Agent 不轮换。目标清楚直接准备交接，只有目标不清或缺少必要授权才补问。

咨询、引用、否定、卡顿、反复遗忘、任意对话长度及压缩次数均不触发建议、弹框或追问。对卡顿和遗忘直接排查原因。Codex 自动压缩由客户端管理。轮换保留旧对话及原有项目资源。

交接中的实验可附上[主题和轮次路径](experiments.md)，区分仍在运行的工作树与已留存的结果。接任会话按需查阅，避免把最新目录直接视为已选方案。

v0.12 起不统计用于提醒的轮数、工具、压缩、输出量或含图轮次。旧配置、答复和队列中的提醒均忽略，无需删除旧文件。为兼容旧调用，`rotation check`、`rotation decide`、`rotation defer` 只返回手动模式，不发起轮换。旧事件中的图册候选仍按原有身份去重。交接中的冻结与恢复提示继续生效。

## 整理记忆和现场

- 交接时列出[项目成果](acceptance.md#项目成果落盘)的工作区路径或登记版本，抽查报告、附件及链接。只在会话目录有原件时先核实[补录范围](acceptance.md#旧成果补录)，未保全前用 `archive:false` 保留旧会话。
- 用 [项目图册](figures.md) 查 `figure inbox` 及相关原图。交接列出图册摘要，按需用 `figure find` 核对相关版本。收件副本与哈希一致时可交给接任者分类。只有线索、唯一原件未保全或内容异常时，用 `archive:false` 保留旧会话。

- 先用 `rotation show` 查看自己或主会话可见的交接记录。已有未完成记录优先续办。多会话轮换逐个核对和切换，保留协调者到最后。
- 正常情况下由旧会话[维护记忆](work.md#共享记忆)。分别读取项目、相关任务、仓库和模块的有效、待核实、过期条目。逐条比对最新用户决定、团队规范、代码、验证依据及适用条件。重复主题保留一个权威条目，用 `memory put` 带现有修订号和原因修订，确认被替代的项转入历史。相互矛盾或来源不全的项保持待核实，涉及用户决定要先确认。不得根据代码现状自行推翻用户决定。
- CLI 准备和复核交接时检查文件摘要和引用修订，依赖失效的技术事实标为 `stale`。交接文档列出相关条目的状态、修订和文件位置。已归档、撤销或无关任务的信息不作为当前结论。短期进度、尚未完成的尝试和不确定项写进交接文档，不写成长期规则。
- 交接前核对旧写入者和后台作业已到安全节点。仍有进程在改代码、持有 Git 锁或执行部署时暂缓。正常运行的服务、数据库和预览环境原样保留。新运维先核实 `operations/runtimes/`、运行方案与真实进程或容器。保留已确认选择，发现不符时按[服务运行方式](operations.md#识别与选择服务运行方式)交接。再按实例核实 `status`、`ops recover`、`acceptance next` 和实际资源。占用不会随轮换释放，未执行的计划须重建。只交接凭据所在位置，省略明文、完整聊天记录和命令输出。旧会话未用完的提交、推送、部署、删除、发送和归档权限不随职责转移。

## 正常交接

下列 JSON 只展示字段。替换示例 ID、版本、摘要、路径、标题和回执。`confirm` 只能表示已核实的当前授权。客户端操作与本地登记逐步核对，不能用示例内容代替真实证据。

1. 对照用户指令核实原会话、创建、发送必要交接消息、标题和归档范围，已获明确授权的部分不再确认。由旧会话或主会话调用 `rotation prepare`。`stopped` 表示旧写入者已停笔，`last_turn` 取实际核对的最后一轮。原会话在准备后只读。缺少桌面权限时保留现场。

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
- 交接文档保存在 `.dev-mgmt/handovers/<角色>/` 或 `.dev-mgmt/handovers/tasks/<任务ID>/<角色>/`，每次刷新新建文件。交接进度在 `.dev-mgmt/state/session-rotations/`，当前绑定在 `.dev-mgmt/local/sessions.yaml`。异常时核实备份和实际写入者。

## 确认接管后再归档

接任者按 ID、版号核实原件和源码。已验证的待分类副本可接续处理，保留其原作者和轮次。归档前及回执登记时复查原件缺口，不得用重画结果顶替原图。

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
