# 项目图册

适用于已接管项目的所有正式会话。将 Agent 主动解释时画的图也纳入图册。每次返回结果前让用户能找到原件，下一任会话不需要靠聊天记录重新生成。

## 展示前保存

1. 查图直接用 `figure find`。生成前按需用 `status brief` 确认项目根、真实会话和任务，核对团队规则。在工作区内为本次绘图分配不重名的暂存目录。优先将绘图工具的实际输出原样存下，核对文件内容和权限。原件只在外部工具可见时，按用户和工具许可导出。不得为绕过访问限制复制受限文件。用户不允许留存或内容尚未脱敏时，不把原件写入图册、收件箱、普通对话或共享记忆。
2. 只保存与项目有关且确需展示的资料。截图核对页面中的姓名、账号、控制台、密钥和个人数据，图片核对元数据、源文件、外部资源、脚本和生成说明。程序能拦截部分路径和可疑文本，无法判断像素或所有嵌入数据。必要时先输出脱敏版，说明裁剪或遮盖范围，勿声称是未修改的原件。
3. 查 `figure find` 确定是新图、延续哪张图，还是已有原图。保存成功后核对 `entry.availability`、`entry.files`、哈希和路径。对用户展示用 `figure show` 选定该版，直接展示返回的本地图片。附一行「自动选型流程 · v003 · 原图 · 源码 · 历史版本」，使用实际文件的绝对路径链接，缺少的格式不放空链接。可使用 `gallery` 打开离线图册。`version_link` 直接定位确切版本的详情。小型图形源码随图册提供离线查看和下载，单文件最多 512 KiB，总量最多 8 MiB。其余文件通过实际路径或原图链接查看。
4. 暂存和浏览都在本机。文件校验异常或出现 `inbox_warning`、`gallery_warning` 时核对原件和索引，告诉用户哪些步骤仍未完成。不要重复生成已经保存的图。

| 图的来源 | 应收录的文件和依据 |
| --- | --- |
| Mermaid | 保留逐字的 `.mmd`，优先保存实际展示的 SVG 和 PNG。没有可导出的渲染结果时按下文标记 |
| SVG | 原始 SVG 及同次生成的 PNG 预览。普通栅格图保留原始 JPG、PNG、WebP、GIF 或 AVIF |
| AI 绘图 | 保存原始输出，`source_type` 可填 `ai`。用 `description` 记脱敏要求、颜色等检索特征，用 `references` 记参考图编号 |
| 程序绘图 | 在同一版保存脚本、输出和允许留存的必要数据。外部数据只记来源和版本 |
| 交互图 | 保存 HTML、受信的本地依赖与静态预览。直接收录会把各文件放在同一层，复杂目录用文档附件原位登记，保留相对引用。图册不自动执行交互页和脚本 |
| 调研、设计和仓库资源 | 沿用 `docs/research/<主题>/assets/`、正式文档附件或原仓库路径。`link: true` 只登记稳定路径及校验值，内容变化后需复核。工作树和临时目录的图必须复制 |
| 截图、验收样本、交付物 | 按[验收指引](acceptance.md)保存，说明页面、任务和运行版本。新成果中的图随 `artifact save` 和正式交付自动登记。历史成果传 `artifact` 关联原 ID，无需再复制 |

**渲染规则**　对新图优先沿用项目已有的本地渲染器，使用同一套主题、字体和尺寸。例如可信的 Mermaid CLI 可在工作区内运行 `mmdc -i flow.mmd -o flow.svg` 和 `mmdc -i flow.mmd -o flow.png`，核对导出的实际布局，展示保存的文件。记录渲染环境并保留源文件。插件不捆绑渲染引擎，不上传源码到在线转换网站，不自动执行来源不明的代码。缺少渲染器时先保存源码，说明没有原始预览。历史图只有源码时原样留存为 `source_only`，之后重渲染需另存 `reconstructed` 并注明原版本，不能宣称找回当时的像素。

## 保存、搜索和展示

每个示例为单独命令的输入。通过 `dev-mgmt --root <项目根> --session <当前会话ID> figure <操作> --input -` 发送 UTF-8 JSON。路径相对项目根。使用实际任务、文件、会话及版本号。`reviewed` 表示已核对内容和脱敏，`confirm` 表示获得了相应操作的授权，不能照抄。

`figure save` 新图示例。只有用户明确要求生成的图才传 `user_requested: true`。说明图可不关联任务，讨论性尝试传 `exploratory: true`。任务绑定仓库时提供 `task` 和 `repo` 可记录工作树分支、提交和内容快照。引用的记忆须有效。

```json
{
  "id": "fig-selection",
  "title": "自动选型流程",
  "category": "flowchart",
  "aliases": ["产品选型流程", "选型工作流"],
  "tags": ["选型", "候选池", "蓝色"],
  "task": "1001",
  "repo": "web",
  "source": "产品选型需求评审，项目默认字体和主题",
  "description": "蓝色流程图，先检查候选池完整性",
  "files": ["draft/flow.mmd", "draft/flow.svg", "draft/flow.png"],
  "evidence": ["docs/requirements/选型.md", "worktrees/tasks/1001/web/src/select.ts"],
  "memory": ["selection-rule"],
  "references": ["docs/design/选型方案.md"],
  "user_requested": true,
  "reviewed": true
}
```

- `id` 可省略，由 CLI 生成。不要用 `fig-art-` 保留前缀。同图修改使用原 ID、标题、最新 `revision` 和具体的 `based_on` 版号。`revision` 是并发保护用的修订号，每次确认、保留或维护后都要重新读取。`version` 是图片版号。相同图的同一组文件按哈希与扩展名复用，不因改名而产生新版本。同任务中重复收录完全相同的图册文件组时也复用原件。
- 管理的原图按 `artifacts/figures/<标题>-<ID>/v001/` 分版。`files` 的文件名不能重复。`link: true` 只支持 `docs/`、`repos/`、`references/`、`artifacts/` 内的稳定文件。`artifact`、`files` 和补录入口的组合见下文。用户曾确认的重要图如存放在可变位置，先保存独立快照再修改来源，原位引用本身无法恢复被覆盖的文件。
- `figure find` 可按 `query` 的空格分词匹配名称、别名、标签、描述、出处、分支、提交和文件名。还可过滤 `id`、`version`、`task`、`category`、`tag`、`branch`、`session`、`state`、`since`、`until` 和 `limit`。日期按 UTC，含起始日、不含截止日。查旧图传 `history: true`。找「上次给我看的图」传 `shown: true`，可加展示会话 ID。核对多个候选的缩略图、来源和状态，再用弹框让用户选择。不要因命中相似关键词就重画。
```json
{"query":"选型 蓝色","history":true,"since":"2026-11-01","until":"2026-12-01","limit":8}
```
- `figure show` 传 `{"id":"fig-selection","version":1}` 返回文件清单，登记本次展示。省略版号只选已确认且依据有效的当前版。无当前版时先查候选。若状态为待核实、过时或归档，查看历史原件时明确标注。不能把缺失条目或新渲染结果当作原图。
- `figure compare` 并列返回两版的文件、原始来源及校验比较。实际画面在本地图册点「对比」或「与另一版对比」，对照原图再解释差异。
```json
{"left":{"id":"fig-selection","version":1},"right":{"id":"fig-selection","version":2}}
```

## 判断时效和归档

- 新图先为 `draft`，最新生成的一版不自动取代 `current`。文件缺失、哈希或所依赖的记忆修订变化会转为 `pending`，清除不再可靠的当前指向。`figure find` 和 `figure compare` 做实时检查，不写索引。`figure maintain` 持久化状态，`figure gallery` 做相同维护并重建视图。
- 修改代码、需求、文档、记忆、完成任务、切换分支或交接后检查。CLI 在 `git commit`、`git sync`、`task progress`、`task close`、`memory put` 和 `research write` 成功后尝试复核。外部修改后主动跑维护。对照差异，注释或仅变基不改变语义时核对新依据并恢复原图。业务变化后标记 `stale`，需要更新时基于原版另存。不要因提交号改变自动重画。
- `figure review` 传实际修订号、版号、理由和确认。状态可为 `current`、`draft`、`pending`、`stale`、`archived`。确认新当前版会保留该版并归档上一个当前版。再次指定旧版为当前可恢复指向，文件不移动。仅追加保留标记或更新引用可省略状态。`references`、`memory`、`evidence` 传入的是完整新清单，传空数组表示明确清空。指定当前版或草稿时会重新读取依据。
```json
{"id":"fig-selection","version":2,"revision":4,"state":"current","reason":"候选池规则已经确认，已逐项对照实现","confirm":true}
```

旧项目缺少 `.dev-mgmt/workspace.yaml` 的 `figures` 节时采用以下默认值。只修改需要的项。

```yaml
figures:
  capture_inline: true
  archive_drafts_after_days: 30
  archive_unused_after_days: 90
  keep_last: 5
```

讨论草稿 30 天、一般草稿 90 天未使用，在维护时归档。按生成或最近展示时间计算，天数为 0 表示关闭相应的自动归档。保留或有登记引用的草稿不按时间归档。归档只改索引，不移动原件。

**只有用户要求清理时**，主会话用 `figure cleanup` 先取计划。`ids` 可传图片 ID 或单版 `fig-selection@v001`，`tasks` 可限定任务。仅处理插件所有的已归档目录，保护最近 5 版、用户要求或确认的版本、长期保留、原位引用、缺失或变化文件、其他成果及引用关系。检查项目根 README、AGENTS、工作区文档、问题、任务、记忆、验收和交接等记录。跨仓库、外部文件及动态引用要在 `references` 显式登记，无法核实先保留。验收成果按原类别的 `artifact cleanup` 管理。不要为了清理解除保护或删除原业务文件。

展示候选的缩略图、版本、历史原因、保护项和总字节数。用户确认后带原范围、实际 `plan` 和 `confirm: true` 再执行。范围、内容或引用变化时重新计划并确认。删除后保留记录，不能用同一版号覆盖。若发现 `.cleanup-` 中断目录，核对索引和哈希，按当前计划续办，禁止递归删除。

## 收件、历史补录和交接

1. 正式展示前完成保存。可选的 `UserPromptSubmit` 钩子提示查图和待办，`Stop` 在客户端提供最后答复时提取围栏 Mermaid、SVG 和 Markdown 图片链接。`capture_inline: false` 关闭自动收件，轮换计数有自己的开关。钩子不扫描对话文件、内部缓存或用户附件，不访问外链，无法保证观察到所有图。未启用时仍照常保存、查找和手动补录。
2. `figure inbox` 自动补录写锁冲突时暂存的合规原件和片段，显示待核实项。单批上限 64 项。遇到超限提示、缺失原件或补录异常，需按授权分批核对。主会话可核实全项目，其他会话处理自己的收件。`.dev-mgmt/local/figure-inbox/` 暂存可获得的源码和工作区内可读的本地原件，私有清单在 `.dev-mgmt/local/figure-inbox.yaml`。每次至多 64 项，每个代码块最多 512 KiB，本地文件暂存总计最多 16 MiB。外链或异常只记线索。只将图片片段交给接口，避免发送整段对话、密钥和令牌。
3. 用户要求补录，或已授权读取特定旧会话时，按项目、会话、时间逐页核对实际可读消息和附件。按轮次使用 `figure collect --input -`。跨会话补录由主会话执行。先试一批，按会话记录已核对的游标、已找回和缺失数量，在中断后继续。重复提交相同片段按会话、轮次和内容去重。已登记的验收成果可用 `figure save` 的 `artifact` 引用，稳定资料可原位登记。没有权限、工具或完整历史时报告实际范围。
```json
{"session":"old-design","turn":"turn-42","created_at":"2026-11-18T06:20:00Z","message":"![选型流程](docs/design/assets/flow.svg)","confirm":true}
```
4. 核实后 `figure save` 传 `capture`、标题、用途和 `reviewed: true`。程序带入原会话、轮次和时间，可另加 `files` 中不同名的配套资料。没有原件时传 `origin: "missing"` 和具体 `description`，不附文件。只有描述时也可直接保存缺失条目，用 `session`、`turn`、`created_at` 指明历史来源。不清楚原生成时间时在说明中注明登记时间。经授权重新制作的版本标为 `reconstructed`。核实无关的条目经确认用 `figure dismiss` 传 `id`、`reason` 和 `confirm: true`。仅清除仍与登记哈希相符的插件临时副本。
```json
{"id":"fig-review","title":"审批方案","category":"flowchart","capture":"cap-example","source":"历史评审","reviewed":true}
```
5. [会话轮换](rotation.md)、旧会话归档和任务完结前核实收件及相关原图。交接文档列出图片 ID、版号、状态和来源类型，长清单按图册查询。实际会话 ID、轮次和图片路径会出现在本地图册及索引中，勿把整份目录作为公开交付物。新会话接管后先读交接，按 ID 读取实际文件和未完成项。待处理或缺失时保留旧会话，轮换可选 `archive: false`。原件变化时重新核实交接。禁止擅自归档或以重画结果替代找回。

## 恢复和兼容性

`.dev-mgmt/artifacts/index.yaml` 是成果和图册的共同写入入口。图册文件夹内的 `README.md`、`index.html` 和 `.dev-mgmt/artifacts/figures.yaml` 可通过 `figure gallery` 再生成。手工编辑过或已有同名文件时保留原文件，先与用户核对处理。复制中断后用相同 ID、内容和参数重试，仅接续有匹配复制记录的目录。旧版 CLI 写入成果索引可能丢失新增字段，有图册数据后不得混用旧程序写入。
