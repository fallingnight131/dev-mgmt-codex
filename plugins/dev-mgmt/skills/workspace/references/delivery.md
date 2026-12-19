# Git 同步、提交、推送与完结

先核对用户这次要求的动作、任务、仓库和分支。用户在主会话下指令时，由主会话协调，已绑定的各开发会话在各自工作树写入。用户只要求一个动作时不得连带执行其他动作。涉及多个仓库要分别保留成功、阻塞和重试范围。下面所有确认都以已获得对应用户授权为前提。

## 同步

- 只询问现状时查本地记录。只有用户要求获取或同步时才 `git fetch`。按仓库和真实基线去重。输入 `{"repo":"web","base":"origin/main","confirm":true}`。省略 base 时取仓库登记值。只要求获取时止于此步。远端历史改写、绑定变化、缺少基线或认证失败时保留原引用并解释原因。
- 用户说更新远端时，核对工作树无并发写入，检查 Git 操作、未跟踪和忽略文件冲突。开发会话向 `git sync` 传本轮取得的完整对象 ID。无需独立提交时优先快进。私有分支默认 rebase，按仓库的 `overrides.git.sync_strategy` 可设 merge。共享分支传 shared，已推送或评审中的分支不自动改写历史。未经用户允许不执行强推、连续变基或丢弃修改。
- 发生冲突后查 `task recovery` 输入任务 ID，按实际 Git 状态与已记录的原提交和 stash 对象处理。保留原引用，不能盲目 pop 或 drop。解决基线冲突并核实分支、内容和暂存边界后，确有待恢复的对象才执行 `task recover`，传 id、repo、完整 object 和 confirm。已经手工恢复并逐项核实后可额外传 verified 说明依据。接管中断且目标树尚未生成时先核查原工作树和对象归属，不能在不相关的检出中恢复。
- 恢复状态为 `saving` 时，程序用原提交和本次操作的唯一标记查找保护对象。不要按 stash 序号选择。记录无匹配对象时，只有原提交、工作区改动和暂存边界都保持原样且已人工核实时，才能省略 object 并传 verified 和确认。多个候选或归属不明时保留现场。
- 逐仓库报告拉取、同步、本地修改恢复结果。仅对已选来源按[运行要求](operations.md)申请更新，受影响的实例或资源正在验收时排队。

```json
{"id":"1002","repo":"web","base_id":"本轮取得的完整提交ID","confirm":true}
```

## 创建正式提交

1. 用户明确要求提交后，检查所有暂存、未暂存、新增、删除和手工修改。按指定范围保留无关工作和暂存状态。清理本轮确认无用的调试代码、临时脚本、一次性测试，保留回归用例。归属不清或可能丢失成果时先保留并集中核对。
2. 核验项目默认身份、仓库覆盖和本次临时身份。先核对项目裁决和仓库 `overrides.commit`。采用 `custom` 时按用户已确认的规范组织并人工核验标题，缺省 `conventional` 标题用 `type(scope): 描述`，英文类型和作用域后接半角冒号和一个空格。`commit.language: user` 默认让描述与正文使用用户本次交流的语言，勿跟随工单、代码或操作系统的语言。示例为 `feat(agent): 展示智能体工作流程并按权限区分概况和业务记录`。用户说英语时可写 `feat(agent): Show the workflow and separate views by permission`。按本次明确指定、仓库 `overrides.commit.language`、项目 `commit.language` 的顺序核对。一次性指定语言时传 `language`（如 `en-US`），不改持久配置。按逻辑完整性拆分，逐仓库运行格式检查、编译、测试或其他适用验证。
3. 用 `git commit` 预检。选定完整文件传 files，仅提交真实暂存区时用 `staged: true` 代替 files。部分暂存文件先保留边界，必要时按用户范围单独处理。单次身份覆盖用 `identity` 指定身份库 ID。核对返回的计划、作者、内容、分支、范围和测试说明，在**同一请求**补上 plan 和 confirm 执行。计划发生变化则重读差异，不能直接重放。逐项核对作者、提交者、实际提交 ID 和剩余改动。

```json
{"id":"1002","repo":"web","files":["src/export.ts","test/export.test.ts"],"title":"feat(export): 支持评分表跨页重复表头","body":"按分页边界重新输出列标题，并覆盖末行换页场景。","verification":"导出模块的回归测试通过"}
```

## 推送、PR 和 MR

- 查 `task show` 和仓库清单中的交付目标。核实推送账号、实际仓库地址、源分支和目标分支。仅在用户指示修正并且尚无推送记录时用 `git bind` 更新任务绑定，传任务 id、repo、最新 revision、完整 delivery 和 confirm。
- 明确要求推送时，调用 `git push` 预检，输入 `{"id":"1002","repo":"web","account":"已核实账号"}`。核对正式提交范围、源分支实际提交及目的地，再原样附 plan 和 confirm。程序只推到指定开发分支，随后复查远端对象。远端有未识别更新时停止。不要推送个人主干或临时快照。
- 创建、修改、合并 PR/MR 需各自明确指令。GitHub 优先用当前已授权的 GitHub 连接器，必要时用 gh。企业 GitLab 用已登录到对应主机的 glab 或经授权的 API。查目标账号、命名空间和项目，不把企业请求发到公共主机。不在命令行传秘密。
- 先按源项目、源分支、目标项目、目标分支查开放请求。匹配时复用，目标不一致先核对。标题与正文以实际差异、回归测试、依赖和交付顺序为准。超时或回执丢失先查询是否成功，不能重复创建。合并前复查最新提交、审批、状态检查、依赖和验收范围。联合预览不能证明各分支可单独交付。
- 从平台读取真实回执后用 `git review` 登记。此命令仅保存观察到的结果。状态可为 draft、open、closed、merged，merged 另传实际 merge_commit。未能取得平台回执时报告缺项。合入不触发任务完结。

```json
{"id":"1002","repo":"web","platform":"github","source_branch":"feat/bid-export","target_branch":"develop","head":"已推送的完整提交ID","url":"https://example.invalid/project/pull/1","state":"open","evidence":"按平台返回的源与目标、最新提交核对"}
```

## 可选的托管平台 CLI

已有平台连接器可用时优先用连接器。若缺少相应操作且用户已经登录 gh 或 glab，可用插件调用该客户端。限定 HTTPS 或 SSH 远端、明确的主机和项目、同项目的源与目标分支。跨 fork 或自定义 URL 前缀须通过已有平台客户端另行核对。不要从聊天或工作区向命令行拼接访问令牌。

- `forge review` 支持 read、create、update、merge。id 为任务 ID，repo 为仓库 ID。先核对账号、目标和提交，合并必须传 number 及审批、测试和依赖复核结果。不自动移除源分支。
- `forge issue` 支持 read、create、update、close。id 为本地问题 ID。未另传正文时读取本地 draft.md。新建前先按项目与现有编号排重，明确分辨工单和 PR。Work Item 有专用字段时通过平台原生接口处理。
- 写操作先不带 confirm，核对返回的 plan 和完整范围。仅在已有本次授权时原样附 plan 及 confirm。查到已有评审或工单时返回平台记录。回执丢失要用 read 和实际 number 核实，禁止直接重复提交。

```json
{"id":"1002","repo":"web","platform":"github","host":"github.com","project":"owner/web","account":"developer","action":"create","title":"支持评分表重复表头","body":"覆盖跨页及空表格用例","verification":"已复查提交和验证范围"}
```

```json
{"id":"bug-1","repo":"web","platform":"gitlab","host":"gitlab.example.invalid","project":"group/web","account":"developer","action":"read","number":7}
```

## 完结和回收

1. 仅用户明确要求完结时启动。确认已交付版本进入预览采用的本地基线。压缩合入或变基时核对平台记录与实际差异。检查所有仓库、未推送提交、忽略文件、实验、独占服务、冻结批次、依赖、复现和保留的成果。还有实例或未完成的计划引用任务时，先找运维核对运行、回退和队列。必要时分别请求用户明确同步、停止相关实例、移出旧预览或处理遗留成果，不能代替用户决定。
2. `task close` 输入 `{"id":"1002"}` 查看计划。存在 blocked 时按原因先处理。复核运行服务已不使用该任务，写入者和作业均已停止，成果已保存。向用户说明路径、分支、会话、影响与保留项。取得相应授权后用客户端解除工作树挂接，确认后把实际已解除的仓库 ID 列入 detached。
3. 用本次 plan、id、summary、`idle: true`、detached 数组和 confirm 再执行 `task close`。命令复查状态后回收工作树及已核实分支。按实际返回的 archive_sessions 逐一核对任务独占会话和子会话。在授权范围内调用客户端归档并验证，随后 `task archived` 输入 `{"id":"1002","receipts":{"dev-1002":"实际归档回执"}}`。中断时重新读取状态，仅补做尚未完成的步骤。
4. 永久保留主工作会话、运维管理会话、原仓库、已有个人集成分支、共享环境和数据卷。任务记录、调研、问题、验收及历史成果继续保留。工单关闭、历史成果清理和远端分支删除都不包含在普通任务完结操作中。
