# MySQL ENUM/SET 标签大小写导致目标校验失败

## 现象

MySQL 源表 `gender ENUM('M','F')` 同步到**预建的** TiDB 同名 ENUM 目标时，applier 启动即退出：

```
incompatible column gender: it lacks the labels m, f
```

源与目标的标签定义完全一致（都是大写 `M`、`F`），但校验把源侧标签当成小写。

## 根因

`pkg/externalsource/mysqlbinlog/table.go` 的 `Table.describe` 从
`information_schema.COLUMNS.COLUMN_TYPE` 读取列定义后，对整串执行
`strings.ToLower`。枚举标签属于**值**而非类型名，被一起小写化：

```
ENUM('M','F') -> enum('m','f')
```

随后 `irTypeOf` 把 `enum('m','f')` 解析为期望目标类型，`initial_schema`
用 `missingValues` 做**精确字符串比较**，于是目标真实标签 `M`/`F` 被判定为缺少
`m`/`f`。

## 修复

新增 `foldColumnTypeCase`：只对**单引号之外**的字符做 ASCII 小写化；单引号内
的成员标签原样保留，并正确处理 `''` 转义。`describe` 改用它处理 `COLUMN_TYPE`。
`SET` 走同一条路径，一并修复。

## 测试

- `TestFoldColumnTypeCase`：`ENUM('M','F')`、小写标签、含逗号/转义引号/中文的标签、
  带字符集/排序规则的普通类型。
- `go test -tags tibridge_ce ./pkg/externalsource/mysqlbinlog`。

## 复现与验证

1. MySQL 8.4 源：`CREATE TABLE t(id INT PRIMARY KEY, gender ENUM('M','F') NOT NULL);`
2. TiDB 目标预建同定义表。
3. `cdc-source mysql sync` 启动后插入 `('M'),('F')`；修复前 applier 报上述错误，修复后正常同步并逐行一致。

## 回滚

仅修改 `mysqlbinlog/table.go` 与新增单测，回滚该提交即可。
