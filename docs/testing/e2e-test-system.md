# TiBridge CE 端到端测试体系

> 本文档对应当前分支的全部测试改动，可直接用作 GitHub Issue / PR 的说明底稿。

## 1. 背景与目标

TiBridge CE 是 MySQL / Oracle / SQL Server / PostgreSQL / TiDB 之间的结构与数据同步工具。上线推广前，最大的不确定性不是「功能能不能跑」，而是：

1. **测试是否真的在跑**：原先 `make test-web` / `make test-engine` 用硬编码 `-run` 白名单，新增用例不登记就永远不执行；
2. **断言是否足够强**：原先的冒烟只比较行数和几行取值，重复写入、丢行、单列截断都能通过；
3. **覆盖是否足够广**：类型、表结构、故障恢复、反向同步几乎没有系统化用例。

本分支的目标是建立一套**可重复、可扩展、能真正发现问题**的测试体系，而不是堆一批一次性脚本。

## 2. 总体设计：三层 + 两个矩阵

```
┌─────────────────────────────────────────────────────────────┐
│ 第 3 层：端到端（真库）                                      │
│   正向 4 条：MySQL/PG/MSSQL/Oracle → TiDB                    │
│   反向 3 条：TiDB → PostgreSQL / SQL Server / Oracle         │
│   故障面：强杀续跑、快照切点未提交事务、日志轮转、DDL 演进    │
├─────────────────────────────────────────────────────────────┤
│ 第 2 层：数据驱动矩阵（324 用例）+ 生成式合同（10,354 用例） │
│   类型矩阵 228 · 表结构矩阵 20 · 反向矩阵 76                 │
│   公开语料 236+ 表 → 10,354 条 runner contract + 24 专项变体 │
├─────────────────────────────────────────────────────────────┤
│ 第 1 层：单元测试                                            │
│   Engine 60 包 · Web 后端 5 包 · 前端 442 用例               │
└─────────────────────────────────────────────────────────────┘
```

设计原则：

- **数据与执行分离**：矩阵只描述「测什么」，执行器只负责「怎么跑」。新增类型/结构只改目录，不写新测试函数。
- **不变量断言**：不绑定引擎当前默认策略。例如 DDL 演进只断言「目标列数 ∈ {2,3} 且已确认的行不丢」，引擎策略变化时用例依然有效。
- **默认跳过、显式开启**：没有 `TIBRIDGE_E2E_LAB=1` 时全部 `t.Skip`，`go test ./...` 保持无外部依赖；实库用例必须显式开启。
- **不留假绿**：未接线的路由显式 `t.Skipf("not wired yet")`，并用目标版本断言证明「目标真的是 TiDB」。
- **每一层都能定位**：失败输出 `case_id`、源值、目标值、日志路径，而不是只有「失败了」。

## 3. 第 1 层：单元测试

### 3.1 Engine（Go）

- `make test-engine` / `make test-web` 从硬编码 `-run` 白名单改为 `go test ./...` 全跑；需要外部环境的用例用 `testing.Short()` 或环境变量隔离。
- 新增 24 个原本零测试的核心服务包用例：`pkg/api`、`applier`、`binlog-filter`、`chdelay`、`clock`、`cloudstorage`、`common`、`compression`、`config`、`encryption`、`etcd`、`fsutil`、`hash`、`httputil`、`integrity`、`liveness`、`logger`、`messaging`、`node`、`orchestrator`、`pdutil`、`redo`、`scheduler`、`security`。
- 新增 16 个 `externalsource` 方言包用例：`damengdsn`、`greenplum`、`oraclebidir`、`oracledatafile`、`oracleexport`、`oraclefingerprint`、`oraclelinks`、`oracleogg`、`oracleschema`、`oracleslice`、`runtimeguard`、`snapshotstatus`、`tablediff`、`tidbcdc`、`txnfile`、`watermark`，以及 `filter`、`retry`、`routing`、`sink/sqltarget`、`sink/writecounter`。

### 3.2 Web 后端（Go）

- `test-web` 改为 `./...`；新增 `web/backend/tests/test_discovery_guard_test.go`：
  - 守住 `test-web` 不被改回 `-run` 过滤；
  - 守住前端测试文件必须匹配 `node --test tests/*.test.mjs` 的 glob；
  - 用 `runtime.Caller` 定位仓库根，避免 `go test ./...` 下相对路径漂移。
- 修正需要真实 TiDB 的用例：改为非 MySQL 目标真跑（而不是 skip），并锁住 CE 的故障演练代理拒绝行为。
- 补齐 `missingMappedTargetTables`、`missingSQLServerTargets`、`sqlServerUnicodeTargetChecks`、`oracleSQLServerNumericCheck` 的错误分支（sqlmock）。

### 3.3 前端（Vue + node:test）

- 新增 17 个 `.test.mjs`，覆盖 api client、app shell、compare 页三态、组件脚本、intelligent sync、runtime policy、recovery progress、任务列表三态、路由请求、工具函数边界等。
- 前端用例从 167 增至 442，全部通过。

## 4. 第 2 层：数据驱动矩阵（324 用例）

### 4.1 类型矩阵 `engine/tests/ce/e2e/matrix_cases.go`

| 源 | 类型数 | 代表类型 |
| --- | --- | --- |
| Oracle | 19 | NUMBER(1/5/10/18/38)、NUMBER(18,5)/(38,10)、VARCHAR2/NVARCHAR2/CHAR、DATE/TIMESTAMP/TIMESTAMPTZ、RAW/CLOB/BLOB |
| SQL Server | 23 | tinyint/smallint/int/bigint/bit、decimal(18,5)/(38,10)、money/float、char/varchar/nvarchar(max)、date/datetime2/datetimeoffset/time、binary/varbinary、uniqueidentifier |
| PostgreSQL | 18 | smallint/integer/bigint/boolean、numeric(18,5)/(38,10)、real/double、char/varchar/text、bytea/jsonb/uuid、date/timestamp/timestamptz/time |

每类带边界值：NULL、正负极值、负数、空串、中文、emoji、时区、NaN/Infinity 等，共 **228 个用例**。

### 4.2 表结构矩阵 `matrix_schema.go`（20 种）

- 主键：单列、双列复合、三列复合；
- 键与索引：第二唯一键、多列唯一键、二级索引、多索引；
- 列属性：NOT NULL + 字面默认值、`CURRENT_TIMESTAMP` 默认、注释、全可空；
- 规模与标识符：50/200 列宽表、64 字符长标识符、混合大小写、无符号整数、`DECIMAL(x,0)`、utf8mb4；
- 必须被拒绝：无主键、第二个唯一键（断言明确报错，不能静默）。

### 4.3 反向矩阵 `matrix_reverse.go`（76 用例）

TiDB → PostgreSQL / Oracle / SQL Server，按 `COMPATIBILITY.md` 的「预建空表」契约，源列与目标列成对定义：

- PG：`INT/BIGINT/VARCHAR/DECIMAL(18,5)/VARBINARY→BYTEA/DATE/DATETIME(6)→TIMESTAMP(6)`
- Oracle：`BIGINT→NUMBER(10,0)`、`DECIMAL(18,5)→NUMBER(18,5)`、`VARCHAR→VARCHAR2(32 CHAR)`、`VARBINARY→RAW(8)`、日期时间
- SQL Server：`INT/BIGINT/DECIMAL(12,2)/NVARCHAR(64)/VARBINARY(16)/DATETIME2(7)`

### 4.4 目录自检

`TestTypeMatrixCatalogue` 不依赖任何数据库，校验：

- 所有 case ID 唯一；
- 每类 DDL 非空、每类至少一个边界值；
- `MatrixCaseCount()` 与实际枚举数一致；
- `TIBRIDGE_E2E_MATRIX_OUT=<csv>` 时导出可执行清单，供实库执行器消费。

## 5. 第 3 层：端到端（真库）

### 5.1 正向 4 条（已实库验证）

| 路由 | 结果 | 关键点 |
| --- | --- | --- |
| MySQL → TiDB | PASS 33s | InnoDB + ROW binlog + 一致快照 |
| PostgreSQL → TiDB | PASS 24.6s | pgoutput + 复制槽；pgx 驱动名修正 |
| SQL Server → TiDB | PASS 96.8s | CDC；**引擎自己启用 CDC**（覆盖 14258 竞态修复路径） |
| Oracle → TiDB | PASS 142.7s | LogMiner + Flashback + 固定 SCN；`sync-cmp` 行级核对 |

每条都覆盖：1024 行全量 → 增量 INSERT/UPDATE/DELETE → 停采/重启追平 → 目标制造缺失与错值 → 比对检出 → 修复 → 独立复验，最终逐行一致。

### 5.2 反向 3 条（已实库验证并合入）

| 路由 | 结果 | 目标版本 |
| --- | --- | --- |
| TiDB → PostgreSQL | ✅ PASS 35.7s | PostgreSQL 16.16 |
| TiDB → SQL Server | ✅ PASS 50.9s | SQL Server 2022 16.0.4335.5 |
| TiDB → Oracle | ✅ PASS 77.4s | Oracle AI Database 26ai Free 23.26.4.0.0 |

反向采用「真 PD+TiKV+TiDB 源 + 固定快照 TSO + 原生 changefeed」，目标预建空表，增量 UPDATE/DELETE/INSERT 三探针收敛后逐行比对；与正向共用同一套一致性断言（`AssertConsistent`）。Oracle 的标识符折叠为大写，源查询用 `AS ID/AS NOTE` 对齐列名。

### 5.3 故障场景

- `--crash-restart`：采集进程 SIGKILL 后，checkpoint 是否真正接续、有无重复/丢行；
- `--open-transaction`：快照切点前未提交事务的可见性（只应用一次）；
- `--lose-pg-wal`：复制槽 WAL 被回收时明确报错，不能静默丢数据；
- DDL 演进：同步中源端 `ALTER TABLE ADD COLUMN`，目标必须跟上或明确停采；
- 目标断连：断连期间检查点/目标行不得移动，恢复后同进程追平。

### 5.4 测试基础设施

- **协议级就绪**：`Compose.Up` 不再依赖 `docker compose --wait`（podman-compose 不支持），改为 `mysqladmin ping` / `pg_isready` / `sqlcmd SELECT 1` / `healthcheck.sh` / 经 mysql 客户端连 TiDB 4000；未知服务直接报错，避免静默通过。
- **真实 TiDB sink**：正向路由写入 TiDB 4000，并用 `SELECT VERSION()` 断言目标确实是 TiDB，堵死「写 MySQL 冒充 TiDB」的假绿。
- **方言化**：`buildDialectCommand` 按 `mysql/pg/mssql/oracle` 组装 applier，flag 只写一处；新增源必须显式加入白名单，否则 skip。
- **标识符约束**：Oracle 30 字节限制使用 `ora_<8hex>` 短名；并行子测试用 `crypto/rand` 避免碰撞。
- **报告落盘**：每个场景写 `<results>/<name>.json`，含退出码、源/目标版本、二进制 SHA256、逐行比对摘要。

### 5.5 生成式端到端用例（公开表结构语料 + 外部 contract）

`engine/tests/ce/e2e/corpus/` 把「表结构语料」与「执行器」分离：语料侧只产出 JSON 清单，执行器不因新增用例而改代码。

- **语料来源**（均带 license/url/sha256，见 `sources.json`）：Chinook、Sakila、Pagila、Northwind、Employees、WordPress、AdventureWorks、MediaWiki、Oracle HR/OE/SH/CO，以及 apache/flink-cdc 的测试 DDL（Apache-2.0）。AdventureWorks 等仅选 permissive 许可；无主键/保留字/无 TiDB 映射的表在 `expected_unsupported` 中标注原因，不静默跳过。
- **规模口径**：236+ 表 / 1,692+ 列 / 47 源；`matrix.csv` 75,142 条目录；可执行正向 contract **10,354 条**（mysql 4,034 / mssql 3,270 / oracle 1,940 / pg 1,110）；另有 `all-forward-with-crash-ddl.json.gz` 10,378 条（含 24 条 crash/DDL 专项）。`verify_corpus.py` 校验 case_id 唯一、必需字段齐全、且都在目录内。
- **contract 字段**：`case_id/source/target/table/source_ddl/target_ddl/setup_sql/incremental_sql/probe_query/probe_expect/query/columns/expected_rows`；专项扩展 `kill_after_rows`、`ddl_after_snapshot`、`ddl_expect_stop`、`pre_ddl_query/pre_ddl_columns`。`expected_rows=0` 表示真实空快照。
- **执行器 `matrix_external_test.go`**（`TIBRIDGE_E2E_CASES=<json>` 开启）：
  - 容器只起一次，每 case 独立 DB/schema（mssql 单库多 schema；oracle 每 case 独立 PDB owner），结束后清理 capture instance / CDC / 用户 / 库；
  - 四源统一走 `cdc-source <dialect> sync` 到真实 TiDB，`waitRows` 等快照、`waitUntil` 等增量探针，最后逐行 `AssertConsistent`（oracle 无 Go 客户端，走 `oracle sync-cmp`）；
  - `kill_after_rows`：快照达到行数后 SIGKILL，再用同名 applier 从 checkpoint 续跑，最终逐行比对证明不丢不重；
  - `ddl_after_snapshot` + `ddl_expect_stop`：源端加列后断言 capture 明确停采（`schema_drift=block`），并用 `pre_ddl_query` 校验 DDL 前的行未被静默改坏；
  - 每 case 写 `result.json`，每批写 `summary.json`/`summary.csv`（case_id/source/result/duration/error）。
- **运行**：`cd engine/tests/ce/e2e/corpus && ./run-corpus.sh --limit 1000`；`--file all-forward.json.gz`、`--source`、`--kind`、`--results` 用于分批。

## 6. 构建接入与 CI

- `make test-web`：`go test ./... -count=1`（不再有 `-run` 白名单）。
- `make test-engine`：保留原有分组，但新增包已登记；后续目标同样收敛到 `./...`。
- 实库用例默认跳过，CI 可只跑单元与矩阵自检；如需跑实库，设置 `TIBRIDGE_E2E_LAB=1` 与 compose 环境。
- 新增 `TestTypeMatrixCatalogue` 在无容器环境即可运行，保证矩阵目录本身不会腐化。

## 7. 验证结果（Go 1.26.8 / Node 22）

| 层 | 结果 |
| --- | --- |
| 前端 `npm test` | **442 pass / 0 fail** |
| 后端 `go test -short ./...` | **5 包全 ok** |
| Engine `go test -short ./pkg/...` | **60 包全 ok** |
| 矩阵自检 | 3 源 / 60 类型 / 324 用例 |
| 生成式语料自检 | **75,142** 目录 / **10,354** 可执行 contract / pilot **1,000**（待 231 实跑） |
| 正向端到端 | **4/4 实库通过** |
| 反向端到端 | **3/3 实库通过**（PG 35.7s、SQL Server 50.9s、Oracle 77.4s） |

## 8. 已知限制

- Oracle / SQL Server 正向路由通过 `compose exec`（sqlplus / sqlcmd）建 fixture，不依赖 godror/cgo；Oracle 行级核对走 `cdc-source oracle sync-cmp`（exit 0 = 源目标逐行一致）。
- TLS `verify-full` 拒绝未移植（需要 openssl 夹具），报告中以 `tls_gap` 显式记录。
- `TestPDClusterIdentityTLS`、`parallelsnapshot/TestRunObjectsSmallObjectsBeforeALargeOne` 为既有偶发用例，非本次引入。
- 容器内 `/etc/hosts` 为空或只有 `::1` 时 `localhost` 不可解析，会导致 compose/Vite 挂起；需确保 `127.0.0.1 localhost`。

## 9. 后续路线

1. 反向 3 条已全部实库跑通；生成式 contract 目前覆盖正向 4 源，反向（TiDB→PG/MSSQL/Oracle）先用 76 条矩阵守住，后续按同一 contract 扩到万级；
2. 生成式 10,354 条在 231 上分批执行，按 `summary.csv` 的 `case_id` 归因到生成器或产品；oracle 采用每 case 独立 PDB 用户 + LogMiner，耗时单独排期；
3. `test-engine` 收敛到 `./...`，并补齐剩余的集成用例隔离；
4. 把实库矩阵纳入夜间 CI（231 或专用 runner）。

## 10. 变更清单与 PR 基线

**PR 基线是上游 `main` 与 fork `main` 共同的 HEAD `c26ed69`（作者 fuyue，内容是 MySQL 5.7 一致性快照与 resync 修复）。** 两条 main 都已包含该提交，因此 PR 范围是 `c26ed69..HEAD`，可以直接向上游 `motease/tibridge-ce` 提交。

- `c26ed69..HEAD`：**47 个 commit，159 个文件，+215,049 / −11**（以 `git diff --stat c26ed69..HEAD` 为准）；其中绝大部分是生成式语料（`cases.jsonl.gz`、`matrix.csv`、`all-forward*.json.gz`、公开 DDL），代码与文档比例很小；
- 其中**业务源码只有 1 处**：`web/frontend/src/components/SyncPanel.vue` 12 行（见 10.1），其余为测试、Makefile、文档；
- `c26ed69` 本身是**已在 main 上的产品提交**，不属于本 PR 的改动；
- 服务端产品修复拆在独立分支 `fix/mssql-cdc-enable-retry`（SQL Server CDC 14258 重试）。

### 10.1 附带的前端时序修复

测试过程中发现并修复了一个用户可见的时序 bug：compare 页的统计卡与搜索框在任务列表读完之前就渲染，慢网络下会显示「四个数字全是 `—`」或「只有搜索框没有卡片」。

- 改动：`SyncPanel.vue` 两处 `v-if` 增加 `tasksLoaded` 门控，并删除门控后不可达的四个三元；12 行。
- 测试：`web/frontend/tests/compare-stats-loading.test.mjs` 7 例，回退源码会红。
- 该修复与测试体系的其余部分相互独立；如希望测试 PR 保持「零源码改动」，可以把这一个 commit（`0108a1a`）单独拆成前端修复 PR。
