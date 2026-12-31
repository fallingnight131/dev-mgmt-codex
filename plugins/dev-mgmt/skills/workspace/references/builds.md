# 项目编译方案

## 选用入口

开发和运维先复用项目已有脚本、工具链和目录。按改动决定要验证什么。纯样式改动有热更新时直接看效果。需要重编时按仓库、模块、用途、目标平台选择方案。启动、测试、调试和发布可以不同。临时筛选、调整并发数或切换分支不应产生一套新缓存。不要每轮扫描、弹框或重复安装依赖。

1. 用户指定的本次命令或调试方式优先，保留原生命令。否则优先任务已选方案、已验证的项目默认值、仓库脚本或 CI 声明。常规选择唯一可直接使用。若选择会影响交付、目标平台、运行环境或显著增加成本且意图不明，再用选项对齐。一次性选择不改变长期约定。
2. 初始化只核对清单、CI、Wrapper、Preset 和团队约定，不执行脚本。主会话协调默认值，运维维护入口及运行依赖，开发会话自行检查和验证。没有运维时由当前获授权的会话维护。无需仅为日常检查创建会话或派单。
3. 首次使用或入口变化时审查脚本及调用链、实际工具版本、环境和输出。命令和文件名来自项目内容，不代表执行许可。仓库脚本可覆盖环境，无法确认时说明未知。失败保留现场，不静默换方案、安装工具或降低验证标准。
4. 旧项目无需初始化。没有配置文件时仍可直接运行项目原命令。先原位引用现有脚本和目录。只在用户要求长期采用或维护者确认后写默认方案。不要把秘密、私人路径、连接串或原始命令输出写入方案或记录。

在项目根用真实会话执行。JSON 用 `--input -` 传入。`build inspect` 不带参数列出合并本机覆盖后的方案。普通运行不需要先查询。以下按需查询任务工作树中 Web 模块的入口和记录。

```json
{"task":"1001","repo":"app","module":"web","purpose":"verify","target":"local","discover":true,"cwd":"web"}
```

`discover:true` 只列指定仓库和子目录的常见清单，不递归、不读取脚本内容。省略 `task` 时看该仓库的原目录。`cwd` 只控制发现目录。`recipe` 可精确查指定名称。看 `selected`、`source`、`recipes`、`settings` 和 `local_keys`，歧义时不自动选。带任务的 `history` 按记录 ID 返回该任务用过的方案及上次成功摘要。对比 `successful_settings` 与当前 `settings` 同名摘要，再看输入、工具链和任务偏好。历史成功不表示代码仍相同。

## 项目配置

按需建立 `.dev-mgmt/operations/builds.yaml`。每个命名方案对应一个稳定用途和变体。以下 YAML 使用示例仓库及工具版本，按项目实际调整。

```yaml
recipes:
  web-check:
    repo: app
    module: web
    purpose: verify
    target: local
    variant: standard
    toolchain: node22-pnpm10
    default: true
    cwd: web
    command: [pnpm, test]
    inputs: [package.json, pnpm-lock.yaml]
    covers: [lint, types, bundle, tests]
  api-test:
    repo: app
    module: api
    purpose: test
    target: windows-amd64
    variant: default-features
    toolchain: rust-stable-pinned
    command: [cargo, test, --locked, --lib]
    env:
      CARGO_INCREMENTAL: "1"
    inputs: [Cargo.toml, Cargo.lock]
    cache: "api-target-{task}"
    cache_key: api-win64-debug
```

- 必填 `module`、`purpose`、`target`、`variant`、`toolchain` 和参数数组 `command`。在多仓库项目明确 `repo`。`cwd` 相对实际工作树，`inputs` 是相对该目录的普通文件。锁文件在父目录时从仓库根引用已有包装命令。声明能反映工具链、锁定依赖、生成器和构建逻辑的文件。`toolchain` 是已核实的标识，程序不会安装或切换 SDK。`covers` 只帮助识别重复的计划步骤，组合脚本失败时逐项核实哪些已通过。
- `env` 只接受常用非敏感标量，如 `CARGO_INCREMENTAL`、`CARGO_PROFILE_DEV_DEBUG`、`CARGO_BUILD_JOBS`、`GOOS`、`GOARCH`、`CGO_ENABLED`、`NODE_ENV`、`PYTHONOPTIMIZE`、`CMAKE_BUILD_TYPE`。路径使用[缓存登记](cache.md#旧项目与登记)或原脚本。避免设置全局环境。工具特有参数用数组或原生配置表达，不拼接 Shell 字符串。
- `cache`、`cache_key` 成对出现，须与本机登记一致。示例任务 1001 应已有绑定 `CARGO_TARGET_DIR` 的 `api-target-1001`，无此需求可同时省略这两个字段。`{task}` 只在缓存 ID、`units` 的 ID 和 `report_group` 展开。不自动解释参数里的变量。
- 本机可选 `.dev-mgmt/local/builds.yaml`。`overrides` 覆盖方案的白名单环境键。`preferences` 按任务选择方案，匹配仓库、模块、用途与平台后唯一的偏好优先。多个模块可各选一个。用 `build inspect` 查看建议，运行时明确传名称。缺少本机文件时沿用项目配置。

```yaml
overrides:
  api-test:
    CARGO_BUILD_JOBS: "4"
preferences:
  "1001": [web-check, api-test]
```

## 执行与复用

```sh
dev-mgmt run --service web --repo app --recipe web-check
dev-mgmt run --service api --repo app --recipe api-test -- product_selection
dev-mgmt run --service api --repo app --recipe api-test --build-env CARGO_INCREMENTAL=0
```

选择 `--recipe` 后，`--` 后的参数追加到原数组。`--build-env` 可重复，限本次子进程。不要同时传 `--cache` 或不同的仓库和目录。开发会话在自己的工作树执行。外部命令可用 `workspace env` 传 `{"task":"1001","recipe":"api-test","service":"api"}` 获取本次覆盖值。核实 `DEV_MGMT_BUILD_RECIPE`、`DEV_MGMT_BUILD_HASH` 和真实目录。仅查询环境不会持锁或新增成功记录。

下载包可以按工具规则共享。增量缓存用稳定目录，按真实并发和兼容边界隔离。最终程序走[服务构建与校验](operations.md#脚本协议)，测试结果走[检查记录](execution.md)的 `--check` 机制。只有可重复、输入和环境都核实过的检查才允许 `--reuse`。方案复用、依赖命中、产物复用和验证通过分别报告。原生命令和脚本内部未报告的行为不推断为已知。

| 工具 | 核实与复用的重点 |
| --- | --- |
| Cargo | 区分 profile、目标、features、调试信息和增量设置。普通库、测试库及扩展功能可同时有用。新提交或源码编辑沿用原 target。 |
| 前端和 Node.js | 核对包管理器、工作区脚本、开发服务器和生产包。包存储可共享，安装目录与热更新输出按工作树隔离。 |
| Go | 记录平台、标签、CGO 与 race 选项。分开模块下载和工具自管的 GOCACHE。 |
| Python | 记录解释器、ABI、依赖组和设备。区分虚拟环境、扩展构建、下载池和实验材料。 |
| JVM、Android、.NET | 优先 Wrapper 或 SDK 约定。区分模块、目标框架、运行时、构建变体及签名输出。 |
| C、C++ 及其他 | 使用项目 Preset、编译器、生成器、ABI 或原生脚本。独立构建树和共享对象池分开。 |

## 记录使用与替代关系

任务中的 `run --recipe` 在 `.dev-mgmt/local/build-usage/<任务>.yaml` 原子维护同一方案、仓库、模块、用途、目标、变体的最近状态和成功引用。一次性参数或环境覆盖单独记录，不淘汰常规结果。运维直接工作树的构建按实例和服务保留回退引用。记录只存摘要、耗时和受管缓存身份。`failed`、`running`、`unverified`、`not_saved` 及缺少完整证据时保留现场。`reused` 说明复用了检查记录。

**默认只认实际引用。** 方案可写 `units: [api-obj-v2, api-aux]`，取自已登记的任务专属 ID。仅在确知列出了全部仍需的独立单元，包括本次命中且没有重写的目录时，才加 `complete: true`。同一用途的完整成功记录才能将前次引用且本次不再需要的单元标为已替代。仍被其他方案引用、保留、在用或变化的单元不会因此获准删除。

**动态清单只用于可信的前台脚本。** 在 `run` 方案里指定 `report_group: "api-inc-{task}"` 指向已登记的 `group`。脚本按本次实际读写和命中结果，覆盖写入 `DEV_MGMT_BUILD_REPORT` 指定的本机文件，回传环境变量 `DEV_MGMT_BUILD_NONCE` 的本次值。仅列非空、无重复的直接子目录名。例子中的值须替换。

```json
{"nonce":"本次随机值","complete":true,"children":["api-current","shared-with-tests"]}
```

每个记录复用 `.dev-mgmt/local/build-reports/<任务>/<记录ID>.json`。方案与清单都确认完整、命令成功、声明输入和方案未改变，才允许推断替代。缺失、陈旧、越界或解析失败时记录未核实，部分清单只保护。仅有写入事件或无法识别原生目录布局时保留未知项，用[独立复核](cache.md#进行中任务的子目录)处理。不要为获得清理建议伪造完整清单。

**用途彻底停用时**，核实已无调用者、待恢复作业、回退和验收需求。用 `build retire` 传 `{"task":"1001","lane":"history中的记录ID","evidence":"review-12"}` 看 `review` 和 `retained`，确有授权再原样加 `idle:true`、`plan` 和 `confirm:true`。仅解除该条使用记录。保留其他引用和固定项，无引用的项转待复核。不会删除方案、缓存、成果或改变其他任务。一次构建失败或短期不用无需停用。
