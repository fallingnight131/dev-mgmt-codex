# 验收与成果

## 何时排队

开发会话按变更影响、风险、成本和项目规范判断所需验证，在 `task progress` 记录 acceptance 与 tests。单测、构建、组件检查和有隔离条件的本地预览可并行。用户保留端到端测试或业务验收时，只做获准的检查，剩余部分交给用户。涉及外部副作用、费用、迁移或数据修改时先取得对应授权。

正式验收使用固定输入。默认每个工作区同时开一个批次。同一固定组合可包含多个任务，逐项保留证据。隔离条件可核实时允许增加并行批次。冻结对应实例、共享目标及冲突资源，其他独立实例可更新。日常查看或人工联调用 [ops hold](operations.md#冲突与排队)。

| 实际限制 | 可以并行的部分 | 排队从何时开始 |
| --- | --- | --- |
| 多套独立入口、测试账号和隔离浏览器 | 各自运行、联调和准备证据，核实回调、角色、数据、队列与资源声明 | 相同实例、共享资源冲突或达到批次上限时 |
| 登录回调、账号或浏览器状态只能一套使用 | 各实例独立构建，允许时先启动后端 | 取得独占入口、使用账号或浏览器之前。为对应 `sso`、`account` 或浏览器资源声明 `stage: acceptance` |
| 进程启动即抢占入口、触发迁移或争用队列 | 开发、构建、单测和用例准备 | 启动前。资源使用默认运行期独占，先排队等待，再由运维核实释放与授权 |

不同端口、普通标签页不能证明登录隔离。不得尝试挤掉他人会话、修改回调白名单或关闭认证。项目脚本和运维负责验证回调、真实角色、会话隔离、共享数据库兼容性及正在执行的作业，程序负责根据声明和探测阻止冲突。

## 启用并行批次

保持默认值无需迁移。需要并行时，先完成已有验收和中断的操作，核实所有参与会话、监听、脚本已停止用旧 CLI。主会话用 `acceptance concurrency` 传 `{"max_concurrency":2}` 预览，再用同一上限、实际 `plan`、`legacy_stopped:true` 和 `confirm:true` 执行。先备份原 `workspace.yaml` 到 `.dev-mgmt/local/migrations/`，仅修改并发配置。旧客户端不支持并发工作区。降级前清空活动批次并用同一流程改回 1，保留其他配置修改。

仍须明确资源隔离。运行期冲突在启动前排队，只有登录独占时通过 `stage: acceptance` 将排队推迟到正式验收。不同实例的独立用例可以并行，未声明的写库或队列由运维核实后再放行。按批次 ID 查结果、释放占用和恢复中断。切勿只看 `active` 而遗漏 `parallel`。

## 申请、组批与释放

1. `acceptance request` 可在目标实例启动前排队。指定 `instance_id`、`profile`、`requirements`、`criteria` 和 `cases`，用 `conditions` 记录所需角色、测试数据、入口和等待条件，禁止写入秘密。省略 `version` 表示开验时重新核实已选组合的最新代码。指定时只接受相应的完整固定版本 ID，历史 `saved` 来源必须指定。`exclusive:true` 要求单独组批，`requires_output:true` 要求有可读取产出，用例需要基准时列出 `baselines`。每份新请求都要给出实例 ID。没有服务时使用[固定文件副本](operations.md#仅生成文件预览)的实例 ID。

```json
{"id":"export-check","task":"1002","instance_id":"joint","profile":"local","criteria":"评分表跨页不截断","cases":["第二页重复表头","最后一行完整"],"conditions":"脱敏样例 3，真实测试账号登录","requirements":"导出需求第 2 版","requires_output":true}
```

2. 运维用 `acceptance next` 查 `busy`、`waiting`、`candidate` 或 `empty`，按队列顺序优先处理可执行项。`next` 是待复核候选，`waiting` 说明未满足条件。若目标服务尚未启动或输入仍为实时目录，按[预览与部署指引](operations.md)选择固定方案，必要时先与用户对齐何时交接同一入口。不要因排队自动创建、抢占或替换服务。用户想改变范围时可确认 `acceptance withdraw`，例如 `{"id":"export-check","reason":"改验指定版本","confirm":true}`，再重新申请。活动批次按结束流程处理。
3. 运维执行 `acceptance start`，例如 `{"instance_id":"joint","requests":["export-check"],"setup":"开发版，样例 3，测试登录入口"}`。省略 `requests` 时按队列相容性组批。旧版无实例的排队申请只在明确传回 `instance_id` 和原请求 ID 列表时才可加入，不自动迁往新实例。检查返回的 `active`、`queue` 和原因，未进入批次的请求继续等待。等待期间代码或依赖改变时，更新目标、复跑失效检查，再重新组批。明示旧版本的请求不可换成最新版。
4. 开发会话在实际入口按 `.dev-mgmt/acceptance/<批次>/manifest.yaml`、`criteria.md` 和 `cases.yaml` 验证。`acceptance result` 的 `outcome` 取 `passed`、`failed`、`blocked`、`interrupted`。涉及 `sso` 或 `account` 的实例通过前必须有真实登录核验及脱敏证据，设置 `login_verified:true`。这项是执行人的核验声明，程序还会复查版本、服务、入口与样本。没有真实核验时不能用模拟登录或公开页代替。记录步骤、预期、实际、缺陷及证据，复跑追加记录。要求基准时写 `comparison`。

```json
{"batch":"batch-实际ID","task":"1002","outcome":"passed","login_verified":true,"evidence":"实际回调到 joint，测试角色符合预期。样例 3 导出共两页，第二页有表头且末行完整","artifacts":["table-run-2"]}
```

5. 主会话协调运维核实用户已结束操作、登录回调与异步作业已停止、结论和成果已保存。用 `acceptance finish` 输入 `{"batch":"批次ID","jobs_stopped":true}`。中断时还需 `interrupt`、`confirm` 和 `reason`。释放后查返回的 `queue` 和 `acceptance next`。在原授权内核实下一项，缺少用户登录或共享覆盖授权时停在该步骤。释放只更新批次和队列，不刷新或切换任何版本。需要更新时由运维核实后对指定实例另作计划。联合验收不能单独证明各分支可独立交付。

共享批次先在 `state/acceptance.yaml` 中登记占用。`phase` 为 `pinning` 或 `releasing` 时保持冻结，不追加结论。前者需核实占用、停止作业并确认中断，后者按原批次 ID 核实释放结果并继续 `acceptance finish`。失联、离线、轮换和超时不能证明占用已解除。释放脚本须识别原批次，支持同一批次重复核实，拒绝释放他人占用。

## 保存、查看和对比

技术可行性验证、方案比较或反复调优产生的[实验材料](experiments.md)按路径查找，无需创建验收批次。`artifact save` 不支持 `experiments` 类别。需要正式验收、登记为报告或交付的文件，再选相应成果类别，注明轮次与来源。

按[项目图册](figures.md)留存截图和效果图。新登记的验收、截图、报告、对比和交付成果中的图片自动引用同一份原件。已有成果用 `figure save` 的 `artifact` 关联，核对任务一致。展示时使用 `figure show` 查看指定版。图册状态独立于验收结论和基准，改变当前版不改变已冻结的样本。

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
- 任务完结和会话归档都不删除历史成果。图册的保留及引用会保护关联成果。仅图册管理的独立原件由 `figure cleanup` 分开计划。只有用户单独要求清理验收成果时才运行 `artifact cleanup`，先传 tasks 或 ids 数组看候选、可释放字节和受保护记录。人工核对外部引用、未完成问题和复现依赖。获准后用相同范围加 plan 和 confirm 再核对执行。范围变化时重做计划。禁止直接清空成果目录。
- 清理先核对目录归属及完整清单，再将候选移到同级暂存目录。写入索引失败时尝试恢复原目录。若进程中断，先重新计算清理计划。发现额外文件、内容变化、原路径被占用或索引已标记删除但仍有暂存文件时，保留现场核对，禁止直接递归删除。
