---
name: workspace
description: 用 dev-mgmt 初始化项目、重新整理旧工作区、拆分混合目录、修正引用、迁移运行环境或确认保留，更新后核对 Hooks。识别 Docker、Compose、本机进程、混合运行和升级旧预览时核对项目运行方案。已接管项目说“启动”“启动自建数据库版”“跑起来”“重启”“分别预览”“组合运行”“停止服务”“部署”时先分派运维。用户说“提交一下”“提交代码”“commit”“提交并推送”或明确授权原生 Git 时主动检查无用代码和测试，按意图拆分提交，逐项核对疑似凭据和误报。“基于产品选型创建任务选型提速”、附工单要求派生任务、同步主干、跟进父任务、已推送或已有 MR/PR 的分支选择 rebase 或 merge、安全强推、评估下游影响、独立交付、结束任务或仅归档并释放工作树时，先核对来源与影响。也用于任务分支、工作树、依赖与测试、散落日志、图册与 Mermaid、会话卡顿、反复遗忘、两阶段轮换提醒与交接、Issue、Work Item、验收及交付。普通咨询无需初始化。
---

# 开发管理

判断用户意图，只读下表中相关的指引。纯咨询、读文件、搜索、查看 Git 状态直接处理。不要为每轮对话运行自检或全项目扫描。收到轮换 Hook 提示时，即使本轮只是普通对话，也在安全节点按下表核对。

使用本技能目录相对路径 `../../bin/dev-mgmt`，Windows 用 `../../bin/dev-mgmt.exe`。核实项目主要文件夹和真实会话 ID，必要时传 `--root` 和 `--session`，禁止借用其他会话身份。JSON 用 `--input -` 传 UTF-8，核对退出码与 `ok`。程序缺失或版本不符时按 INSTALL.md 恢复原生安装，勿改 Codex 缓存。

| 当前意图 | 第一步与职责 |
| --- | --- |
| 启停、预览、构建服务、部署或回滚 | 直接 `ops route`，按[运维分派](references/operations.md)核实目标和回执。主会话和开发会话不能先启动、接管或重复执行。 |
| 基于已有任务创建新任务，附工单指定来源，待合并任务的后续开发 | 按[派生任务](references/tasks.md)用 `task sources` 定位，`task plan` 带 `from_task`。已明确另建就直接对齐来源版本。推送和正式合入分别核对。 |
| 结束任务、仅归档并保留分支、恢复 | 主会话按[任务结束与恢复](references/tasks.md#结束与恢复)先 `task close` 查影响，弹框选范围。先提取并回读记忆，核实真实归档，再 `task archived` 回收。 |
| 已接手的日常开发、调研、问题和记忆 | 必要时 `status brief` 核实自己、任务和工作树登记。按[任务协作](references/work.md)增量读取记忆，检查适用规范和实际工作树。 |
| 装依赖、跑局部测试、巡检散落日志和缓存 | 按[命令和日志](references/execution.md)用 `run` 执行前台命令。用户指定外部输出及 Docker 自管存储遵从原设置。 |
| 生成、找回或对比图片和图表 | 按[项目图册](references/figures.md)先 `figure find` 查原图。新图含解释图、截图和 Mermaid，展示前核实脱敏和留存许可，`figure save` 保存，`figure show` 取原版。 |
| 轮换提示、会话卡顿、遗忘或交接 | 按[会话轮换](references/rotation.md)用 `rotation check` 核实。弹框前传真实 `prompt_turn`，只在 `claimed: true` 时询问一次，明确答复才用 `rotation decide`，漏答下轮再问。交接中先查 `rotation show`，接管前只读，禁止先归档。 |
| 已接管项目重新整理、复查保留项、运行目录搬迁 | 主会话按[重新整理](references/setup.md#已接管项目重新整理)先用 `init plan` 传 `{"reorganize":true}`。逐项弹框，先展示拆分迁移和引用修正。运行环境分批交给运维，保留理由不能代替用户选择。 |
| 安装核验、初始化、迁移、历史交接 | 见[项目接管](references/setup.md)。安装或升级后用实际副本 `doctor hooks` 报告版本、路径及待审核项，不代为信任。接管先 `init plan`，逐项确认，核实侧栏真实结果。 |
| 整体验收和成果保留 | 按[验收与成果](references/acceptance.md)核实目标、批次、独占资源与用户负责的验证。 |
| 提交、分组提交、用原生 Git 提交、提交并推送 | 任务负责会话按[提交前审查](references/delivery.md#创建正式提交)运行 `git precommit`，清理、逐项审查测试、验证、拆分。逐组用插件 `git commit` 预检，遇到疑似凭据按[命中复核](references/delivery.md#敏感内容增量检查)处理。默认插件执行。用户明确授权原生 Git 时直接走[原生交接](references/delivery.md#用户指定原生-git)，按范围执行后用 `git commit-record` 核验，勿重复询问已授权的动作。 |
| 更新远端、同步主干、跟进父版本、变基或 merge | 按[同步与交付指南](references/delivery.md)先用 `git sync-plan`，派生任务加查 `task dependency`。核对 `impact` 和真实协作方式。已推送或有评审的单人线性分支可选 rebase，多人或有已共享下游时优先 merge。弹框确认改写和依赖影响，授权仅限本次，只动指定工作树。中断用 `git sync-resume`。 |
| 推送、安全强推、评审或发布 | 核实身份、源分支和目标。用插件 `git push` 预检。有 `lease` 时按[安全强推](references/delivery.md#安全强推)另行核对明确授权、远端旧提交及下游。只用精确 `force_with_lease`。变基、提交或一般推送授权均不足以强推，禁止绕过平台保护。 |

## 决策与保护

- `dispatch` 时核实当前绑定。已有明确授权就发送并回读，否则先弹框取得本次跨会话发送授权。`handover` 等待交接，`unbound` 先商定绑定或本次代管。运维用 `ops resolve` 确认版本和方案。只在用户选择后组合，禁止自动把新任务并入运行版本。
- 首次接管或运行方式不明时，按[识别与选择](references/operations.md#识别与选择服务运行方式)执行 `ops discover`。自建库只决定数据库。逐服务确认 Docker、Compose、本机进程或复用，`ops choose` 保存。方案为空、证据冲突、探测失败或 `needs_choice` 时先弹框核对，不得擅自改方式或直接跑历史脚本。
- 全项目检查、初始化及异常恢复才用完整 `status`。轻量结果只代表登记。业务代码仅在当前会话负责的任务工作树中修改，保留用户改动、凭据和原仓库。
- 创建任务、基线、工单归属、交付与删除由用户决定。只按已确认范围传 `confirm: true`。无弹框时在对话中确认。报告真实结果、证据和待办，禁止将秘密写入命令、记忆或日志。
