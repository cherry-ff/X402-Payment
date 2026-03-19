# X402 Agent Payment 建设计划（V4 完整整合版）

更新时间：2026-03-14
状态：当前主稿

## 1. 这版解决什么问题

`plan_v2.md` 解决的是：

- buyer 如何支付
- seller 如何对单个服务做 paywall

但它还没有真正回答一个更强的问题：

- 如果有第三方开发者接入平台，他们是否可以“定义自己的付费接口”并向 buyer 收费？

`plan_v4.md` 的目标就是把方案从：

- `单服务付费网关`

升级为：

- `支持第三方发布收费接口的交易协议 / 平台协议`

## 2. 三方角色定义

本版明确以三方模型为核心：

### 2.1 Buyer

- Agent 或代表用户发起调用的一方
- 接收 `402`
- 触发用户确认
- 创建支付 payload
- 重试请求

### 2.2 Provider

- 第三方接口提供者
- 通过平台发布自己的收费接口
- 定义价格、路径、能力、收款方式、调用模式
- 为自己的接口提供业务实现

### 2.3 Platform

- 承载 x402 协议、注册、审计、编排、网关和可观测性的中间层
- 管理 Provider 注册与接口发布
- 对 buyer 暴露统一收费入口
- 对 provider 提供接入规范、计费约束和审计能力

补充说明：

- facilitator 仍然是关键外部依赖，但在平台角色上，它更像外部结算基础设施，而不是三方中的“业务参与方”

## 3. 平台级目标

平台目标不再只是“某个接口能收费”，而是：

1. 第三方可以定义自己的付费接口并接入平台。
2. buyer 仍然通过统一 x402 协议完成支付。
3. 平台能对不同 provider 的接口做统一注册、计费、审计、隔离和状态追踪。
4. 首版就明确哪些接口类型可支持，哪些必须延后。

## 4. 核心约束

这是这版计划最重要的现实边界，必须先说清楚。

### 4.1 x402 exact v2 当前只有单一 `pay_to`

这意味着：

- 一次链上支付只能天然对应一个主收款地址

直接结论：

- `平台抽成 + provider 分账` 不是 x402 exact v2 原生能力

所以三方结算模型必须在首版做明确选择，而不能模糊处理。

### 4.2 已验证的官方 middleware 执行顺序不是“先收费再执行业务”

本机已通过 `x402 2.3.0` 的 Python FastAPI reference implementation 确认，其 middleware 实际顺序是：

1. verify payment
2. 调用业务路由
3. 若业务响应 `< 400`，再做 settle

这意味着对于有副作用的接口，存在一个关键风险：

- 业务已执行，但 settle 失败

因此：

- 平台不能把“任意第三方接口都能直接套 middleware”当成默认前提

### 4.3 第三方接口必须分类型支持

不是所有第三方接口都应该在 Phase 1 被支持。

建议定义 3 类：

1. `read_only`
   - 查询型、无副作用
   - 适合首版

2. `idempotent_write`
   - 有副作用，但 provider 明确支持幂等键或操作去重
   - 可在 POC 后期支持

3. `effectful_write`
   - 有真实副作用，且没有稳定幂等/补偿机制
   - 首版不直接支持

### 4.4 Phase 1 的数据平面不能使用根通配符

如果控制平面和数据平面共用同一个服务进程：

- 控制平面必须固定在 `/platform/*`
- 数据平面必须固定在 `/relay/*`
- Phase 1 不允许使用 `/*` 作为根通配符入口

原因：

- x402 paywall 逻辑不能把 provider 注册、manifest 发布、账本查询这些控制平面接口一起纳入收费路径

Phase 1 推荐部署形态：

- 单个 Go 进程内运行 1 个 Gin HTTP server
- 通过 `RouterGroup` 分出 `/platform` 与 `/relay`
- Custom Relay Handler 只绑定到 `/relay/*`

### 4.5 Phase 1 必须冻结为单 network

本机已确认 `x402 2.3.0` 的 `PaymentOption.network` 是静态字段，不适合在通配符 relay 模型里按 manifest 动态切换。

因此：

- Phase 1 平台只配置一个 `X402_NETWORK`
- 所有已发布 manifest 的 `network` 都必须等于这个平台配置值
- 多 network 支持延后到后续阶段

### 4.6 SSRF 防护不是可选优化

在 relay 模型里，platform 是真正向 provider upstream 发起 HTTP 请求的一方，因此 SSRF 是协议层硬约束，不是后补优化。

Phase 1 最小要求：

- 仅允许 `http` 或 `https` upstream，生产默认只允许 `https`
- 默认拒绝 `localhost`、loopback、link-local 和 RFC1918 私网地址
- DNS 解析后按最终 IP 再做一次校验
- 默认禁用自动重定向，或对每个 redirect target 重新校验
- 仅在 `dev_allow_private_upstreams = true` 时为本地调试放开私网 upstream

### 4.7 Gateway Phase 1 不使用官方 middleware

官方 x402 middleware 技术上支持动态 price / pay_to 回调，但其控制流已固定为：

```
判断 paywall → verify → call_next → settle
```

这会带来三个平台侧问题：

1. 无法做 `registry-first` 路径控制——没命中 `PublishedRoute` 直接 404 的入口拿不到
2. 无法实现 `provider 已执行但 settle 失败 → 503 + unknown` 的自定义失败语义
3. 无法在 `PublishedRoute` 查询、审计、账本写入、adapter 调用之间插入明确控制点

因此 Phase 1 选择不用官方 server middleware，改为：

**Custom Relay Handler + SDK Core Primitives**

在自定义 `/relay/{full_path:path}` handler 中，通过 `internal/x402` 封装 Go x402 SDK：

- `challenge.go`
  - 从 `PublishedRoute` 构造 `402 + PAYMENT-REQUIRED`
- `verify.go`
  - 匹配 requirements 并验证 `PAYMENT-SIGNATURE`
- `settle.go`
  - 执行结算并返回 settle 结果

这里的函数名以 Go SDK 实际 API 为准，主稿只固定控制流语义，不再写死 Python 风格命名。

控制流：

```
1. registry.match(method, path) → 没命中：404
2. 从 PublishedRoute 构造 PaymentRequirements
3. 无 PAYMENT-SIGNATURE → 由 `internal/x402/challenge` 返回 `402 + PAYMENT-REQUIRED`
4. 有 PAYMENT-SIGNATURE → 由 `internal/x402/verify` 完成 requirement match + payment verify
5. 调用 provider adapter
6. provider 成功（< 400）→ 由 `internal/x402/settle` 执行结算
7. settle 失败 → settlement_status=unknown，fulfillment_status=succeeded，返回 503
8. provider 失败（>= 400）→ 不 settle，透传错误给 buyer
```

## 5. 协议层总体结论

这版仍然保留 V2 的核心共识：

- buyer 采用显式 `402 -> approval -> create_payment_payload -> retry`
- seller / platform 网关优先复用官方 SDK
- 幂等主键收敛到 `payment-identifier`

但新增平台层结论：

- 第三方不是直接写代码改 `RouteConfig`
- 第三方通过 `PaidInterfaceManifest` 向平台发布收费接口
- 平台把 manifest 编译为可执行路由和调用策略

## 6. 平台核心对象

## 6.1 Provider

表示一个第三方接口提供者。

建议最小字段：

- `provider_id`
- `owner_id`
- `display_name`
- `status`
  - `draft`
  - `active`
  - `suspended`
  - `disabled`
- `default_network`
- `default_asset`
- `default_pay_to`
- `allowed_pay_to_addresses`
- `payout_mode`
- `metadata`
- `created_at`
- `updated_at`

## 6.2 PaidInterfaceManifest

这是第三方接入的核心对象。

第三方不直接操作平台路由，而是提交一个 manifest。

建议最小字段：

- `interface_id`
- `provider_id`
- `version`
- `title`
- `description`
- `public_method`
- `public_path`（Phase 1 必须位于 `/relay/*`）
- `upstream_mode`
- `upstream_target`
- `price`
- `network`
- `asset`
- `pay_to`
- `scheme`
- `payment_identifier_required`
- `interface_type`
  - `read_only`
  - `idempotent_write`
  - `effectful_write`
- `execution_mode`
  - `proxy_after_verify`
  - `two_phase`
  - `provider_managed`
- `auth_mode`
  - `none`（Phase 1 唯一允许值）
  - `credential_ref`（未来扩展位，不在首版实现）
- `timeout_ms`
- `request_schema`
- `response_schema`
- `status`
  - `draft`
  - `validated`
  - `published`
  - `suspended`
- `extensions`

## 6.3 PublishedRoute

platform 内部的运行态对象，由 manifest 编译而来。

建议字段：

- `route_id`
- `provider_id`
- `interface_id`
- `version`
- `method`
- `path_pattern`
- `route_config`
- `adapter_type`
- `execution_policy`
- `compiled_at`

## 6.4 InvocationRecord

表示一次 buyer 调用收费接口的业务调用记录。

建议字段：

- `invocation_id`
- `payment_id`
- `provider_id`
- `interface_id`
- `request_digest`
- `settlement_status`
- `fulfillment_status`
- `upstream_http_status`（provider 返回给平台的状态码）
- `buyer_http_status`（平台返回给 buyer 的状态码）
- `tx_hash`
- `error_code`
- `error_detail`
- `created_at`
- `updated_at`

## 6.5 SettlementLedgerEntry

表示一次支付层结算记录。

建议字段：

- `ledger_id`
- `payment_id`
- `provider_id`
- `interface_id`
- `request_digest`
- `settlement_status`
- `fulfillment_status`
- `payer`
- `pay_to`
- `amount`
- `asset`
- `network`
- `facilitator_url`
- `tx_hash`
- `requested_at`
- `resolved_at`
- `error_detail`

## 6.6 ProviderPayoutEntry

当未来采用“平台代收”模式时，需要这个对象。当前默认模式不依赖它。

建议字段：

- `payout_entry_id`
- `provider_id`
- `payment_id`
- `gross_amount`
- `platform_fee`
- `net_amount`
- `payout_status`
  - `accrued`
  - `payable`
  - `paid`
  - `held`
  - `failed`
- `payout_ref`
- `created_at`

## 7. 三方结算模型

这是平台协议最关键的新设计之一。

## 7.1 模式 A：Direct-to-Provider

### 含义

- x402 `pay_to` 直接写 provider 地址

### 优点

- 最简单
- 与 x402 exact v2 原生能力最一致
- 平台不需要代持资金

### 缺点

- 平台无法天然抽成
- 平台只能收平台外费用，或完全不抽成

### 结论

- `当前推荐默认模式`
- `Phase 1 采用 Direct-to-Provider`

## 7.2 模式 B：Platform-Collect

### 含义

- x402 `pay_to` 指向平台地址
- 平台内部通过 `ProviderPayoutEntry` 给 provider 记账与后续分发

### 优点

- 支持平台抽成
- 审计与账务更集中

### 缺点

- 平台成为资金责任方
- 会引入账务和提现流程
- 合规和运维复杂度上升

### 结论

- `Production 可选`
- `POC 不做`

## 7.3 模式 C：Native Split Payout

### 含义

- 一笔 x402 支付直接链上拆给平台和 provider

### 结论

- `x402 exact v2 当前不原生支持`
- 首版不纳入主设计

## 7.4 当前拍板

当前主稿采用：

- `Direct-to-Provider` 作为默认结算模式

具体含义：

- buyer 的 x402 支付直接进入 provider 地址
- 平台只负责协议中转、路由、审计、幂等和状态追踪
- 平台默认不代收资金，不执行 payout，也不做抽成

这样做的原因：

- 避免平台在首版承担资金托管、分账、提现和合规责任
- 更符合 x402 exact v2 的原生能力边界
- 可以先把三方协议和收费接口发布流程跑通

平台可持续性路径：

1. 短期：POC / 演示阶段，不要求从单笔交易中直接盈利
2. 中期：向 provider 收取订阅费、接入费或平台服务费（平台外收费，不通过 x402 代收）
3. 长期：如确有必要，再评估升级到 `Platform-Collect` 或未来可行的 split payout 方案

## 8. 第三方接口发布协议

## 8.1 Provider 接入流程

建议的 provider onboarding 流程：

1. provider 注册
2. provider 提交 `PaidInterfaceManifest`
3. platform 进行校验
4. platform 发布为 `PublishedRoute`
5. buyer 可通过统一入口调用

provider 注册时，至少要提交：

- `default_pay_to`
- `allowed_pay_to_addresses`

其中：

- `default_pay_to` 是 provider 主收款地址
- `allowed_pay_to_addresses` 是允许出现在 manifest 中的收款地址白名单

Phase 1 最小控制平面 API：

- `POST /platform/providers`
  - 注册 provider
  - 返回 `provider_id` 与一次性展示的 API key
- `POST /platform/providers/{provider_id}/manifests`
  - 提交 manifest
- `GET /platform/providers/{provider_id}/manifests`
  - 查询已提交 / 已发布 manifest
- `POST /platform/providers/{provider_id}/manifests/{interface_id}/publish`
  - 将校验通过的 manifest 发布成 `PublishedRoute`
- `PUT /platform/providers/{provider_id}/pay-to-addresses`
  - 更新收款地址白名单
  - 需要 API key 认证
  - 触发独立审计事件 `pay_to_addresses_updated`
- `GET /platform/providers/{provider_id}/ledger`
  - 查询 provider 维度账本与调用记录

控制平面认证（Phase 1）：

- provider 注册时平台颁发 API key（格式：`prov_key_<random>`）
- 所有控制平面操作携带：`Authorization: Bearer <prov_key>`
- key 与 `provider_id` 绑定，禁止操作其他 provider 的资源
- 原始 key 只展示一次，后端数据库仅存 key 的 SHA256 hash，不存明文

## 8.2 Manifest 校验规则

平台必须校验：

- `method + path` 是否冲突
- `network / asset / pay_to / scheme` 是否合法
- `interface_type` 与 `execution_mode` 是否匹配
- `public_path` 在 Phase 1 是否位于 `/relay/*`
- `upstream_target` 是否通过 SSRF 校验
- 是否声明 `payment-identifier` 扩展
- 是否声明 timeout 与 auth mode
- request/response schema 是否有效

建议合法矩阵：

| interface_type | proxy_after_verify | two_phase | provider_managed |
| --- | --- | --- | --- |
| `read_only` | yes | not_needed | yes |
| `idempotent_write` | yes | yes | yes |
| `effectful_write` | no | yes | yes |

当前阶段规则：

- Phase 1 validator 仅接受 `read_only + proxy_after_verify`
- `two_phase` 与 `provider_managed` 在 Phase 1 直接返回 `unsupported_in_phase1`
- `idempotent_write` 与 `effectful_write` 在 Phase 1 直接返回 `unsupported_interface_type_in_phase1`
- Phase 1 `auth_mode` 固定为 `none`
- Phase 1 所有 Provider 的 `payout_mode` 固定为 `direct`
- Phase 1 `manifest.pay_to` 必须属于 provider 的 `allowed_pay_to_addresses`
- Phase 1 `default_pay_to` 必须包含在 `allowed_pay_to_addresses` 中
- `allowed_pay_to_addresses` 的变更必须单独审计，不通过普通 manifest 发布路径隐式完成
- 没有幂等保证的接口不得标成 `idempotent_write`
- Phase 1 所有 manifest 的 `network` 必须等于平台唯一配置的 `X402_NETWORK`
- 价格、对外 path、`execution_mode`、`pay_to`、`network` 的变更必须发布新 manifest version，不允许原地覆盖已发布版本

## 8.3 建议的 Manifest 示例

```json
{
  "provider_id": "prov_weather_001",
  "interface_id": "weather_lookup",
  "version": "v1",
  "title": "Weather Lookup",
  "description": "Return current weather by city",
  "public_method": "GET",
  "public_path": "/relay/providers/weather/v1/current",
  "upstream_mode": "proxy",
  "upstream_target": "https://provider.example.com/weather/current",
  "price": "$0.001",
  "network": "eip155:84532",
  "asset": "USDC",
  "pay_to": "0xProviderRecipient",
  "scheme": "exact",
  "payment_identifier_required": true,
  "interface_type": "read_only",
  "execution_mode": "proxy_after_verify",
  "timeout_ms": 8000,
  "status": "published"
}
```

## 9. 平台运行时架构

```text
Provider
  -> Control Plane (/platform/*)
       -> Registry / Publisher / Ledger Query

Buyer
  -> Data Plane (/relay/*)
       -> 402 / verify / provider adapter / settle
       -> Third-Party Provider Upstream
       -> Audit + Ledger
```

### 9.1 Phase 1 部署建议

Phase 1 可以使用单进程部署，但逻辑上必须分为两个应用边界：

- 运行时语言固定为 `Go`
- HTTP 框架固定为 `Gin`
- 通过 `platform := r.Group("/platform")` 处理控制平面
- 通过 `relay := r.Group("/relay")` 处理数据平面
- Custom Relay Handler + SDK Core Primitives 只挂在 `relay`

Production 再决定是否拆成两个独立服务。

### 9.1.1 Gateway 请求处理顺序

Phase 1 统一采用以下处理顺序：

1. `registry.match(method, path)`，未命中直接 `404`
2. 读取 `PublishedRoute`，构造本次 `PaymentRequirements`
3. 无 `PAYMENT-SIGNATURE`，返回 `402 + PAYMENT-REQUIRED`
4. 有 `PAYMENT-SIGNATURE`，执行 requirement match + payment verify
5. 调用 provider adapter
6. provider 成功返回 `< 400` 时执行 settle
7. settle 失败时记录 `unknown` 并返回 `503 + PAYMENT-RESPONSE`
8. provider 返回 `>= 400` 时不 settle，按透明透传规则返回给 buyer

### 9.2 平台内部组件

建议最小拆分为：

1. `buyer/payment_skill`
   - Phase 1 采用 Python demo
   - buyer 显式 402 编排

2. `platform/control`
   - provider 注册
   - manifest 提交、校验、发布
   - 账本与审计查询接口

3. `platform/gateway`
   - buyer 面向的统一入口
   - Custom Relay Handler + SDK Core Primitives
   - registry-first 路由、verify / settle / 错误语义

4. `platform/provider_registry`
   - provider 注册
   - manifest 校验
   - 发布与停用

5. `platform/manifest_compiler`
   - manifest -> route_config / adapter / execution_policy
   - 编译逻辑在 publish 时执行

6. `platform/provider_adapter`
   - 调用第三方 upstream
   - 统一 auth / timeout / error mapping

7. `platform/ledger`
   - settlement ledger
   - invocation records
   - Phase 1 默认直接写 MySQL

8. `platform/audit`
   - 审计日志
   - 对账与排障
   - Phase 1 默认直接写 MySQL

9. `platform/x402`
   - challenge / verify / settle 三段 x402 封装
   - gateway 不直接引用具体 SDK API

逻辑组件与代码目录映射：

| 逻辑组件（§ 9.2） | 代码目录（§ 17） |
|---|---|
| buyer/payment_skill | `buyer/` |
| platform/control | `internal/control/` |
| provider_registry | `internal/registry/` |
| manifest_compiler | `internal/registry/publisher.go` |
| provider_adapter | `internal/provider/` |
| ledger | `internal/ledger/` |
| audit | `internal/audit/` |
| platform/x402 | `internal/x402/` |

### 9.3 Phase 1 技术栈与存储约束

Phase 1 技术实现固定为：

- Platform runtime = `Go`
- HTTP framework = `Gin`
- Buyer demo = `Python`
- Database = `MySQL 8.0+`
- Storage engine = `InnoDB`
- Charset = `utf8mb4`
- Transaction isolation = `READ COMMITTED`

Gin 与业务层的边界要求：

- Gin 只负责 HTTP 路由、中间件和请求绑定
- `gin.Context` 不得透传到 service / registry / ledger / x402 orchestration 层
- 核心业务层必须保持框架无关，便于单测和后续替换传输层

MySQL 约束：

- 链上原子金额字段统一使用无损表示，Phase 1 默认采用 `VARCHAR(78)`
- 不使用 `DECIMAL` 或 `BIGINT` 存储潜在 `uint256` 金额
- 所有时间字段统一使用 `DATETIME(6)`，并以 UTC 写入
- Phase 1 不使用 `TIMESTAMP`
- manifest / schema / metadata / extensions 这类 JSON 结构字段，Phase 1 统一以 `TEXT` 存储原始 JSON 字符串
- Phase 1 不使用 MySQL `JSON` 列类型

并发与幂等约束：

- 幂等依赖唯一索引 + 显式事务，不依赖“先查再写”的应用层侥幸逻辑
- 需要冲突保护的关键路径使用短事务与明确锁语义，例如 `SELECT ... FOR UPDATE`
- 至少对 `payment_id`、API key hash、provider route 唯一键建立唯一约束

Redis / Kafka 预留方式：

- Phase 1 不创建空的 Redis/Kafka 占位模块
- 只在真正可能异步替换的点保留小接口
- 当前建议仅保留：
  - `AuditSink`
  - `LedgerWriter`

## 10. 第三方接口执行模式

## 10.1 Mode 1：`proxy_after_verify`

适用：

- `read_only`
- 明确幂等的 `idempotent_write`

流程：

1. buyer 请求平台
2. 平台返回 `402`
3. buyer 支付并重试
4. 平台 verify
5. 平台代理到 provider upstream
6. 成功响应后 settle

特点：

- 与官方 middleware 的默认行为最接近
- 适合首版

约束：

- 不适合未声明幂等保障的有副作用接口
- Phase 1 validator 只允许 `read_only` manifest 使用此模式
- provider 成功执行但 settle 失败时，记录 `fulfillment_status = succeeded`、`settlement_status = unknown`，对 buyer 返回 `503`

## 10.2 Mode 2：`two_phase`

适用：

- 有副作用但必须严格控制扣费与执行顺序的接口

流程：

1. buyer 请求平台
2. 平台返回 `402`
3. buyer 支付并重试
4. 平台 verify
5. 平台调用 provider `prepare`
6. 平台 settle
7. settle 成功后调用 provider `commit`

特点：

- 更适合真正的三方交易协议
- 但这已经超出官方 middleware 的直接使用范围

约束：

- 需要 provider 支持两阶段接口协议
- 首版不做
- 未来要求 provider 实现 `prepare / commit / rollback` 三个接口，HTTP 规范与请求响应格式在 Phase 4 单独设计

## 10.3 Mode 3：`provider_managed`

适用：

- provider 自己管理业务执行和支付耦合
- platform 只负责路由和协议层

特点：

- 灵活
- 但 provider 接入门槛更高

结论：

- 首版不作为默认模式

## 11. 当前可以开始做什么，不能开始做什么

这是你问“是否达到可以开始写代码”的核心答案。

## 11.1 已经可以开始写的范围

如果你将 Phase 1 范围限定为：

- `Direct-to-Provider`
- `read_only` 接口
- `proxy_after_verify`
- request body 可缓冲、可重放
- 单 provider 试点
- 单 facilitator
- 单 network
- 数据平面固定在 `/relay/*`
- 控制平面固定在 `/platform/*`
- upstream SSRF 最小防护进入 Phase 1
- `auth_mode = none`
- `max_provider_retries = 0`

那么现在已经达到可以开始写代码的程度。

也就是说，下面这个最小平台闭环是可以启动的：

1. provider 提交 1 个 read-only manifest
2. platform 编译为 1 条收费 route
3. buyer 通过统一支付 skill 调用
4. provider 收款地址直接写在 `pay_to`
5. provider 响应对 buyer 透明透传

## 11.2 现在还不能直接开工的范围

以下范围如果要做，当前 plan 还不够：

- 真正的 `effectful_write`
- 平台抽成和 provider 分账
- provider 两阶段提交
- 多 facilitator 编排
- 多 network manifest 混跑
- 平台资金托管

这些需要额外设计，不应混进首个编码阶段。

## 12. Buyer 侧延续方案

Phase 1 的 buyer demo 保持 Python 实现，不要求与 Go platform 同语言。

buyer 继续沿用 V2 的显式控制流：

1. 发原始请求
2. 收到 `402`
3. 解析 `PaymentRequired`
4. 生成 `payment_id`
5. 请求用户确认
6. 创建 `PaymentPayload`
7. 带 `PAYMENT-SIGNATURE` 重试

buyer 不需要感知 provider registry，只需要面对平台统一入口。

## 13. 平台 Gateway 侧变化

V2 中的 seller 现在升级为 platform gateway。

### 13.1 对 buyer

- 暴露统一收费 HTTP 接口
- 负责 `PAYMENT-REQUIRED` / `PAYMENT-RESPONSE`

### 13.2 对 provider

- 不要求 provider 直接理解 buyer 支付细节
- provider 只需按 manifest 和 adapter 协议接入

### 13.3 对 registry

- gateway 在运行时加载已发布的 `PublishedRoute`

### 13.4 Phase 1 响应策略

Phase 1 采用透明透传：

- provider upstream 的响应体原样返回给 buyer
- 对 hop-by-hop 和安全敏感 header 做过滤

`response_schema` 的语义定义为：

- buyer 实际收到的响应格式

在 Phase 1 中，它与 provider 原始响应格式相同。

**请求转发到 provider upstream 时，必须过滤以下 header：**

```
# Hop-by-hop（RFC 7230，不得转发）
Connection, Keep-Alive, Transfer-Encoding, TE, Trailers, Upgrade,
Proxy-Authorization, Proxy-Authenticate

# 平台内部认证（不能泄露给 provider）
Authorization

# x402 协议头（provider 不感知 x402）
PAYMENT-SIGNATURE

# HTTP 基础头（由平台重新设置）
Host, Content-Length
```

**响应返回给 buyer 时，必须过滤：**

```
# Hop-by-hop 同上
Connection, Keep-Alive, Transfer-Encoding, TE, Trailers, Upgrade,
Proxy-Authorization, Proxy-Authenticate
```

**可选安全裁剪（推荐）：**

```
Server, X-Powered-By（避免暴露 provider 技术栈）
```

**`X-Forwarded-For`：** Phase 1 平台自行决定是否注入，不做透明透传承诺。

### 13.5 Phase 1 provider 重试策略

Phase 1 固定：

- `max_provider_retries = 0`
- provider upstream 调用只尝试一次
- provider 调用失败直接返回给 buyer，不在平台内自动重试

说明：

- 数据模型仍保留 `payment_id -> InvocationRecord = 1:N`
- 但 Phase 1 运行态先退化为 1:1，降低实现复杂度

## 14. 幂等与状态设计

## 14.1 Canonical payment key

继续保持：

- x402 支付层 canonical key = `payment-identifier.info.id`

## 14.2 新增平台级主键

建议平台同时维护：

- `payment_id`
- `invocation_id`
- `provider_id`
- `interface_id`

语义：

- `payment_id`：支付层幂等键
- `invocation_id`：平台业务调用实例
- `provider_id + interface_id`：接口归属

## 14.3 `payment_id` 与记录基数

平台统一采用以下关系：

- `payment_id -> SettlementLedgerEntry = 1:1`
- `payment_id -> InvocationRecord = 1:N`

解释：

- 一次支付只允许对应一条最终结算记录
- 平台内部对 provider 的重试会产生新的 `invocation_id`
- 不允许用后一次尝试覆盖前一次 provider 调用记录

## 14.4 request_digest

继续采用 shared helper：

- `method`
- `path`
- `raw_query`
- `body_hash`

但在平台化版本中，建议记录两种 digest：

- `buyer_request_digest`
- `provider_request_digest`

原因：

- platform 对外暴露的 path 与 provider upstream path 可能不同

## 15. 审计与账本

## 15.1 平台审计至少要能回答的问题

1. 这次支付属于哪个 provider？
2. 这次支付对应哪个 interface？
3. buyer 请求是否已执行到 provider？
4. settle 是否成功？
5. 资金是否已直接结算到 provider 地址？

## 15.2 平台最小审计事件

- `provider_registered`
- `pay_to_addresses_updated`
- `manifest_submitted`
- `manifest_validated`
- `manifest_published`
- `challenge_issued`
- `payment_verified`
- `payment_verify_failed`
- `provider_invocation_started`
- `provider_invocation_succeeded`
- `provider_invocation_failed`
- `settlement_succeeded`
- `settlement_failed`
- `settlement_unknown`

## 15.3 平台最小账本语义

如果 `payout_mode = direct_to_provider`：

- 平台只记“支付已流向 provider 地址”

如果未来启用 `payout_mode = platform_collect`：

- 平台还必须记 `gross / fee / net`
- 平台地址收到资金后，必须生成对应的 `ProviderPayoutEntry`
- provider 可提现余额与平台收入必须能分别对账
- 切换到 `Platform-Collect` 后初期可以通过人工流程执行 payout，不要求自动打款

## 16. 安全与隔离

## 16.1 Provider 隔离

至少要区分：

- provider 身份
- provider 路由空间
- provider 收款地址
- provider timeout / auth 配置

## 16.2 接口级隔离

每个已发布接口都必须独立绑定：

- `provider_id`
- `interface_id`
- `version`
- `price`
- `pay_to`
- `execution_mode`

## 16.3 Buyer 安全约束

继续保持：

- 签名前必须人工确认
- POC signer 不等同于生产级边界

## 16.4 Replay 与有效期校验

继续依赖：

- x402 SDK / facilitator verify
- EIP-3009 时效字段与 nonce 检查

平台补充职责：

- 记录 verify 失败原因
- 按 provider/interface 维度追踪失败分布

## 16.5 SSRF 与 upstream 访问边界

平台必须把 SSRF 防护纳入 manifest publish 与运行时执行两层：

- publish 阶段校验 `upstream_target` scheme、host、解析后的 IP 范围
- 运行时禁用私网、loopback、link-local 和未授权本地地址
- redirect 默认关闭；如开启，必须逐跳重复校验
- `dev_allow_private_upstreams` 只能作为开发环境开关，不能进入生产默认配置

## 16.6 控制平面认证与密钥处理

Phase 1 控制平面固定为 provider API key：

- 所有 `/platform/*` 写操作必须带 `Authorization: Bearer <prov_key>`
- key 与 `provider_id` 强绑定
- 原始 key 只展示一次
- 数据库仅存 key hash，不存明文

未来如支持 provider upstream 私有鉴权：

- 凭据不写入 manifest 明文字段
- 采用 `credential_ref` + 平台 secret store

## 16.7 资金接触与运营边界

在当前默认 `Direct-to-Provider` 模式下：

- 平台不接触资金
- 平台不承担代收代付责任
- 平台默认不抽成

如果未来切换到 `Platform-Collect`，则需要额外具备：

- 平台收款地址与运营账户管理
- provider 应付余额账本
- payout 审批与执行记录
- 异常资金处理与人工对账流程

这些都不进入当前首版范围。

## 17. 推荐代码组织

```text
X402-Payment/
├── plan_v4.md
├── buyer/
│   ├── skill.py
│   ├── approval.py
│   └── signer.py
├── cmd/
│   └── platformd/
│       └── main.go
├── internal/
│   ├── config/
│   │   └── config.go
│   ├── control/
│   │   ├── handlers.go
│   │   ├── providers.go
│   │   ├── manifests.go
│   │   └── ledger.go
│   ├── gateway/
│   │   ├── handlers.go
│   │   ├── relay.go
│   │   └── middleware.go
│   ├── provider/
│   │   ├── client.go
│   │   └── adapters.go
│   ├── registry/
│   │   ├── models.go
│   │   ├── validator.go
│   │   └── publisher.go
│   ├── ledger/
│   │   ├── writer.go
│   │   ├── mysql.go
│   │   ├── invocation.go
│   │   └── settlement.go
│   ├── audit/
│   │   ├── sink.go
│   │   ├── mysql.go
│   │   └── events.go
│   └── x402/
│       ├── challenge.go
│       ├── verify.go
│       └── settle.go
├── migrations/
│   └── 0001_init.sql
├── go.mod
└── README.md
```

代码组织约定：

- 外层 HTTP 层使用 Gin，但核心业务层不得依赖 `gin.Context`
- `internal/x402` 封装官方 Go x402 SDK，gateway 不直接引用 SDK
- `internal/audit/sink.go` 与 `internal/ledger/writer.go` 是 Phase 1 允许保留的小接口
- 不提前创建 Redis/Kafka 占位目录

## 18. 实施阶段

## Phase 1：最小三方闭环

目标：

- 跑通 `buyer -> platform -> third-party provider` 的最小 read-only 收费闭环

范围：

- 单 provider
- 单 interface
- `Direct-to-Provider`
- `read_only`
- `proxy_after_verify`
- 单 facilitator
- 单 network
- 数据平面固定为 `/relay/*`
- 控制平面固定为 `/platform/*`
- `auth_mode = none`
- `max_provider_retries = 0`

交付物：

- `Provider` 模型
- `PaidInterfaceManifest` 模型
- Go platform skeleton（Gin + MySQL）
- control plane 最小注册与发布 API
- 1 条 manifest -> route 编译
- platform gateway
- Python buyer demo
- `internal/x402` facade（challenge / verify / settle）
- MySQL migrations
- SSRF 最小校验器
- provider API key 认证
- 请求 / 响应 header 过滤器
- 端到端 demo

完成标准：

- 第三方可以通过 manifest 发布 1 个收费接口
- buyer 能通过统一入口访问该接口
- provider 地址能作为 `pay_to`
- `manifest.pay_to` 已通过 provider 收款地址白名单校验
- 发布接口的 `network` 固定为平台唯一配置值
- provider upstream 通过 SSRF 最小校验
- provider 控制平面通过 API key 隔离
- gateway 不依赖官方 server middleware
- Go platform 与 Python buyer demo 能完成端到端调用
- MySQL 核心表已按 `VARCHAR(78)`、`DATETIME(6)`、`TEXT JSON` 约束落库
- payment_id / 审计 / settlement 记录完整

## Phase 2：Registry 与多接口

目标：

- 支持多个 provider 和多个 published interfaces

交付物：

- provider registry
- manifest validator
- publisher
- 多 route 编译

完成标准：

- 至少 3 个收费接口可发布
- 接口冲突可检测
- provider 可被暂停或下线

## Phase 3：账本与可观测性

目标：

- 把平台审计、ledger 和查询做完整

交付物：

- invocation ledger
- settlement ledger
- provider 维度查询
- 结构化日志

完成标准：

- 能按 `provider_id / interface_id / payment_id` 查询
- `unknown settlement` 可排障

## Phase 4：高级接口模式

目标：

- 为未来 side-effecting third-party interfaces 占位

交付物：

- `two_phase` 协议草案
- `platform_collect` 账本设计
- provider 适配规范 v2

完成标准：

- effectful interface 的支持边界被清晰定义
- 平台知道哪些接口可以接，哪些不能接

## 19. 当前是否达到可以开始写代码的程度

结论分两层：

### 可以开始

如果首个目标是：

- 第三方通过 manifest 发布 `read_only` 收费接口
- 单 network
- `/relay/*` 数据平面 + `/platform/*` 控制平面
- upstream SSRF 最小防护

那么已经达到可以开始写代码的程度。

### 还不能开始

如果首个目标是：

- 支持任意第三方定义任意有副作用的收费接口

那么还没有达到可以直接写代码的程度。

## 20. 本版建议直接固定的 20 个默认值

1. Phase 1 只支持 `read_only` 接口。
2. Phase 1 只支持 `Direct-to-Provider`。
3. 第三方接口必须通过 manifest 发布，不接受手写 route 配置作为正式接入方式。
4. `effectful_write` 不进入首版范围。
5. Phase 1 validator 只接受 `read_only + proxy_after_verify`。
6. Phase 1 固定单 network，所有 manifest 的 `network` 必须等于 `X402_NETWORK`。
7. 数据平面固定在 `/relay/*`，控制平面固定在 `/platform/*`，Phase 1 不使用根通配符。
8. upstream SSRF 最小防护进入 Phase 1，而不是延后。
9. provider 响应在 Phase 1 对 buyer 透明透传，但要做 header 过滤（过滤规则见 § 13.4）。
10. buyer 保留独立 `signer.py`，不要把 signer 边界并回 `skill.py`。
11. Phase 1 固定 `auth_mode = none`，provider upstream 必须是无需额外认证的公开接口。未来支持 upstream 认证时，凭据走 `credential_ref` + 平台 secret store，不写入 manifest 明文字段。
12. Phase 1 固定 `max_provider_retries = 0`，不做 provider 内部重试。数据模型保留 `payment_id : InvocationRecord = 1:N`，运行态先退化为 1:1。
13. Phase 1 平台不管理资金、不抽成，`Platform-Collect` 仅保留为未来可选路径。
14. Phase 1 所有 Provider 的 `payout_mode` 固定为 `direct`，且 `manifest.pay_to` 必须命中 provider 的收款地址白名单。
15. Platform runtime 从 Phase 1 开始固定为 `Go`。
16. Phase 1 buyer demo 保持 `Python`，不要求与 platform 同语言。
17. Phase 1 数据库存储固定为 `MySQL 8.0+` + `InnoDB` + `utf8mb4`，事务隔离级别显式配置为 `READ COMMITTED`。
18. Phase 1 外层 HTTP 框架固定为 `Gin`，但核心业务层不得依赖 `gin.Context`。
19. 链上原子金额字段统一采用无损表示，Phase 1 默认使用 `VARCHAR(78)`；所有时间字段使用 UTC `DATETIME(6)`；JSON 结构字段 Phase 1 统一使用 `TEXT`。
20. Phase 1 不创建 Redis/Kafka 占位模块，只允许为 `AuditSink` 和 `LedgerWriter` 保留小接口 seam。

## 21. 最终结论

V2 已经足够支撑“一个卖方做收费接口”。

但如果你的目标是：

- 第三方开发者接入平台
- 自己定义付费接口
- 通过统一协议向 buyer 收费

那么必须引入：

- `Provider`
- `PaidInterfaceManifest`
- `Provider Registry`
- `Invocation / Settlement Ledger`
- 明确的 `Payout Mode`
- 接口类型分级支持

这就是 V4 的核心价值。

它把方案从：

- `单 seller 的 x402 接入`

真正提升为：

- `支持第三方发布收费接口的三方交易协议`
