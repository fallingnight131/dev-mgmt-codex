# 验收与成果

## 组批

开发会话先根据影响范围、风险和验证成本判断是否需要验收，写入 `task progress` 的 acceptance 与 tests。文案微调可用已有测试、界面检查覆盖。新功能、跨仓库或复杂修复按业务目标验证。用户明确要求时按其范围排队。额外费用、不可逆变更和授权外的数据操作要先说明影响并取得授权。

1. `acceptance request` 排队。需求版本写在 requirements。未指定 version 时按组批前最新就绪任务版本核对，指定时仅接受相应的完整预览 ID。可指定 `exclusive: true` 单独组批，`requires_output: true` 要求有可读取的产出。不同运行方案分别传 profile。用例需要基准时列出 baselines。

```json
{"id":"export-check","task":"1002","criteria":"评分表跨页不截断","cases":["第二页重复表头","最后一行完整"],"conditions":"脱敏样例 3","requirements":"导出需求第 2 版","requires_output":true,"profile":"local"}
```

2. 运维会话按[预览与部署指引](operations.md)准备实际版本。指定旧版、维护基线、互斥方案先核实重建范围。`acceptance start` 取排队顺序中相容的项目，或传 `requests` 指定本批请求 ID。传 `setup` 记录环境、测试数据、数据库结构和互斥资源。检查返回值中的 active 和 queue，阻塞项留在队列。此时不得增加环境、分支或容器。
3. 只允许一个活动批次。冻结预览树、版本、实际入口、环境配置和所用样本。不要部署、重启、切换环境或修改受保护数据。开发会话可以继续编写代码、保存快照和提交下一批请求。共用账号或数据时串行执行。多个任务在同一批中仍各自判断。
4. 各开发会话对照 `.dev-mgmt/acceptance/<批次>/manifest.yaml`、`criteria.md` 与 `cases.yaml` 在实际入口执行。按真实结果登记 `acceptance result`，outcome 可用 passed、failed、blocked、interrupted。记录执行步骤、预期、实际、缺陷和证据。复跑会新增执行记录。要求基准时必须写 comparison。未验证的任务不能因为同批部署而标通过。

```json
{"batch":"batch-实际ID","task":"1002","outcome":"passed","evidence":"样例 3 导出共两页，第二页有表头且末行完整","artifacts":["table-run-2"]}
```

5. 主会话或运维会话核实每项结论、成果可读、后台作业已停止后执行 `acceptance finish`，输入 `{"batch":"批次ID","jobs_stopped":true}`。需中断时另加 interrupt、confirm 和 reason。异常退出后先核实作业、环境版本和进度，不能仅因会话失联就解除占用。释放后复查最新汇集、待部署候选和排队请求。服务仍待切换时按部署策略执行。联合验收结论仅适用于已验证组合，不能直接证明某个分支可独立交付。

共享批次会先在 `state/acceptance.yaml` 中登记占用。`active.phase` 为 `pinning` 或 `releasing` 时，保持冻结，不得追加验收结论。前者需核实实际占用、停止作业并确认中断。后者按原批次 ID 核实释放结果，使用同一 ID 继续 `acceptance finish`。释放脚本必须识别原批次，支持同一批次重复核实，并拒绝释放他人占用。

## 保存、查看和对比

- 保存原件及可读效果图。只保留已授权且检查过正文、截图、附件、元数据的脱敏版本。临时下载先放入工作区内普通目录。`artifact save` 的 files 是工作区相对路径。原件和同一次生成的多张图放在同一请求。来自同一次执行的重试复用 id，重新生成要用新 ID。
- 验收类别默认 acceptance。其他可用 builds、reports、screenshots。生成一页或一张表但未组批时省略 batch，source 写实际任务、模板、数据和代码版本。用户明确要求生成时传 `user_requested: true`，关键失败证据传 `keep: true`。生成成功不能充当验收结论。
- `artifact list` 输入 `{"task":"1002","scene":"评分表排版","verify":true}`。查校验问题、序号与时间。原始文件在 `artifacts/acceptance/<任务ID>-<任务名>/<场景>/<时间>/`。序号对应一次输出，文件清理后保留历史编号。查询优先返回可打开的实际路径。
- `artifact compare` 输入 `{"left":"table-run-1","right":"table-run-2"}`。多张图片另传 left_file、right_file 选择同一页。可并排生成 PNG/JPEG 输入的对比图并关联原件。非图片先核对元数据，必要时用现有渲染器生成相同条件下的效果图。说明行高、折行、跨页、截断或内容差异以及数据、模板或字体的干扰。要求看效果时只看效果。要恢复某版局部样式，在开发树改实现后生成新版本。

```json
{"id":"table-run-2","task":"1002","scene":"评分表排版","batch":"batch-实际ID","case":"第二页重复表头","source":"模板 v3，样例 3，第二页","files":["output/评分表.pdf","output/第二页.png"],"reviewed":true,"user_requested":true}
```

## 基准、交付与清理

`artifact baseline` 仅用于用户明确认可并指定的样本。替换时创建新样本 ID，在 sample 中填 replaces，历史引用保持原样。用例中核对已固定的样本、范围和条件。文件缺失、内容变化或输入条件改变时重新确认可比性，不以同名文件替换。

登记通过和结束批次时再次检查基准及其适用条件。基准或成果内容发生变化时，保留旧样本和证据，核对后重新验收。

```json
{"sample":{"id":"table-reference-v2","artifact":"table-run-2","scope":"评分表第二页表头","conditions":"模板 v3，脱敏样例 3"},"confirm":true}
```

- `artifact keep` 和 `artifact deliver` 输入成果 ID 和 confirm。前者长期保留，后者把指定版本另存并校验至 `artifacts/deliverables/`，不对外发送。
- 任务完结和会话归档都不删除历史成果。只有用户单独要求清理时才运行 `artifact cleanup`，先传 tasks 或 ids 数组看候选、可释放字节和受保护记录。人工核对外部引用、未完成问题和复现依赖。获准后用相同范围加 plan 和 confirm 再核对执行。范围变化时重做计划。禁止直接清空成果目录。
- 清理先核对目录归属及完整清单，再将候选移到同级暂存目录。写入索引失败时尝试恢复原目录。若进程中断，先重新计算清理计划。发现额外文件、内容变化、原路径被占用或索引已标记删除但仍有暂存文件时，保留现场核对，禁止直接递归删除。
