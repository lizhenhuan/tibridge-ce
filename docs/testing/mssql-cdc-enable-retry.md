# 修复：SQL Server CDC 启用的 Agent 启动竞态（错误 14258）

> 本文档对应当前分支的修复，可直接用作 GitHub Issue / PR 的说明底稿。

## 1. 问题现象

在全新的 SQL Server 2022 实例上，让 TiBridge 自己启用 Change Data Capture（CDC）时，`cdc-source mssql sync` 会立即退出：

```
EXEC sys.sp_cdc_enable_table ...
Msg 22832/22836, Level 16, State 1
14258: Cannot perform this operation while SQLServerAgent is starting
```

- 工具**不重试**，任务直接失败；
- 错误被包装成：

```
cannot enable Change Data Capture on dbo.orders, which needs db_owner
```

**把瞬时的 Agent 启动竞态误报成权限问题**，把运维带偏。

## 2. 影响

- 首次部署、SQL Server Agent 重启、故障切换后启动任务时触发；
- 不丢数据（任务没起来），但**任务起不来**，且错误信息误导；
- 优先级：**P1**（功能失败、可重启恢复、非数据错误）。

## 3. 根因

两个独立缺陷叠加：

1. `engine/pkg/externalsource/mssqlcdc/setup.go` 对 `sys.sp_cdc_enable_table` **只执行一次**，任何错误都直接 `WrapError(ErrExternalSourceCapture, ..., "needs db_owner")`；
2. `engine/pkg/externalsource/mssqlcdc/source.go` 的 `ClassifyError` 把 `22832/22836` 归为 `ErrExternalSourceInvalidConfig`（fatal），**没有 14258 特判**。

SQL Server 的 Agent 服务即使在 `sys.dm_server_services` 中显示 `Running`，也可能尚未完成 capture job 的初始化；此时 `sp_cdc_enable_table` 会返回 14258（外层常表现为 22832/22836）。

**为什么旧用例没发现**：原有冒烟脚本在测试里**自己先启用了 CDC**，绕过了产品「自己启用」的路径。

## 4. 修复设计

### 4.1 瞬时错误判定：按错误号，不按消息文本

```go
func IsCDCEnableTransient(err error) bool {
	var serverErr mssql.Error
	if !errors.As(err, &serverErr) {
		return false
	}
	switch serverErr.Number {
	case 14258, 22832, 22836:
		return true
	}
	return false
}
```

- `14258` 是「SQLServerAgent 正在启动」的专用错误号；
- `22832/22836` 是 CDC 过程的通用号，外层会携带 14258 语义，**按错误号判定**；
- **不使用消息子串**，因此中文/日文语言包或微软改文案都不会让重试失效；
- 22832/22836 若并非 Agent 原因，会重试约 60s 后失败，但**每次重试都记录原始错误**，耗尽后仍保留原始 mssql 错误号，可查 KB。

### 4.2 退避重试

```go
var cdcEnableRetryDelays = []time.Duration{
	2s, 4s, 8s, 16s, 30s,  // 累计 60s
}
```

- 覆盖冷启动；
- 变量可注入，单测替换为毫秒，不拖测试时间；
- 三个分支明确：
  1. `ctx` 取消优先，返回 `ctx.Err()`；
  2. 非瞬时错误**立即返回**（权限错误不浪费 60s）；
  3. 重试耗尽后返回可运维错误，并用 `%w` 保留原始错误。

### 4.3 耗尽后的错误语义

```
SQL Server Agent did not accept the CDC enable within 60s;
check that the SQL Server Agent service is running (sys.dm_server_services) and retry: <原始 14258 错误>
```

- 明确下一步动作（检查 Agent 服务）；
- 保留原始错误号；
- 权限类错误（229/262/300…）仍然立即失败，并保留 `needs db_owner` 文案。

### 4.4 覆盖两条启用路径

- 初始启用：`EnsureCaptureNamed`（`setup.go`）；
- `ALTER TABLE ... ADD COLUMN` 后的新 capture instance：`followAdd`（`addcol.go`）。

`ClassifyError` 在分类前先判断瞬时错误，保证耗尽后的错误**保持可重试**，不会被误判为 fatal config。

## 5. 测试

`engine/pkg/externalsource/mssqlcdc/enable_retry_test.go`（sqlmock）：

| 测试 | 锁住的行为 |
| --- | --- |
| `TestIsCDCEnableTransient` | 14258 / 22836 / 22832 为瞬时；22837 / 229 / 4060 / nil 为非瞬时 |
| `TestExecCDCEnableRidesOutTheAgentStartupWindow` | 第一次 14258、第二次成功；断言无错误 |
| `TestExecCDCEnableReportsTheAgentAfterExhaustion` | 耗尽后错误含「Agent service is running」，且 `IsCDCEnableTransient(wrapped) == true` |
| `TestExecCDCEnableStopsOnPermissionErrors` | 229 立即失败，只执行一次 |

新增端到端回归用例（在测试分支）：

`engine/tests/ce/e2e/mssql_cdc_enable_test.go::TestMSSQLToolEnablesCDCWithoutPreEnable`

- **不预启用 CDC**，让引擎自己启用；
- 只等 SQL Server 能查询，不等 capture job 可创建——这正是要覆盖的窗口；
- 默认 `TIBRIDGE_E2E_LAB=1` 才跑。

## 6. 验证

### 6.1 231 真库（fresh 容器）

| 版本 | 结果 | capture.log 中 14258 次数 |
| --- | --- | --- |
| 修复前 | 失败 | 1（立即退出） |
| `95435d7`（初版） | PASS 106.6s | **0（没撞到窗口，不能证明重试）** |
| `3e388d5`（当前） | **PASS 85.4s** | **3 次 → 重试成功** |

`3e388d5` 关键日志：

```
... 14258 ... (retrying)
[INFO] "mssql applier enabled Change Data Capture on a table" [table=dbo.orders]
```

结果：快照 1024 行 + 增量 UPDATE/INSERT 落到 TiDB；`result.json` 记录 `engine enabled Change Data Capture itself (no pre-enable)`。

证据目录：`/data/tibridge-e2e/labs/go_3e_1797230220/mssql-cdc-enable/`。

### 6.2 单元测试

```
go test -tags tibridge_ce ./pkg/externalsource/...   # 全部 ok
go vet -tags tibridge_ce ./pkg/externalsource/mssqlcdc  # exit 0
gofmt -l                                                 # 干净
```

## 7. 风险与回滚

- **风险**：非 Agent 原因的 22832/22836 会多等约 60s 才失败。日志逐次记录原始错误，可快速判断；若认为过慢，可把这两类号单独缩短上限。
- **回滚**：分支只改 `mssqlcdc` 的启用路径与错误分类，回滚即恢复单次执行行为。

## 8. 与 main 上 `ca823e2` 的关系（PR 描述请保留）

main 已有一个标题相近的提交 `ca823e2 Fix SQL Server CDC startup waits and capture job diagnostics`，也改动了 `addcol.go` / `setup.go`，但它**不含任何 `14258` 处理**：

| commit | 修的是 | 触发点 |
| --- | --- | --- |
| `ca823e2`（已在 main） | **最小 LSN 未就绪**时的等待 | `capture_readiness.go`，`fn_cdc_get_min_lsn` 返回 NULL |
| 本分支（`420e5db`） | **Agent 启动竞态** | `sp_cdc_enable_table` 返回 `14258` |

两者互补：一个处理「读取端位点未就绪」，一个处理「创建端实例启用竞态」，改同一批文件但针对不同失败点。

本修复覆盖两条启用路径（均已核对）：

```
setup.go:213   if err := execCDCEnable(ctx, db, stmt, args...); err != nil {
addcol.go:153  if err := execCDCEnable(ctx, cfg.DB, `EXEC sys.sp_cdc_enable_table ...`)
```

`addcol.go` 对应 `ALTER TABLE ... ADD COLUMN` 后新建 capture instance 的路径，同样会撞 14258；漏掉它只是半个修复。

## 9. 合并建议

- 分支：`fix/mssql-cdc-enable-retry`，基于 `c26ed69`；
- 2 个 commit、5 个文件、+237 / −2，业务改动集中在 `mssqlcdc`；
- 与测试分支 `test/tibridge-tests-all` 相互独立：本分支只含产品修复与单测，测试体系与回归用例在测试分支。
- 建议先合本分支，再合测试分支；回归用例会在本修复上转绿。

## 9. 变更清单

```
engine/pkg/externalsource/mssqlcdc/enable_retry.go      新增（重试与判定）
engine/pkg/externalsource/mssqlcdc/enable_retry_test.go 新增（4 个单测）
engine/pkg/externalsource/mssqlcdc/setup.go             使用 execCDCEnable
engine/pkg/externalsource/mssqlcdc/addcol.go            使用 execCDCEnable
engine/pkg/externalsource/mssqlcdc/source.go            ClassifyError 先判瞬时
```
