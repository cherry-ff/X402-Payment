# X402 Agent Payment 建设计划（V2 整合版）

更新时间：2026-03-13

## 1. 目标

围绕 `x402 v2 + HTTP transport` 搭建一个可落地、可演进的 Agent Payment 方案，覆盖三部分：

- 买方侧：通过 skill 注入支付能力，但任何签名前都必须经过用户显式确认。
- 卖方侧：提供 x402 gateway / middleware，支持 API 按次收费。
- 生产可靠性：首版就把幂等、重试、审计、facilitator 故障隔离纳入主设计。

本版是整合稿，保留以下共识：

- 协议实现优先复用官方 `x402` Python SDK。
- seller 侧继续使用官方 FastAPI middleware。
- buyer 侧不再把核心控制流压在 `auto-pay transport` 上，而改为显式 402 编排。
- 幂等主键优先使用官方 `payment-identifier` extension。
- 计划按 `POC / Production` 双轨表达，避免把开发态和生产态混为一谈。

## 2. 非目标

首版明确不做：

- 多链多资产
- 流式收费、按 token 计费、订阅制、退款编排
- 自动预算放行
- 多 facilitator 切换
- 自研完整 facilitator
- MCP 语义绑定
- 分布式多服务部署

首版重点不是做“大而全支付平台”，而是把最短闭环和关键边界做对。

## 3. 总体原则

### 3.1 SDK-first，但不等于“什么都不设计”

直接依赖官方 `x402` Python SDK 作为协议实现基础：

- `x402Client`
- `x402HTTPClient`
- `x402ResourceServer`
- `x402.http.middleware.fastapi`
- x402 client / server hooks

不自建完整协议栈，但仍需在项目内自建：

- buyer approval 流程
- buyer skill 控制流
- seller 侧 settlement 状态持久化
- 审计与错误语义
- POC → Production 升级路径

### 3.2 seller 自动化，buyer 显式编排

seller 侧的目标是：

- 用最少代码接入标准 paywall

所以适合直接使用 SDK middleware。

buyer 侧的目标是：

- 把“签名前必须确认”做成清晰、可控的业务流程

所以不建议把 buyer 的主逻辑完全托付给 `x402AsyncTransport` 的黑盒自动重试，而是采用显式 skill 编排：

1. 发原始请求
2. 收到 `402`
3. 解析 `PaymentRequired`
4. 生成本次 payment id
5. 请求用户确认
6. 确认后创建 `PaymentPayload`
7. 重试原始请求

### 3.3 POC 和 Production 明确分轨

本计划把“现在怎么快速跑通”和“以后怎么生产化”分开写：

- `POC`：追求最短闭环，但不伪装成生产级安全
- `Production`：单独列升级路径

## 4. 推荐技术基线

结合当前项目环境，首版建议：

| 层 | 选型 | 说明 |
|---|---|---|
| 协议 SDK | `x402[fastapi,httpx,extensions]>=2.3.0` | 协议核心、middleware、client、extension helper |
| 卖方框架 | `FastAPI` | 直接接 SDK middleware |
| 买方 HTTP | `httpx` | 原始请求和重试都用它 |
| 签名 | `eth-account` | EVM 本地签名 |
| 配置 | `pydantic-settings` | 简单、明确 |
| 审计与状态存储 | `SQLite` | POC 足够 |
| 日志 | `structlog` | 结构化日志 |
| 运行 | `uvicorn` | FastAPI 运行时 |
| 测试 | `pytest + httpx.AsyncClient` | 单测 + 集成测试 |

说明：

- 这里将依赖升级到 `x402[extensions]`，因为计划正式采用 `payment-identifier` extension。
- 如果你不想引入 `extensions` extra，也至少需要显式安装 `jsonschema`，或者手写 extension dict。

## 5. 架构总览

```text
Buyer (Agent Runtime)
  └── PaymentSkill
        ├── 原始 HTTP 请求
        ├── 402 检测与 PaymentRequired 解析
        ├── payment_id 生成
        ├── ApprovalGate（CLI / Web / Host Callback）
        ├── x402Client.create_payment_payload()
        └── 带 PAYMENT-SIGNATURE 重试

Seller (API Runtime)
  └── FastAPI + x402 payment_middleware
        ├── routes config
        ├── payment-identifier extension declaration
        ├── verify / settle
        ├── SettlementStore
        ├── AuditLogger
        └── Upstream API

External
  └── Facilitator (默认推荐 Coinbase CDP)
```

### 5.1 关键边界

- buyer approval 逻辑必须在 `create_payment_payload()` 之前完成
- seller 只在 verify + settle 成功后放行业务请求
- settle 超时不自动重试，必须写入 `unknown`
- buyer 与 seller 围绕同一个 `payment_id` 建立幂等和审计关联

## 6. Buyer 侧设计

## 6.1 核心结论

buyer 主方案采用：

- `raw httpx client + x402HTTPClient + x402Client`
- 显式 402 处理
- 显式 approval
- 显式 payment payload 创建
- 显式 retry

不采用以下模式作为主方案：

- `x402AsyncTransport` 全自动 auto-pay

原因不是 SDK 不好，而是你这个项目的核心诉求不是“自动支付”，而是“审批优先、签名受控、上下文完整”。

## 6.2 Buyer 主流程

### Step 1：发原始请求

skill 用普通 `httpx` 发起业务请求。

### Step 2：收到 `402`

若响应不是 `402`，直接返回。

若响应是 `402`：

- 用 `x402HTTPClient.get_payment_required_response()` 解析 `PaymentRequired`

### Step 3：生成 payment id

buyer 为这次原始请求生成一个稳定的 `payment_id`：

- 推荐格式：官方 `payment-identifier` extension 允许的 ID
- 例如：`pay_<uuid4hex>`

### Step 4：组装确认上下文

确认界面至少展示：

- seller host
- HTTP method
- resource URL
- body hash
- `scheme`
- `network`
- `asset`
- `amount`
- `pay_to`
- `max_timeout_seconds`
- `payment_id`

### Step 5：用户显式确认

如果用户拒绝：

- 不创建 `PaymentPayload`
- 不发生签名
- 直接返回 `payment_declined`

### Step 6：补充 extensions 并创建 payload

在 buyer 侧构造 patched `extensions`：

```python
patched_extensions = {
    **(payment_required.extensions or {}),
    "payment-identifier": {
        "info": {
            "required": True,
            "id": payment_id,
        }
    },
}
```

然后显式调用：

```python
payload = await x402_client.create_payment_payload(
    payment_required,
    extensions=patched_extensions,
)
```

### Step 7：编码支付头并重试

使用 `x402HTTPClient.encode_payment_signature_header(payload)` 生成 header，然后重试原始请求。

如果重试后仍返回 `402`：

- 不静默把 `402` 透传给上层
- 记录 buyer 审计事件
- 抛出显式域错误，例如 `PaymentRejected` / `PaymentFailed`
- 保留响应中的失败信息用于排障

### Step 8：记录 buyer 审计事件

至少记录：

- `approval_granted`
- `approval_denied`
- `payment_submitted`
- `payment_succeeded`
- `payment_failed`

## 6.3 Buyer 伪代码

```python
async def send_with_payment(request: httpx.Request) -> httpx.Response:
    response = await raw_httpx_client.send(request)
    if response.status_code != 402:
        return response

    payment_required = x402_http_client.get_payment_required_response(
        lambda name: response.headers.get(name),
        response.json() if response.content else None,
    )

    payment_id = generate_payment_id()
    patched_extensions = dict(payment_required.extensions or {})
    patched_extensions["payment-identifier"] = {
        "info": {"required": True, "id": payment_id}
    }

    approved = await approval_gate.request_approval(
        ApprovalContext(
            method=request.method,
            url=str(request.url),
            body_hash=sha256(request.content).hexdigest(),
            payment_required=payment_required,
            payment_id=payment_id,
        )
    )
    if not approved:
        raise PaymentDeclined()

    payload = await x402_client.create_payment_payload(
        payment_required,
        extensions=patched_extensions,
    )
    payment_headers = x402_http_client.encode_payment_signature_header(payload)

    # POC 假设请求体已缓冲，可安全重放。
    retry_request = httpx.Request(
        method=request.method,
        url=request.url,
        headers={**dict(request.headers), **payment_headers},
        content=request.content,
    )

    final_response = await raw_httpx_client.send(retry_request)
    if final_response.status_code == 402:
        raise PaymentFailed("payment submitted but server still rejected payment")

    return final_response
```

## 6.4 ApprovalGate 设计

ApprovalGate 应定义为稳定接口，而不是只绑定 CLI：

```python
class ApprovalGate(Protocol):
    async def request_approval(self, context: ApprovalContext) -> bool: ...
```

POC 可用实现：

- CLI stdin

后续替换实现：

- Web UI
- Agent 宿主 callback
- 本地桌面通知或插件

## 6.5 Signer 边界

### POC

- 同进程 `EthAccountSigner`
- 仅作为开发态验证方案
- 不声称具备生产级安全边界

### Production

- signer 必须升级为独立边界
- 形式可选：本地 sidecar / 独立 signer service / 托管钱包 / HSM / MPC

核心原则：

- POC 可以是“代码组织级隔离”
- Production 必须是“进程或外部边界隔离”

## 7. Seller 侧设计

## 7.1 核心结论

seller 主方案保持：

- `FastAPI + payment_middleware`
- `RouteConfig + PaymentOption`
- hooks 做审计与状态持久化

不自建 seller 全链路 middleware 栈。

## 7.2 Route 配置

建议使用 SDK 真实接口：

```python
from x402.http.types import RouteConfig, PaymentOption
from x402.extensions.payment_identifier import declare_payment_identifier_extension

routes: dict[str, RouteConfig] = {
    "GET /api/weather": RouteConfig(
        accepts=PaymentOption(
            scheme="exact",
            network="eip155:84532",
            pay_to="0xRecipientAddress",
            price="$0.001",
        ),
        description="Weather API",
        extensions={
            "payment-identifier": declare_payment_identifier_extension(required=True)
        },
    ),
}
```

如果你暂时不想引入 `x402[extensions]`，也可以内联同等结构，但建议最终仍使用官方 helper。

## 7.3 Seller 中间件职责

由 SDK middleware 自动处理：

- 路由匹配
- 402 challenge
- `PAYMENT-REQUIRED`
- verify
- settle
- `PAYMENT-RESPONSE`

项目自建部分只负责：

- settlement 状态持久化
- 审计
- 错误分类
- facilitator 调用隔离

## 7.4 Seller 自建 hooks

建议实现：

- `on_before_verify`
- `on_after_verify`
- `on_verify_failure`
- `on_before_settle`
- `on_after_settle`
- `on_settle_failure`

这些 hooks 用来做：

- 审计
- payment id 提取
- settlement_record 状态更新
- 业务错误分类

## 8. 幂等与结算状态

## 8.1 Canonical 幂等键

本计划正式统一：

- x402 支付层 canonical idempotency key = `payment-identifier.info.id`

可选附加字段：

- HTTP `Idempotency-Key` header：仅用于业务日志、上游系统或调试

但 seller 支付层真正用来 dedupe 的主键应统一为：

- `payment_id`

## 8.2 Seller 如何提取 payment_id

seller 在收到 `PaymentPayload` 后，应从 payload 的 `extensions` 中提取：

- `payment-identifier.info.id`

并将其写入本地 `settlement_record.payment_id`。

## 8.3 request_digest 规范

`request_digest` 必须由 buyer / seller 共用同一个 shared helper 生成，禁止双方各自随意实现。

推荐输入：

- `method`
- `path`
- `raw_query`
- `body_bytes`

推荐规则：

```python
def compute_request_digest(
    method: str,
    path: str,
    raw_query: str,
    body_bytes: bytes,
) -> str:
    canonical_method = method.upper()
    canonical_target = path if not raw_query else f"{path}?{raw_query}"
    body_hash = sha256(body_bytes or b"").hexdigest()
    raw = f"{canonical_method}\n{canonical_target}\n{body_hash}"
    return sha256(raw.encode("utf-8")).hexdigest()
```

规则要求：

- 使用原始 `path + raw_query`，不要从参数字典重建 URL
- query 参数顺序必须保留原始顺序
- body 为空时按空字节串处理
- buyer 与 seller 都必须调用 shared helper，不能各写一套

建议代码落点：

- `shared/request_digest.py`

## 8.4 settlement_record 表

建议最小表结构：

```sql
CREATE TABLE settlement_record (
    id                  INTEGER PRIMARY KEY AUTOINCREMENT,
    payment_id          TEXT    NOT NULL UNIQUE,
    request_digest      TEXT    NOT NULL,
    settlement_status   TEXT    NOT NULL DEFAULT 'pending',
    fulfillment_status  TEXT    NOT NULL DEFAULT 'not_started',
    tx_hash             TEXT,
    facilitator_url     TEXT    NOT NULL,
    requested_at        TEXT    NOT NULL,
    resolved_at         TEXT,
    last_http_status    INTEGER,
    error_detail        TEXT
);
CREATE INDEX idx_settlement_payment_id ON settlement_record(payment_id);
CREATE INDEX idx_settlement_status ON settlement_record(settlement_status);
```

状态说明：

- `settlement_status`: `pending | settled | failed | unknown`
- `fulfillment_status`: `not_started | succeeded | failed`

`fulfillment_status` 的意义是补齐“paid but upstream failed”这个关键场景。

## 8.5 seller 行为矩阵

| 已有状态 | 再次收到相同 payment_id | seller 行为 |
|---|---|---|
| `pending` | 并发重复请求 | 返回 `409`，标注 `payment_in_progress`，不重复 settle |
| `settled + succeeded` | 重放 | 不重复执行业务，可返回已知结果或幂等响应 |
| `settled + failed` | 重放 | 默认不自动重放上游，返回明确错误并要求人工处理 |
| `failed` | 重放 | 返回既有失败，不再次 settle |
| `unknown` | 重放 | 返回 `503`，禁止再次 settle，等待人工排查或对账 |

## 8.6 settle 关键原则

- settle 超时绝不自动重试
- settle 超时必须写入 `unknown`
- verify 可有限重试
- `unknown` 状态必须可查询

## 9. facilitator 故障隔离

即使首版只有单 facilitator，也保留最小隔离：

### 9.1 分离超时

- `verify_timeout_s`
- `settle_timeout_s`
- `upstream_timeout_s`

三者分别配置，不共用一个默认超时。

### 9.2 并发限制

用轻量方式限制同时在飞的 facilitator 调用：

- `asyncio.Semaphore(max_concurrent_facilitator_calls=10)`

目标：

- 避免 facilitator 慢响应拖垮整个 FastAPI 事件循环

### 9.3 unknown 持久化

当 `settle` 超时或异常：

- 记录 `settlement_status='unknown'`
- 返回 `503`
- 落审计日志
- 不自动二次 settle

### 9.4 本阶段不做的事

- 完整熔断器
- 多 facilitator 自动切换

这些不是首版重点。

## 10. 审计与日志

## 10.1 最小事件集

buyer：

- `approval_granted`
- `approval_denied`
- `payment_submitted`
- `payment_succeeded`
- `payment_failed`

seller：

- `challenge_issued`
- `verify_result`
- `settle_result`
- `upstream_result`

## 10.2 公共字段

所有审计事件建议包含：

- `timestamp`
- `payment_id`
- `request_digest`
- `actor`
- `service_name`
- `route`
- `amount`
- `asset`
- `network`
- `pay_to`
- `tx_hash`
- `success`
- `detail`

## 10.3 日志与指标

POC 阶段用结构化日志即可：

- `x402.payment.success_count`
- `x402.payment.fail_count`
- `x402.verify.latency_ms`
- `x402.settle.latency_ms`
- `x402.approval.denied_count`
- `x402.settlement.unknown_count`

## 11. 安全设计

## 11.1 POC 安全结论

POC 阶段：

- 用户确认先于 `create_payment_payload()`
- 同进程 signer 只适合本地验证
- 不声称具备生产级密钥隔离

## 11.2 Production 安全结论

Production 必须补齐：

- signer 边界升级
- approval 入口升级
- 跨进程审批状态或 approval ticket 机制
- 更强的审计与告警

## 11.3 Replay 与有效期校验职责

首版 EVM exact 路径下，payload 的时效与重放校验依赖：

- x402 SDK / facilitator 的 verify 语义
- EIP-3009 授权中的 `validAfter` / `validBefore`
- nonce 已使用检查

项目侧不应重复实现一套链上加密校验逻辑，而应：

- 明确依赖 SDK / facilitator 拒绝过期或重放 payload
- 在 seller 审计中记录 verify 失败原因
- 在 buyer 错误语义中保留可诊断信息
- 在 plan 和实现中把 `unknown settlement` 与 `verify failed` 区分开

## 11.4 用户确认必须绑定哪些信息

用户确认界面至少绑定：

- seller host
- HTTP method
- resource URL
- body hash
- payment id
- amount
- asset
- network
- pay_to
- timeout

## 12. MCP 扩展位

首版不实现 MCP 语义绑定，但保留扩展透传能力：

- `PaymentRequired.extensions`
- `PaymentPayload.extensions`
- 审计日志中的 `detail`

当前只做：

- 结构保留
- 原样透传

不做：

- `mcp://` 资源语义绑定
- tool 级收费策略
- MCP protocol 适配层

## 13. 代码组织

```text
X402-Payment/
├── plan.md
├── plan_v2.md
├── buyer/
│   ├── skill.py          # 显式 402 编排
│   ├── approval.py       # ApprovalGate + ApprovalContext
│   └── signer.py         # POC signer 封装
├── seller/
│   ├── app.py            # FastAPI + x402 middleware + routes
│   └── hooks.py          # 审计、payment_id 提取、settlement_record 状态管理
├── shared/
│   ├── config.py         # settings
│   ├── audit.py          # 审计落库
│   ├── payment_id.py     # payment-identifier 处理
│   ├── request_digest.py # shared digest 规范实现
│   └── settlement.py     # settlement_record 存取
└── tests/
    ├── test_buyer.py
    ├── test_seller.py
    └── test_e2e.py
```

## 14. 实施阶段

## Phase 1：端到端最短闭环

目标：

- 跑通 1 个付费 API 的完整闭环

交付物：

- `seller/app.py`
- `buyer/skill.py`
- `buyer/approval.py`
- 1 个受保护路由
- 1 个 happy path e2e test

完成标准：

- seller 返回标准 `402`
- buyer 解析 `PaymentRequired`
- buyer 生成 `payment_id`
- buyer 先确认再创建 payload
- buyer 重试后拿到业务结果

## Phase 2：幂等与状态

目标：

- 补齐 payment id、settlement_record、审计

交付物：

- `payment-identifier` extension 接入
- `shared/request_digest.py`
- `settlement_record` 表
- seller hooks
- buyer/seller 审计

完成标准：

- seller 能提取 `payment_id`
- buyer / seller 使用同一 `request_digest` 算法
- 相同 `payment_id` 不重复 settle
- settle 超时写入 `unknown`
- “paid but upstream failed”可查询

## Phase 3：POC 加固

目标：

- 把 POC 做到可演示、可排障、可扩展

交付物：

- 分离超时配置
- facilitator Semaphore 限流
- 多路由配置
- structlog
- 简单查询工具或 API

完成标准：

- 3 个以上收费路由可运行
- facilitator 慢响应不拖垮事件循环
- `unknown` 状态可查询
- 审计日志可导出

说明：

- Phase 3 完成 = POC 完成
- 不等于生产化完成

## 15. POC 验收标准

- [ ] 受保护 API 返回标准 `402 + PAYMENT-REQUIRED`
- [ ] buyer 显式检测 402 并发起确认
- [ ] 用户确认后才会创建 `PaymentPayload`
- [ ] 用户拒绝时零签名动作
- [ ] `payment_id` 被正确写入 `PaymentPayload.extensions`
- [ ] 重试后再次收到 `402` 时，buyer 返回显式 `payment_failed` 错误
- [ ] seller 能从 payload 中提取 `payment_id`
- [ ] buyer / seller 的 `request_digest` 计算一致
- [ ] 同一 `payment_id` 不重复 settle
- [ ] settle 超时写入 `unknown`，返回 `503`
- [ ] facilitator 慢响应不拖垮 API
- [ ] 审计日志覆盖关键路径
- [ ] e2e 测试通过

## 16. 推荐默认值与待确认项

## 16.1 推荐默认值

| 项 | 推荐值 | 说明 |
|---|---|---|
| 测试链 | Base Sepolia (`eip155:84532`) | 适合 POC |
| 生产链 | Base + USDC | 默认推荐，不是强绑定 |
| facilitator | Coinbase CDP 托管 | 首版最简单 |
| 确认入口 | CLI stdin | 仅限 POC |
| signer | 同进程 `eth_account` | 仅限 POC |

## 16.2 待确认

仍需在开工前确认：

1. 首个收费 API 是什么？
2. 上游 API 是否幂等？
3. Production 的确认入口在哪里？
4. Production 是否接受本地 sidecar signer，还是直接上托管钱包 / HSM？

## 17. Production Upgrade Path

POC 完成后，以下升级不是配置改动，而是结构性改动：

### 17.1 Signer 边界升级

可选路径：

- 本地 sidecar
- 独立 signer service
- 托管钱包 / HSM / MPC

### 17.2 Approval 入口升级

从：

- CLI stdin

升级为：

- Web UI
- Agent 宿主 callback

### 17.3 状态存储升级

从：

- SQLite

升级为：

- PostgreSQL / 云数据库
- 必要时加 Redis

### 17.4 可观测性升级

从：

- structlog

升级为：

- Prometheus + Grafana
- OpenTelemetry
- 告警系统

## 18. 最终结论

这个项目现在最合理的整合路线是：

- 协议层不重造轮子，直接用官方 SDK
- seller 继续享受 middleware 的自动化
- buyer 把支付审批和 payload 创建控制流拿回来，做显式 skill 编排
- 幂等统一收敛到官方 `payment-identifier`
- POC 和 Production 明确分轨，不再互相污染

这样既避免了第一版那种平台化过度设计，也避免了后续版本里“为了简单把关键控制点藏进黑盒”的风险。
