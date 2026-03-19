# X402-Payment Go 后端选型讨论

更新时间：2026-03-14
状态：讨论稿

## 1. 背景

当前主稿 [plan_v4.md](/Volumes/captain/code/PycharmWorksapce/X402-Payment/plan_v4.md) 已经把协议边界基本收口，但实现组织仍然明显偏 Python / FastAPI：

- `buyer/skill.py`
- `buyer/approval.py`
- `buyer/signer.py`
- `platform/app.py`
- `platform/control/*`
- `platform/gateway/*`

你提出的新判断是：

- 后端如果采用 Go，后续接 Redis、Kafka、异步 worker、长跑服务，整体会更稳

这不是小的实现细节，而是会影响：

- 平台运行时语言
- x402 SDK 选择
- buyer 与 platform 的边界
- Phase 1 骨架目录

所以需要单独讨论，而不是直接在 `plan_v4.md` 里零散替换词汇。

## 2. 已确认事实

### 2.1 官方 x402 v2 当前对 Go 的支持强于 Python

截至 2026-03-14，Coinbase 官方 x402 FAQ 写得很明确：

- Go: `Gin, net/http (server and client)` 为 Fully Supported (v2)
- Python: `Currently under development for x402 v2`

来源：

- [Coinbase x402 FAQ](https://docs.cdp.coinbase.com/x402/support/faq)
- [Coinbase x402 Welcome](https://docs.cdp.coinbase.com/x402/welcome)
- [x402 GitHub README](https://github.com/coinbase/x402)

这会直接推翻一个早期隐含前提：

- 之前我们把 Python 当作默认平台实现语言，更多是因为本地已经验证过 Python `x402` 包的行为
- 但从官方推荐路径看，Go 现在反而是更“正统”的服务端实现语言

### 2.2 当前主稿的协议设计并不依赖 Python 语法

`plan_v4.md` 里真正关键的是这些约束：

- `/platform/*` 控制平面与 `/relay/*` 数据平面分离
- `Custom Relay Handler + SDK Core Primitives`
- `registry-first` 路径匹配
- `read_only + proxy_after_verify`
- `Direct-to-Provider`
- `pay_to` 白名单校验
- SSRF 两层防护

这些都属于协议与运行时语义，不属于 Python 专属设计。

也就是说：

- 语言可以改
- 但控制流不该改

### 2.3 本地环境已经具备 Go 基础

本机已确认：

- `go version go1.25.4 darwin/arm64`

所以从环境角度，Go 骨架可以直接启动。

## 3. 这次真正要决定什么

“后端换 Go” 容易说得太笼统。这里应拆成两个问题：

### 3.1 Platform Runtime 用什么语言

这里指：

- control plane
- relay gateway
- provider registry
- manifest validator / publisher
- invocation ledger
- settlement ledger
- audit
- 后续 Redis / Kafka consumer / worker

### 3.2 Buyer Runtime 用什么语言

这里指：

- skill 注入
- 用户确认
- signer 边界
- `402 -> approval -> sign -> retry`

buyer 是否也要切 Go，和 platform 是否切 Go，不一定是同一个答案。

## 4. 备选方案

## 4.1 方案 A：全部切 Go

含义：

- buyer 和 platform 都用 Go

优点：

- 单语言，部署和运维最简单
- 平台与 buyer 都直接走官方 Go x402 v2 支持路径
- 后续 Redis、Kafka、worker、并发模型更自然

缺点：

- 如果 buyer 最终要嵌进 Python agent / skill 生态，重写成本会更高
- 用户确认、开发态 signer、现有 Python agent 工具链可能要重建
- 现在的讨论重点主要是平台，不一定值得把 buyer 一起搬走

判断：

- 如果你们明确知道 buyer 最终也是独立服务或 Go agent，这个方案可行
- 如果 buyer 需要和 Python agent 框架紧耦合，这个方案会过早扩大范围

## 4.2 方案 B：Platform 用 Go，Buyer 保持独立

含义：

- platform 全部用 Go
- buyer 按宿主生态决定语言；如果后续 agent 在 Python 里运行，就保留 Python buyer

优点：

- 平台走 Go，吃到并发、服务治理、Redis/Kafka 的优势
- buyer 不被迫跟着平台一起迁移
- 最符合“先把后端做好”的目标
- 语言边界清晰：buyer 通过标准 x402 HTTP 与 platform 交互

缺点：

- 仓库会变成多语言
- buyer 与 platform 的示例、测试、CI 需要分别组织

判断：

- 这是当前最平衡的方案
- 也是最适合现在开工的方案

## 4.3 方案 C：Platform 仍用 Python，后面再迁 Go

优点：

- 眼下改动最少

缺点：

- 现在主稿还没开始写代码，正是调整语言边界成本最低的时候
- 等 Phase 1 写完再迁，通常会把目录、接口、测试、部署脚本全部重做一遍
- 官方 x402 v2 推荐路径本身更偏 Go/TS，继续押 Python 平台的理由已经变弱

判断：

- 不推荐

## 5. 我的建议

推荐采用：

- `Platform = Go`
- `Buyer = 与宿主 agent 语言解耦`

更具体地说：

1. platform 的 control plane、gateway、registry、ledger、audit 从 Phase 1 开始就用 Go
2. buyer 不强行跟平台绑定语言
3. 如果后续 agent/skill 主要跑在 Python，就保留一个很薄的 Python buyer demo
4. 如果后续 agent 也准备服务化，则 buyer 也可以跟进切 Go

我不建议的路线是：

- 在 platform 里再套一个 Python x402 bridge

原因很直接：

- 既然官方已经把 Go 列为 v2 Fully Supported，platform 再多挂一个 Python sidecar，只会多一层故障域和部署复杂度
- 这层 bridge 对 buyer 还有意义，但对 platform 没必要

## 6. 这会如何影响当前主稿

如果采纳 `Platform = Go`，`plan_v4.md` 需要调整的主要不是协议，而是实现表述。

### 6.1 不需要改的部分

这些保持不变：

- 三方模型
- `Direct-to-Provider`
- `PaidInterfaceManifest`
- `PublishedRoute`
- `InvocationRecord`
- `SettlementLedgerEntry`
- `/platform/*` 与 `/relay/*`
- `Custom Relay Handler + SDK Core Primitives`
- `read_only + proxy_after_verify`
- SSRF、pay_to 白名单、header 过滤、审计事件、幂等规则

### 6.2 需要改的部分

需要替换或重写的表述：

- `FastAPI sub-app`
- `platform/app.py`
- `platform/control/*.py`
- `platform/gateway/*.py`
- `tests/test_*.py`

这些应该改成 Go 服务语义，例如：

- `cmd/platformd/main.go`
- `internal/control/*`
- `internal/gateway/*`
- `internal/registry/*`
- `internal/ledger/*`
- `internal/audit/*`
- `internal/config/*`

### 6.3 对 buyer 侧的影响

buyer 侧我建议暂时不要跟着主稿一起重写，只收口成一句：

- buyer 是独立客户端实现，不与 platform 强绑定语言

Phase 1 可以保留两种选择：

1. Python buyer demo
2. Go buyer demo

但正式主线应先放在 platform。

## 7. Phase 1 推荐落地方式

如果现在开始搭骨架，我建议按下面执行：

### 7.1 平台语言

- Go

### 7.2 Go 侧范围

- `cmd/platformd/main.go`
- `internal/control`
- `internal/gateway`
- `internal/registry`
- `internal/provider`
- `internal/ledger`
- `internal/audit`
- `internal/config`
- `internal/x402`

### 7.3 x402 集成方式

建议：

- platform 直接使用官方 Go x402 SDK

不建议：

- Go gateway -> Python bridge -> facilitator

### 7.4 HTTP 框架选择

Phase 1 更建议：

- `net/http` 为核心

原因：

- 当前主稿重点是自定义 relay handler，不是依赖框架魔法
- 官方明确支持 Go `net/http`
- 后续即便需要换成 Gin，内部 handler/service 结构也能保留

如果团队已经非常确定会用 Gin，也可以直接上 Gin，但这不是当前 blocker。

### 7.5 存储建议

Phase 1：

- SQLite 或 Postgres 二选一

如果目标只是最快跑通：

- 先 SQLite

如果你已经明确后面很快要接 Redis、Kafka、Worker：

- 直接 Postgres 会更省二次迁移

## 8. 开工前还要拍板的 4 个点

如果采用 Go platform，我认为只剩这 4 个点需要正式拍板：

1. buyer demo 是否也要切 Go，还是保留 Python
2. Phase 1 存储先用 SQLite 还是直接 Postgres
3. HTTP 层用纯 `net/http` 还是 Gin
4. Phase 1 是否就要把 Redis / Kafka 作为接口占位写进配置和模块边界

这 4 个点不决定协议正确性，但会影响骨架目录和依赖。

## 9. 最终判断

如果问题是：

- “后端是不是应该用 Go？”

我的答案是：

- `是`

而且理由不是泛泛的“Go 更快”，而是：

1. 官方 x402 v2 当前对 Go 的正式支持比 Python 更强
2. platform 未来要承接的能力确实更像 Go 服务，而不是 Python 单体 demo
3. 当前还没开始写代码，切语言的时机正好
4. 协议层设计本身不依赖 Python，可以平移到 Go

如果问题进一步细化为：

- “是不是 buyer 和 platform 都要一起切 Go？”

我的答案是：

- `不必`

当前更稳的主线是：

- `Platform 用 Go`
- `Buyer 保持语言独立`

这是我认为现在最适合进入编码阶段的方案。
