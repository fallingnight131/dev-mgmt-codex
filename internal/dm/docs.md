# 项目文档导航

## 常用文档

在这里按主题添加相对链接。仓库已有正式文档时，直接链接原文，注明适用仓库或版本。

项目规范保留在原文件中。工作区的 `.dev-mgmt/conventions.yaml` 索引规范来源与用户裁决。切换工作树后先核对目标仓库和模块的适用规则，发现变化时按 `status` 提示复核。

## 文档分类

以下路径相对于本页。首次写入或迁入文档时再创建相应目录，沿用项目已有的分类和命名。

| 分类 | 收录内容 |
| --- | --- |
| `requirements/` | 业务规则、功能需求和已确认的变更 |
| `research/` | 按主题维护的调研、技术验证和附件 |
| `design/` | 功能设计、交互流程和数据库设计 |
| `architecture/` | 系统边界、技术栈和跨仓库依赖 |
| `interfaces/` | 接口、消息和数据契约 |
| `decisions/` | 重要决策、备选方案、取舍依据和生效范围 |
| `testing/` | 验收标准、测试用例和回归清单 |
| `operations/` | 环境说明、部署、回退和故障处理手册 |
| `manuals/` | 用户和管理员使用手册 |

同一调研主题持续维护 `research/<主题>/调研.md`。需要记录复现步骤时补充 `技术验证.md`，有文档附件时再创建主题下的 `assets/`。

任意任务都可引用其他任务的结论、实现、图册或实验轮次。用 `task result` 按需留存阶段版本，用 `task results` 检索进行中和已完结的成果。在需求或设计文档中按需注明来源、版本、采用的结论和适用条件。复用资料不改变 Git 基线。

## 其他资料

- 外部规范和参考资料见工作区的 `references/`。
- 技术验证、方案对比和调优需要留存材料时，可在工作区的 `artifacts/experiments/<主题>/runs/<轮次>/` 按需保存。共用文件和跨轮分析可放在同一主题的 `shared/`、`comparisons/`。文档直接引用原件，已有材料可继续放在原处。
- 盘点、分析报告与同版附件保存在 `artifacts/reports/`，正式交付件放在 `artifacts/deliverables/`。验收样本、截图、构建包分别放在 `artifacts/acceptance/`、`artifacts/screenshots/`、`artifacts/builds/`。
- 从这里链接工作区原件，保留报告内的相对链接。会话展示目录只存副本。旧资料原位可用，补录时核实版本并保留来源。用户指定其他输出位置时按其要求。
- 首次收录图片后，可在 `artifacts/figures/index.html` 浏览项目图册，通过 `figure find` 查看原图和历史版本。
- 任务进度、会话记忆和可执行的运维配置分别保存在 `.dev-mgmt/tasks/`、`.dev-mgmt/memory/` 和 `.dev-mgmt/operations/`。
- 临时下载和依赖缓存在 `.dev-mgmt/cache/`。本机数据库与日志分别在 `.dev-mgmt/local/data/` 和 `.dev-mgmt/local/logs/`，使用 `dev-mgmt run --service 服务名 -- 程序 参数` 执行前台任务，可用 `workspace env` 查目录。服务启动先用 `ops route`，整理散落文件时可用 `workspace audit` 只读检查。
- 开发与运维优先复用项目已有的构建入口。`build inspect` 查询可选方案，`run --recipe` 按模块执行。`cache inspect` 按需盘点，`cache register` 经核实后原位登记。`cache budget` 只管理预算，`cache review` 复核单元，`cache clean` 预估释放量与重建代价。进行中任务保留当前、待核实和回退引用。只回收明确授权的专属缓存，中断后用 `cache recover` 核对。
