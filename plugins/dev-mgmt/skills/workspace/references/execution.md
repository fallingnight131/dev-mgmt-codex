# 前台命令、文件和日志

## 选择入口

需要编译、测试、调试或打包时先按[项目编译方案](builds.md)复用已核实入口。常用方案可传 `run --service 服务 --recipe 名称`。单次调整用 `--build-env 键=值`，`--` 后只追加局部参数。用户指定原生命令时保留原方式。未配置方案的项目继续用下面的原始形式。`--profile` 仍表示运行环境。

日常命令复用项目缓存。需要指定专属目录时见[缓存复用与回收](cache.md)。`run --cache ID --cache-key KEY` 对所选缓存持锁，`workspace env` 可传 `cache` 和 `cache_key` 供已有脚本使用。两者均只影响当前子进程环境。缓存复用与 `--reuse` 沿用检查结果相互独立。

读文件、搜索和查询状态可直接执行。前台命令可用 `run` 统一目录、超时与日志，也可在已核实的环境中使用等效工具。服务启停见[运维分派](operations.md)，Git 操作见[交付流程](delivery.md)。

```sh
dev-mgmt run --service web -- pnpm install
dev-mgmt run --service api -- go test ./...
dev-mgmt run --repo ui --cwd frontend --service web --timeout 15m -- pnpm test
dev-mgmt run --profile local --instance example --service reports -- python generate.py
```

- 用真实会话 ID，作用域参数放在 `--` 前。分隔符后的程序和参数逐个传入，子命令可带自己的 `--version`、`--root` 等。不要拼接 shell 表达式、拼接重定向或传入凭据。Windows 的 .cmd 和 .bat 仅接受普通参数，含控制符或展开字符时改用对应的原生程序。
- 零仓库任务可从工作区根运行项目工具，用 `--cwd artifacts/experiments/<主题>/runs/<轮次>` 指定已存在的实验目录，不能用它指向原仓库。已有仓库时自动选唯一负责且可用的工作树。跨仓库指定 `--repo`，可用 `--task` 核对任务。会检查归属、状态、实际 Git 工作树和分支。其他已登记会话从工作区根运行项目级工具。`--cwd` 相对上述起点，必须是已存在的普通目录，禁止越界和链接。不要在登记的原仓库和参考库里运行写命令。
- `--service` 是目录标识，`--profile` 默认取项目设置。`--instance` 可隔离实例目录，绑定任务时默认使用 `task-任务ID`。同会话通常一次一条命令。确定仓库间没有共享写资源时，开发会话用 `--isolated --repo ID` 并行执行独立检查，不与 `--instance` 混用。每个仓库单独占用日志和数据目录。`RUN_ACTIVE` 或 `BUSY` 时先核实现场。
- 默认超时 30 分钟。按实际需要传正时长，例如 `90s`、`2h`。命令结束后检查 `ok`、`data.exit_code`、`elapsed_ms`、`timed_out` 和 `interrupted`。通常沿用子进程退出码，超时返回 124，收到中断返回 130。启动或日志失败同样返回非零。取消时终止受管进程组或 Windows 作业，随后核对现场。已写入的数据、远程操作、脱离进程组的程序和容器需单独核实，不能假定已回滚。
- `data.stdout_logs` 和 `data.stderr_logs` 按时间从旧到新给出项目相对路径。每路每次保留最近 3 个 4 MiB 分段，`stdout_rotations`、`stderr_rotations` 表示切换次数。仅复用本次独占创建的文件，旧运行日志保留。输出不回显，先按需查看脱敏后的末段。超过 64 KiB 的单行、可识别的令牌、口令和私钥内容会被省略。自动判断可能漏检，敏感命令、凭据输入和二进制流不要交给日志记录。
- 子进程沿用当前用户权限和大部分环境。`run` 不提供沙箱、交互式终端或后台守护。只运行核实过的程序。遇到工具自带固定路径、交互输入或专有启动器，先检查实际行为，再按项目约定接入。

## 复用已验证的结果

只对输入可界定、可重复且没有副作用的检查启用。普通 `run` 不计算复用指纹。首次运行或需要新证据时省略 `--reuse`。下次使用相同参数并加 `--reuse`，仅最近一次成功、前后输入稳定且本次仍匹配时复用。

```sh
dev-mgmt run --repo web --service tests --check ui --toolchain node22-pnpm10 --test-env fixture-v3 --sample docs/example.json --reuse -- pnpm test
```

- `--check`、`--toolchain`、`--test-env` 均为明确标识。用实际版本与环境编号，`--sample` 可重复，路径相对工作区。检查绑定 HEAD、暂存索引、工作树差异、未跟踪文件、项目配置、根规范、可执行文件、参数及环境摘要。工具链、外部数据和忽略文件需由调用者标明版本或补充样本。输入不明、真实服务、网络和不可重复检查直接重跑。
- `.dev-mgmt/local/checks/<任务>/<仓库>/<检查>.yaml` 只记最近的摘要、时点、耗时、状态和退出码。`reused:true` 时引用 `verified_at`，不声称本轮重新执行。`unverified`、失败、中断、未保存均不可复用。已有基线失败要区分新增失败。复用不替代人工验收。

## 目录与兼容工具

开发、调研、构建和运维共用以下规则。安装依赖、启动服务、生成测试数据和临时下载前先核对目标路径。项目运行产生的本机文件默认留在工作区。用户指定在外部生成的内容按其目标执行，只覆盖该项。Docker 引擎自行管理镜像、容器、缓存和卷，保留其默认位置。新建的宿主机绑定目录仍按项目规则处理。

1. 单独接入工具时调用 `workspace env`，例如 `{"profile":"local","service":"orders","instance_id":"demo"}`。只对本次子进程合并 `data.env`，保留 PATH 与原有身份，不拼成可执行脚本，不改系统或用户环境。`run` 和登记的运维脚本自动取得变量，无需重复调用。
2. 业务命令指定任务工作树为工作目录。运维脚本从项目根运行，再按目标选择预览或服务目录。先解析绝对路径，检查链接和实际写入位置。未初始化时不要擅自初始化，可在用户指定的项目目录下建立本次工作用的临时目录。
3. 临时文件使用 `DEV_MGMT_TMP_DIR`，临时下载和解压使用 `DEV_MGMT_DOWNLOAD_DIR`。前者同步设置 `TMPDIR`、`TEMP`、`TMP`、`GOTMPDIR`。依赖缓存位于 `DEV_MGMT_CACHE_DIR`，按工具隔离。`XDG_CACHE_HOME` 指向工作区的 `.dev-mgmt/cache/xdg/`。不要在磁盘根、用户主目录、系统临时目录和原仓库散放文件。
4. 首次接入 pnpm 或配置变化时运行 `pnpm store path`，确认实际位置在 `pnpm_config_store_dir` 内。旧版或项目配置优先时，用 `pnpm install --store-dir "<工作区内的绝对路径>"` 等单次参数显式指定。仍不生效就先核对配置。不要用全局 `config set`。工具固定要求的 `node_modules` 等目录保留在任务工作树内。使用 npm、Yarn、pip、uv、Go、NuGet 时核实返回的缓存变量，其他工具按其支持的参数指定项目内目录。
5. 本地服务脚本用 `DEV_MGMT_DATA_DIR` 解析数据库和持久文件，用 `DEV_MGMT_LOG_DIR` 保存日志。传 `instance_id` 后，临时文件、服务数据和日志按实例、方案及服务分开。例如 `.dev-mgmt/local/data/instances/selection/local/orders/orders.db`。启动前核对现有实例和连接，不覆盖已配置的数据库地址，不因新默认值另建空库或移动旧库。不了解这些变量的程序需要显式传入数据目录、连接串或输出路径。远端服务沿用远端配置。
6. 导出报告、附件和压缩包时直接指定[工作区成果目录](acceptance.md#项目成果落盘)，自写脚本也一样。临时目录变量管不到脚本写死的绝对路径。核对实际输出，优先链接留存原件。[实验材料](experiments.md)可按主题和轮次保存，无须逐次登记。工作树回收不清理数据库，缓存清理不能连带删除成果、数据或日志。旧的外部文件按[补录规则](acceptance.md#旧成果补录)处理。

## 按需巡检

初始化时盘点目录并记录根目录非标准条目名称的摘要。轮换准备及任务完结预检查看 `audit`，默认只查工作区根及所涉工作树第一层。日常命令不扫描整个磁盘。

```sh
dev-mgmt workspace audit
dev-mgmt workspace audit --json '{"task":"1001","deep":true}'
```

- `new`、`existing` 仅表示该名称是否出现在根目录基准中。旧项目未建立基准或任务内的条目标为 `unverified`。路径和建议只供核对归属。检查调用方、脚本和既有引用，再向用户提出整理清单。没有自动删除、移动或改写引用。
- 深入检查按请求进入普通目录，略过链接、私密目录、管理目录与依赖缓存。工作树必须用 `task` 指定。检查最多 10,000 个条目、返回最多 200 项。看到 `truncated`、`skipped` 或 `warning` 需说明范围限制。判断真实环境要核查运行时路径和存储挂载。
- 旧项目需要建立基准或整理后需要替换基准时，由主会话核对并取得授权，传 `{"baseline":true,"confirm":true}`。基准位于 `.dev-mgmt/local/root-baseline.yaml`。梳理旧路径时先解决生成原因，不能凭扩展名直接清理。
