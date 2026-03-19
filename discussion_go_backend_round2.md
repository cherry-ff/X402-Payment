# X402-Payment Go 后端选型讨论 Round 2

更新时间：2026-03-14
状态：建议并入主稿

## 1. 本轮讨论目标

上一轮 [discussion_go_backend.md](/Volumes/captain/code/PycharmWorksapce/X402-Payment/discussion_go_backend.md) 已经把大方向收口到：

- `Platform = Go`
- `Buyer = 与宿主 agent 语言解耦`

这一轮只处理 4 个实现层拍板点，并补上一个更现实的前提：

- 团队对 `MySQL` 更熟，Phase 1 存储是否可以直接用 MySQL

## 2. 本轮建议结论

建议直接拍板为：

1. `buyer demo`：Phase 1 保留 Python demo，不强制切 Go
2. `storage`：Phase 1 直接使用 MySQL 8.0+
3. `HTTP framework`：Phase 1 使用 Gin
4. `Redis / Kafka`：不做空占位，只通过清晰的 seam 预留扩展

这 4 条拍板后，`plan_v4.md` 的协议约束不需要改，主要只改实现表述和目录结构。

## 3. 逐项讨论

## 3.1 Buyer Demo 语言

建议：

- `Phase 1 保留 Python buyer demo`

理由：

- buyer 与 platform 之间通过标准 x402 HTTP 交互，本来就不要求同语言
- 如果后续 agent skill 运行在 Python 生态里，Python buyer 是自然选择
- 当前真正需要尽快稳定的是 platform runtime，不是 buyer demo 的语言统一

结论：

- buyer demo 不作为 Go 化 blocker
- Phase 1 主线仍然是 Go platform

## 3.2 存储：MySQL vs Postgres

你提出“团队对 MySQL 更熟”，这个理由是成立的。

如果团队日常维护、排障、建表、索引、备份都更熟悉 MySQL，那么 Phase 1 直接用 MySQL 比“理论上更优但团队不熟”的 Postgres 更务实。

我的结论不是“Postgres 不好”，而是：

- `在这个项目里，团队熟悉度比数据库教科书优雅更重要`

所以建议收口到：

- `Phase 1 直接使用 MySQL 8.0+`

但要补 4 条实现约束，否则后面会踩数据库语义坑。

### 3.2.1 必须固定 MySQL 8.0+ 与 InnoDB

要求：

- MySQL 版本固定 `8.0+`
- 所有核心表使用 `InnoDB`
- 字符集统一 `utf8mb4`

原因：

- 事务、行级锁、JSON 字段、索引能力都依赖这个基线

### 3.2.2 金额字段不要用 MySQL DECIMAL 存 uint256 原子金额

这是本轮最重要的补充点。

x402 / EVM 金额在语义上更接近：

- ERC-20 原子单位
- 理论上可以达到 `uint256`

而 MySQL `DECIMAL` 最大精度是 65 位，不足以完整覆盖 `uint256` 的 78 位十进制长度。

因此 Phase 1 如果采用 MySQL，建议：

- `amount`
- `price`
- 未来任何链上原子金额字段

统一按以下两种方式之一存储：

1. 十进制字符串，例如 `VARCHAR(78)`
2. 定长二进制表示

Phase 1 更简单的做法是：

- `VARCHAR(78)`

这条规则很重要，否则实现者很容易下意识把金额建成 `DECIMAL(36,18)` 或 `BIGINT`，后面一定会出边界问题。

### 3.2.3 幂等与账本依赖唯一索引，不依赖数据库“感觉正确”

MySQL 可以胜任当前设计，但必须明确依赖：

- 唯一索引
- 显式事务
- `SELECT ... FOR UPDATE` 或等价锁语义

至少应覆盖：

- `payment_id` 唯一
- provider 的 `method + public_path + published_version` 唯一约束
- API key hash 唯一
- `request_digest` 的索引

也就是说：

- 幂等是数据库约束 + 应用事务共同完成
- 不是靠“应用先查一下没有再插入”

### 3.2.4 隔离级别建议显式配置

MySQL 默认 `REPEATABLE READ` 并不一定最适合这种服务。

我建议：

- Phase 1 先显式使用 `READ COMMITTED`

原因：

- 可以减少 gap lock / 幻读语义带来的额外心智负担
- 当前主稿主要依赖唯一索引和短事务，不依赖复杂的可重复读快照语义

如果后续压测证明需要调整，再回头细化。

结论：

- `MySQL 完全可以作为 Phase 1 存储`
- 但主稿里必须把“金额字段存法”和“事务/唯一索引依赖”写清

## 3.3 HTTP 层：Gin vs net/http

建议：

- `Phase 1 使用 Gin`

这个判断我同意。

原因：

- `/platform/*` 和 `/relay/*` 两组路由天然适合 Gin `RouterGroup`
- `relay.Any("/*path", relayHandler)` 很贴合当前通配符 relay 模型
- 官方 x402 对 Go + Gin 是正式支持路径

但这里要补一个工程约束：

- `不要把业务层绑死在 gin.Context 上`

更准确地说：

- 外层 HTTP 路由和中间件用 Gin
- 内层 service / registry / ledger / x402 orchestration 保持普通 Go 接口与结构体

这样做的好处是：

- 测试更简单
- 以后即便从 Gin 换回 `net/http` 或接入 gRPC，也不需要重写核心逻辑

结论：

- `Gin 作为外层 HTTP 框架`
- `核心业务层保持框架无关`

## 3.4 Redis / Kafka：占位还是留 seam

建议：

- `不加空占位`
- `只留 seam`

这个方向是对的，但我建议把话说得更 Go 一点：

- 不要为了“将来可能会有多实现”就给每个包都先造 interface
- 只有在确实存在调用方依赖抽象时，才在消费侧定义小接口

例如未来可能真正需要抽象的，通常只有：

- `AuditSink`
- `SettlementRecorder`
- `InvocationRecorder`
- `EventPublisher`

而不是：

- 所有 service / repository / handler 都先各造一层 interface

Phase 1 建议：

- `gateway` 直接依赖 MySQL-backed 的 ledger / audit 实现
- 当真正引入 Kafka / Redis 异步链路时，再在消费侧抽出小接口

如果你一定想在 Phase 1 就留 seam，也应限制为非常小的范围，例如：

```go
type AuditSink interface {
    Append(ctx context.Context, event AuditEvent) error
}

type LedgerWriter interface {
    RecordInvocation(ctx context.Context, record InvocationRecord) error
    RecordSettlement(ctx context.Context, entry SettlementLedgerEntry) error
}
```

结论：

- `Phase 1 不写 Redis/Kafka 占位模块`
- `只在真正有替换需求的点保留小接口`

## 4. 对 plan_v4.md 的额外修正建议

除了语言和目录切换，本轮还要顺手修一处容易让实现者迷路的地方。

当前 `§ 4.7` 控制流里用的是 Python 风格 primitive 名：

- `create_payment_required_response`
- `find_matching_requirements`
- `verify_payment`
- `settle_payment`

如果主稿切到 Go platform，这里不应再写死 Python 风格函数名。

更稳的写法是：

- 把它们改成“Go x402 SDK 对应 primitives”
- 或者更中性地写成：
  - `create challenge`
  - `match requirements`
  - `verify payment`
  - `settle payment`

原因：

- Go SDK 的 API 形式未必和 Python 包完全同名
- 现在主稿重点应该是控制流语义，而不是某一门语言的函数名

## 5. 最终建议

我建议把这轮结论直接写回主稿：

1. `Platform = Go`
2. `Buyer demo = Python`
3. `Storage = MySQL 8.0+`
4. `HTTP = Gin`
5. `Redis/Kafka = no placeholder, seam only`
6. `§ 4.7` primitive 名称改成 Go SDK / 语言中性表述
7. 增加 MySQL 金额字段存储规则：
   - 链上原子金额使用 `VARCHAR(78)` 或等价无损表示

## 6. 现在是否可以开始写代码

我的判断是：

- `可以`

而且这轮拍板之后，真正需要改的主要只是：

- `plan_v4.md` 的实现语言与目录树
- Phase 1 存储默认值
- `§ 4.7` primitive 表述

协议层本身不需要再开新讨论。
