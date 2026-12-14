<!-- Copyright 2026 TenSafe, Inc. -->

# TiBridge CE 端到端测试（Go）

本目录是 `engine/tests/ce` 与 `web/tests/ce` 下 **全部 Python 冒烟脚本的 Go 替代**。Python 脚本保留为场景参考，不再新增。

## 为什么要有这一套

Python 的 `smoke.py` 证明了「同步能跑完」：等行数、杀进程、修漂移、再复验。它**没有**证明目标端和源端逐行一致——重复写入、丢行、单列截断都能通过。

本目录补上这一半，并把「跑完」升级成「跑对」。

## 场景清单

### 一致性断言（纯函数，无外部依赖）

| 文件 | 覆盖 |
| --- | --- |
| `consistency.go` | 逐行比对（`AssertConsistent`）、重启后重复键（`AssertNoDuplicateKeys`）、位点回退（`AssertMonotonicCheckpoint`） |
| `consistency_test.go` | 上述 10 个用例：正常 / 丢行 / 多行 / 改值 / 列不匹配 / 源重复键 / 目标重复键 / 位点回退 / 位点平坦 / 空序列 |

### 失败场景（需要 lab）

| 文件 | 移植自 | 覆盖的失败面 |
| --- | --- | --- |
| `types_boundary_test.go` | `ordinary-tables/smoke.py` | `COMPATIBILITY.md` 每种类型的**边界值**往返（INT 极值 / DECIMAL(18,5) / VARBINARY / DATETIME(6) / JSON） |
| `ddl_evolution_test.go` | 新增 | 同步中源端 `ALTER TABLE ADD COLUMN`：目标要么跟上要么停采，**不能静默分叉** |
| `reconnect_test.go` | `ordinary-tables/smoke.py --crash-restart` | `SIGKILL` 后恢复：目标逐行等于源端、无重复键、位点不回退 |
| `web_lifecycle_test.go` | `web/tests/ce/mysql_tidb_smoke.py` | Web → 引擎：登录、建任务、start/pause/resume 状态契约 |

### 冒烟（需要 lab，按路由参数化）

> **当前实现状态（重要）**：以下路由表是**目标覆盖**，不是已接线状态。当前 Go 实现只把 `SyncOrdinaryTable` 接到了 `cdc-source mysql sync` 与 MySQL 协议 sink；`mysql-tidb`/`pg-tidb`/`oracle-tidb`/`mssql-tidb` 的**源方言与真实 TiDB 4000 sink 尚未接线**（实际仍写 MySQL 服务）。`Compose.Up` 依赖 `docker compose --wait`，podman-compose 不支持，需要协议级就绪等待。这两项基础设施修复中，完成前不要把本表当作已验证覆盖。

| 文件 | 移植自 | 覆盖 |
| --- | --- | --- |
| `smoke_ordinary_test.go` | `ordinary-tables/smoke.py` | 目标：5 条路由（MySQL→TiDB、PG→MySQL、PG→TiDB、Oracle→TiDB、SQL Server→TiDB）：1024 行基线 + DML + 逐行一致（**当前仅 MySQL→MySQL 可用**） |
| `smoke_tidb_source_test.go` | `tidb-source/smoke.py` | TiDB 作源 → MySQL sink：全量 + 增量 + 逐行一致 |
| `smoke_tls_disconnect_test.go` | `ordinary-tables/pg_mysql_network_tls.py` | 目标断连：断连期间检查点/目标行不得移动，恢复后**同一进程**追平 |
| `smoke_web_test.go` | `web/tests/ce/mysql_tidb_smoke.py` | Web 全生命周期：建任务、全量、增量、暂停/恢复、漂移检测、修复、复验 |

### 基础设施

| 文件 | 作用 |
| --- | --- |
| `lab.go` | `Lab`：环境变量解析、loopback 端口、MySQL 客户端、逐行快照、报告落盘 |
| `compose.go` | `Compose`：`docker compose` 项目生命周期、`Up`/`Down`/`Port`、TiDB 源同步、PG applier、目标代理 |
| `runner.go` | `cdc-source mysql sync` 执行器 |
| `http_client.go` | Web API 客户端（登录、任务 CRUD、状态轮询） |
| `report.go` | 报告 JSON 序列化 |

### 类型矩阵（数据驱动）

| 文件 | 作用 |
| --- | --- |
| `matrix_cases.go` | 类型矩阵目录：Oracle 19 类、SQL Server 23 类、PostgreSQL 18 类，每类带边界值（NULL、极值、负值、空串、中文、emoji、时区、NaN 等），共 **60 类型 / 228 用例** |
| `matrix_schema.go` | **表结构矩阵**：单/复合主键、唯一键、二级索引、默认值、注释、宽表（50/200 列）、长标识符、大小写、无符号整数、以及必须被拒绝的「无主键/第二唯一键」等，共 **20 种结构** |
| `matrix_reverse.go` | **反向矩阵（TiDB → PostgreSQL / Oracle / SQL Server）**：源列与预建目标列的成对定义 + 边界值，共 **76 用例** |
| `matrix_cases_test.go` | 三个目录的自检：ID 唯一、DDL 非空、每类至少一个边界值；`TIBRIDGE_E2E_MATRIX_OUT=<csv>` 时导出可执行清单。合计 **324 用例** |

矩阵用例的执行由各源/目标适配器消费同一份目录：建表 → 每行一个边界值 → 同步 → 目标逐行比对。新增类型或结构只改目录，不写新测试函数。

```bash
go test -tags tibridge_ce ./tests/ce/e2e -run TestTypeMatrixCatalogue -v
TIBRIDGE_E2E_MATRIX_OUT=matrix_cases.csv go test -tags tibridge_ce ./tests/ce/e2e -run TestTypeMatrixCatalogue
```

## 运行

```bash
# 1. 构建二进制
make ce_tables          # -> engine/bin/ce/cdc-source
make web                # -> web/dist/tibridge-web

# 2. 起隔离实验环境（只绑定 127.0.0.1）
export CE_LAB_PASSWORD="$(openssl rand -hex 16 | sed 's/^/Ce!/')"
project="tibridge-ce-e2e-$(openssl rand -hex 8)"
export TIBRIDGE_E2E_LAB=1
export TIBRIDGE_E2E_BINARY="$PWD/bin/ce/cdc-source"
export TIBRIDGE_E2E_WEB="$PWD/../web/dist/tibridge-web"
export TIBRIDGE_E2E_ENGINE_DIR="$PWD/bin/ce"
export TIBRIDGE_E2E_PROJECT="$project"

# 3. 只跑纯函数断言（无需 docker）
go test -tags tibridge_ce ./tests/ce/e2e -run 'TestAssert'

# 4. 跑全部场景（会起 compose 服务）
go test -tags tibridge_ce -timeout 120m ./tests/ce/e2e -v

# 5. 清理
docker compose -p "$project" -f tests/ce/ordinary-tables/compose.yaml --profile '*' down -v
```

## 设计约束

- **默认跳过**：不设 `TIBRIDGE_E2E_LAB=1` 时全部 `t.Skip`，`go test ./...` 保持无外部依赖。
- **每个场景独立命名**：表名/schema 带纳秒后缀，并发跑不互相干扰。
- **断言的是不变量不是分支**：例如 DDL 场景只断言「目标列数 ∈ {2,3} 且已确认的行不丢」，不绑定引擎当前默认策略。
- **报告落盘**：每个场景写 `<results>/<name>.json`，含退出码、日志路径、逐行比对摘要。
- **不直连 231**：本套用 compose 起的本机服务；231 上的真实 Oracle/SQL Server 由 `mac-ds-flash-v4-1` 用同一套断言驱动。

## 已知限制

- **编译验证**：已在完整 Go 1.26.8 上执行 `go vet -tags tibridge_ce ./tests/ce/e2e`（零输出、exit 0）与 `go test -tags tibridge_ce ./tests/ce/e2e -run TestAssert`（10/10 通过）。注意 `/usr/local/go` 可能是残缺安装，请用完整工具链（如 `/opt/go1.26.8`）。
- **容器内 `localhost` 解析**：部分容器 `/etc/hosts` 为空或只有 `::1 localhost`，`localhost` 会被解析到连不上的 IPv6 地址，导致 `docker compose` / Vite 等挂死；先确认 `getent hosts localhost` 同时有 `127.0.0.1 localhost`，没有就补上。
- `smoke_ordinary_test.go` 的 Oracle / SQL Server 路由**尚未实现**：本套只带 MySQL 协议客户端，这两条路由会以 `t.Skip` 明确跳过。启用前需补 `godror` / `mssql` 驱动与方言化的 fixture 建表。
- `smoke_tls_disconnect_test.go` 只移植了断连一半；`verify-full` 证书拒绝需要 openssl 夹具，报告中以 `tls_gap` 字段显式记录，未静默丢弃。
- `smoke_web_test.go` 依赖 Web 二进制的环境变量名（`DBNGINX_WEB_TICDC_BINARY` / `DBNGINX_WEB_TICDC_DATA_DIR` / `INITIAL_ADMIN_*`）与 `deploy/docker/docker-compose.yaml` 一致；若改名需同步。
