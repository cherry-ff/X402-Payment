# X402 Agent Payment 建设计划 (V1 精简版)

更新时间：2026-03-13

## 0. 审计说明：为何大幅修订原 plan

原 plan 存在以下关键问题，必须在写代码前纠正：

| # | 问题 | 影响 | 修正 |
|---|------|------|------|
| 1 | **重造轮子** — 原 plan 提出自建 `shared/x402_core`（领域模型）、`shared/transport_http`（头部编解码）、`seller/facilitator_adapter`（verify/settle 封装）。但官方 Python SDK `x402==2.3.0`（pip install x402）已经提供：`PaymentRequired`、`PaymentPayload`、`PaymentRequirements`、`VerifyResponse`、`SettleResponse`、FastAPI middleware、httpx auto-pay transport、facilitator client、lifecycle hooks、MCP 模块。 | 首版工期膨胀 3-5 倍，且自建实现与官方 SDK 产生协议分歧风险。 | 直接依赖 `x402` SDK，只在其上做薄包装。 |
| 2 | **过度工程** — 8 个组件、10 阶段中间件链、4 种幂等键、PostgreSQL + Redis + OTel + Prometheus + Grafana + 熔断器 + bulkhead + 补偿队列 + chaos tests。 | 一个 POC 变成了平台化大工程，违背"首版尽可能简单"原则。 | 砍到 4 个模块，SQLite 审计，进程内去重，logging 代替 OTel。 |
| 3 | **sidecar 架构过早** — 原 plan 推荐方式 B（approval + signer 作为独立 sidecar/RPC 服务），引入进程间通信、服务发现、部署编排。 | 增加故障面，首版调试困难。 | POC 用进程内 `ApprovalAwareSigner`（代码约定级隔离），明确标注 POC-only。Production 升级路径见 Section 16。 |
| 4 | **6 个 Phase 过多** — Phase 0-5 线性展开，其中 Phase 0（规格冻结）和 Phase 5（chaos tests / runbook）在首版无必要。 | 拖慢交付节奏。 | 3 个 Phase。 |
| 5 | **买方状态机过重** — 11 个状态，含 `settlement_confirmed`、`settlement_unknown` 等买方实际无法直接感知的状态。 | 增加复杂度，买方只需关心"确认→签名→成功/失败"。 | 5 个状态。 |
| 6 | **pricing_catalog 独立组件** — 首版只有静态价格，单独组件是空架子。 | 代码量增加无收益。 | 改为 routes config dict，直接传给 SDK middleware。 |

---

## 1. 项目目标

围绕 `x402 v2 + HTTP transport` 搭建 Agent Payment 方案：

- **买方侧**：通过 skill 注入支付能力，签名前必须经过用户显式确认。
- **卖方侧**：提供 x402 middleware，支持 API 按次收费。
- **协议内核**：直接使用官方 `x402` Python SDK（v2.3.0），不自建协议层。
- **生产可靠性**：幂等、重试、审计从第一版进入设计。

## 2. 非目标

首版明确不做：

- 多链多资产（只做 Base Sepolia 测试 + Base USDC 生产）
- 流式收费、按 token 计费、订阅制、退款
- 自动预算放行（必须人工确认）
- 自研 facilitator（使用 Coinbase CDP 托管 facilitator）
- 多 facilitator 切换 / 熔断器 / 补偿队列
- MCP 语义绑定（只保留 extensions 透传）
- 分布式部署（单进程即可）

## 3. 技术选型

| 层 | 选型 | 理由 |
|---|------|------|
| 协议 SDK | `x402==2.3.0` (pip) | 官方 Python SDK，含 models / middleware / client / facilitator |
| 卖方框架 | FastAPI | SDK 原生提供 `x402.http.middleware.fastapi` |
| 买方 HTTP | httpx | SDK 原生提供 `x402.http.clients.httpx` auto-pay transport |
| 签名 | `eth_account` | 本地钱包签名，SDK 的 EVM mechanism 已集成 |
| 审计存储 | SQLite | 零部署依赖，首版够用 |
| 去重缓存 | 进程内 dict + TTL | 不引入 Redis |
| 配置 | `.env` + pydantic-settings | 简单直接 |
| 测试 | pytest + httpx.AsyncClient | FastAPI TestClient 原生支持 |

## 4. 架构总览

```
┌─────────────────────────────────────────────────────┐
│                    Buyer (Agent 侧)                  │
│                                                     │
│  ┌──────────────┐  ┌──────────────┐  ┌───────────┐  │
│  │ PaymentSkill │─→│ ApprovalGate │─→│  Signer   │  │
│  │ (httpx hook) │  │ (用户确认)    │  │(eth_account)│ │
│  └──────────────┘  └──────────────┘  └───────────┘  │
│         │                                    │      │
│         │  x402 SDK: auto 402 detect + retry │      │
│         └────────────────────────────────────┘      │
└─────────────────────────────────────────────────────┘
                         │ HTTP
                         ▼
┌─────────────────────────────────────────────────────┐
│                   Seller (API 侧)                    │
│                                                     │
│  ┌─────────────────────────────────────────────┐    │
│  │  FastAPI + x402 payment_middleware           │    │
│  │  (routes config → 402 challenge → verify →   │    │
│  │   settle → upstream proxy → PAYMENT-RESPONSE)│    │
│  └─────────────────────────────────────────────┘    │
│         │                              │            │
│         ▼                              ▼            │
│  ┌─────────────┐              ┌──────────────┐      │
│  │ Upstream API│              │ AuditLogger  │      │
│  │ (业务逻辑)  │              │ (SQLite)     │      │
│  └─────────────┘              └──────────────┘      │
└─────────────────────────────────────────────────────┘
                         │ HTTPS
                         ▼
              ┌─────────────────────┐
              │ Coinbase CDP        │
              │ Facilitator         │
              │ (verify / settle)   │
              └─────────────────────┘
```

自建模块：

| 模块 | 职责 | 代码量预估 |
|------|------|-----------|
| `buyer/skill.py` | x402Client 组装 + httpx transport 配置 | ~80 行 |
| `buyer/approval.py` | ApprovalGate（before hook + 用户确认）+ ApprovalStore | ~150 行 |
| `buyer/signer.py` | ApprovalAwareSigner（包装 EthAccountSigner，签名前查 ApprovalStore） | ~80 行 |
| `seller/app.py` | FastAPI app + x402 middleware 配置 + 业务路由 | ~100 行 |
| `seller/hooks.py` | 审计 hook + SettlementStore（幂等 + unknown 状态跟踪） | ~150 行 |
| `shared/audit.py` | SQLite 审计日志写入 + 查询 | ~100 行 |
| `shared/config.py` | pydantic-settings 配置 | ~60 行 |

总量约 **~720 行**自建代码（不含测试），协议重活全交给 SDK。

## 5. 买方侧设计

### 5.1 核心原则

- **skill 绝不碰私钥**：skill 只能通过 approval_store 间接授权签名，不持有 signer 引用。
- **签名前必须人工确认**：`ApprovalGate.request_approval()` 阻塞直到用户明确同意或拒绝。

**Signer 隔离级别（POC vs Production）**：

| 阶段 | 方案 | 隔离级别 | 说明 |
|------|------|---------|------|
| **POC** | 同进程 `ApprovalAwareSigner` class | 代码约定级 | 防误调用，不防恶意代码。仅用于本地演示和端到端验证。 |
| **Production** | 独立 signer 边界（见 Section 17） | 进程/网络隔离 | 私钥不在 agent 进程内。 |

> **注意**：同进程 Python 对象不构成安全边界（反射、猴子补丁可绕过）。POC 阶段的 approval_token 校验仍有工程价值（防误调用、稳定接口），但不等同于生产级安全约束。

### 5.2 实现方案（方案 A：ApprovalStore + ApprovalAwareSigner）

x402 SDK 的签名发生在 `SchemeNetworkClient.create_payment_payload()` 内部，会调用 `signer.sign_typed_data()`。hook 只能决定"是否允许进入签名流程"，不直接参与签名。

因此正确的集成方式是：

1. `before_payment_creation` hook → 展示确认信息 → 用户确认 → 写入 `ApprovalStore`
2. `ApprovalAwareSigner` 包装 `EthAccountSigner`，签名前查 `ApprovalStore`
3. 无有效审批则拒绝签名

```
before_payment_creation hook
    ↓ 用户确认
ApprovalStore.grant(digest, expires_at)
    ↓ SDK 继续流程
SchemeNetworkClient.create_payment_payload()
    ↓ 内部调用
ApprovalAwareSigner.sign_typed_data()
    ↓ 检查 ApprovalStore
    ↓ 有效审批 → 签名并返回
    ↓ 无审批 → raise PaymentNotApprovedError
```

```python
# 伪代码 — buyer 核心接入方式
from x402 import x402Client
from x402.schemas import PaymentCreationContext, AbortResult
from x402.mechanisms.evm import EthAccountSigner
from x402.mechanisms.evm.exact import register_exact_evm_client

class ApprovalStore:
    """审批记录存储。"""
    def grant(self, digest: str, expires_at: float) -> None: ...
    def check_and_consume(self, digest: str) -> bool: ...

class ApprovalAwareSigner:
    """包装 EthAccountSigner，签名前检查 ApprovalStore。"""
    def __init__(self, inner: EthAccountSigner, store: ApprovalStore):
        self._inner = inner
        self._store = store

    @property
    def address(self) -> str:
        return self._inner.address

    def sign_typed_data(self, domain, types, primary_type, message) -> bytes:
        digest = self._compute_digest(message)
        if not self._store.check_and_consume(digest):
            raise PaymentNotApprovedError("No valid approval")
        return self._inner.sign_typed_data(domain, types, primary_type, message)

class ApprovalGate:
    """before_payment_creation hook：用户确认后写入 ApprovalStore。"""
    def __init__(self, store: ApprovalStore):
        self._store = store

    async def before_payment(self, ctx: PaymentCreationContext) -> AbortResult | None:
        req = ctx.selected_requirements
        # 1. 展示确认信息（amount, network, pay_to, scheme）
        # 2. 等待用户输入 y/n
        # 3. 拒绝 → return AbortResult(reason="user_declined")
        # 4. 确认 → self._store.grant(digest, expires_at) → return None
        ...

# 组装
store = ApprovalStore()
inner_signer = EthAccountSigner(Account.from_key(private_key))
signer = ApprovalAwareSigner(inner_signer, store)
gate = ApprovalGate(store)

client = x402Client()
register_exact_evm_client(client, signer)
client.on_before_payment_creation(gate.before_payment)
```

SDK 的 `x402AsyncTransport` (httpx transport) 自动处理：
1. 检测 402 响应 → 解析 `PAYMENT-REQUIRED` header
2. 调用 `before_payment_creation` hook（ApprovalGate → 用户确认 → 写 ApprovalStore）
3. SDK 调用 `ApprovalAwareSigner.sign_typed_data()`（查 ApprovalStore）
4. 自动重试原始请求 + `PAYMENT-SIGNATURE` header

### 5.3 ApprovalStore 安全属性

- **短有效期**：每条审批 60 秒过期
- **单次消费**：`check_and_consume()` 原子性消费，防重放
- **请求绑定**：digest 覆盖 `to + value + validAfter + validBefore`（EIP-3009 字段），篡改任何参数都无法匹配
- 首版用内存 dict 实现，不需要 Redis

### 5.4 买方状态机（精简版）

```
CHALLENGE_RECEIVED → AWAITING_APPROVAL → APPROVED → SUBMITTED → DONE
                          │                                      │
                          └──→ DECLINED                   FAILED ←┘
```

5 个状态足够。买方不需要感知 `settlement_confirmed` vs `settlement_unknown` —— 这是卖方/facilitator 的职责。买方只关心"我的请求成功了(200)还是失败了"。

### 5.5 首版确认入口

首版用 **CLI stdin** 确认（最简单）：

```
[x402 Payment] 收到付费请求:
  服务: api.example.com
  路由: GET /weather
  金额: 0.001 USDC
  网络: Base Sepolia (eip155:84532)
  收款: 0xAbCd...1234
  过期: 58s
确认支付? [y/N]:
```

后续可替换为 Web UI / Agent 宿主 callback，只需替换 `ApprovalGate` 实现。

## 6. 卖方侧设计

### 6.1 核心原则

直接使用 x402 SDK 的 `fastapi_payment_middleware`，不自建中间件链。

### 6.2 实现方案

使用 SDK 真实接口类型（`RouteConfig` + `PaymentOption`）：

```python
# 伪代码 — seller 核心接入方式
from fastapi import FastAPI
from x402.http.middleware.fastapi import payment_middleware
from x402.http.types import RouteConfig, PaymentOption

app = FastAPI()

# 路由配置 — 使用 SDK 真实类型，非自创 dict
routes: dict[str, RouteConfig] = {
    "GET /api/weather": RouteConfig(
        accepts=PaymentOption(
            scheme="exact",
            network="eip155:84532",       # Base Sepolia
            pay_to="0xRecipientAddress",
            price="$0.001",               # SDK 自动解析
        ),
        description="Weather API",
    ),
    "POST /api/generate": RouteConfig(
        accepts=PaymentOption(
            scheme="exact",
            network="eip155:84532",
            pay_to="0xRecipientAddress",
            price="$0.01",
        ),
        description="Text generation API",
    ),
}

# SDK middleware 自动处理: 路由匹配→402 challenge→verify→settle→放行
app.middleware("http")(payment_middleware(
    routes=routes,
    server=resource_server,  # x402ResourceServer 实例
))

@app.get("/api/weather")
async def get_weather():
    return {"temp": 22, "city": "Tokyo"}
```

SDK middleware 已内置：
- 路由匹配
- 无 `PAYMENT-SIGNATURE` 时返回 `402` + `PAYMENT-REQUIRED` header
- 有签名时调用 facilitator verify → settle
- 结算成功后放行到业务路由
- 返回 `PAYMENT-RESPONSE` header

### 6.3 卖方自建部分

只需补充 SDK 没有的：

1. **审计 hook**：通过 SDK lifecycle hooks 记录 verify/settle 事件到 SQLite
2. **幂等检查**：settle 前查本地记录，防止重复结算
3. **错误分类**：facilitator 错误统一返回 `503`，业务错误保留原状态码

### 6.4 卖方返回语义

| 场景 | HTTP 状态码 | 说明 |
|------|------------|------|
| 未支付 | 402 | SDK 自动返回，附 PAYMENT-REQUIRED |
| 签名无效 | 402 | SDK verify 失败 |
| facilitator 不可用 | 503 | 超时或连接失败 |
| 结算成功 + 业务成功 | 200 | 正常路径 |
| 结算成功 + 业务失败 | 5xx | 审计标注"paid but upstream failed" |

## 7. 幂等与结算状态设计

### 7.1 两个标识 + 一个记录

| 层次 | 内容 | 说明 |
|------|------|------|
| 请求去重 | `idempotency_key` | 买方生成，402 后重试复用同一个 |
| 链上去重 | `tx_hash` | facilitator 返回，settle 成功后填入 |
| 状态跟踪 | `settlement_record` | 卖方本地持久化，覆盖 settle 未知状态 |

原 plan 的 4 个 ID 过重，但只有 `idempotency_key` + `tx_hash` 又不够 — 最危险的场景是 settle 请求发出后超时，此时既没有 `tx_hash` 也不能确认链上状态。`settlement_record` 补齐这个缺口。

### 7.2 settlement_record 表结构

```sql
CREATE TABLE settlement_record (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    idempotency_key TEXT    NOT NULL UNIQUE,
    request_digest  TEXT    NOT NULL,
    status          TEXT    NOT NULL DEFAULT 'pending',
    -- status: pending → settled | failed | unknown
    tx_hash         TEXT,                                 -- settle 成功后填入
    facilitator_url TEXT    NOT NULL,
    requested_at    TEXT    NOT NULL,                     -- ISO 8601
    resolved_at     TEXT,
    error_detail    TEXT
);
CREATE INDEX idx_settlement_idem ON settlement_record(idempotency_key);
CREATE INDEX idx_settlement_status ON settlement_record(status);
```

卖方 settle 流程：

1. settle 前：插入 `settlement_record(status='pending')`
2. settle 成功：更新 `status='settled', tx_hash=..., resolved_at=now`
3. settle 明确失败：更新 `status='failed', error_detail=..., resolved_at=now`
4. settle 超时/异常：更新 `status='unknown', error_detail=...`
5. 重启后：查询 `status='unknown'` 记录 → 人工排查或对账

### 7.3 卖方去重

```python
class SettlementStore:
    """结算记录 + 幂等去重。SQLite 持久化 + 内存热缓存。"""

    def __init__(self, db_path: str):
        self._cache: dict[str, SettlementRecord] = {}
        self._db = sqlite3.connect(db_path)

    def begin_settle(self, key: str, digest: str, facilitator_url: str) -> bool:
        # 插入 pending 记录。如果 key 已存在则返回 False（幂等拦截）。
        ...

    def mark_settled(self, key: str, tx_hash: str) -> None: ...
    def mark_failed(self, key: str, error: str) -> None: ...
    def mark_unknown(self, key: str, error: str) -> None: ...

    def get(self, key: str) -> SettlementRecord | None: ...
    def list_unknown(self) -> list[SettlementRecord]: ...
```

### 7.4 facilitator 调用隔离

即使首版只有单 facilitator，也需要最小隔离防止故障扩散：

| 措施 | 实现 | 代码量 |
|------|------|--------|
| **分离超时** | `verify_timeout_s=5`, `settle_timeout_s=15`, `upstream_timeout_s=10` — 三个独立 httpx timeout 配置 | 配置项 |
| **并发限制** | `asyncio.Semaphore(max_concurrent_facilitator=10)` — 防止 facilitator 慢响应拖垮整个 API | ~5 行 |
| **unknown 持久化** | `settlement_record` 表（见 7.2） | 已包含 |
| 完整熔断器 | **不做** — 单 facilitator 熔断后没有 fallback，等于 503 快速失败 | — |

### 7.5 重试规则

| 阶段 | 自动重试 | 策略 |
|------|---------|------|
| 初始业务请求 | 可以 | httpx 标准重试 |
| 402 后重放 | 可以 | SDK 自动处理，复用 idempotency_key |
| verify 超时 | 可以 | 最多 2 次，间隔 1s，独立超时 `verify_timeout_s` |
| settle 超时 | **不可以** | 标记 `status='unknown'`，返回 503，人工排查 |
| upstream 超时 | **不可以** | 默认假设上游不幂等，不重试。审计标注 `paid_but_upstream_failed` |

**关键原则**：`settle` 超时绝不自动重试。宁可返回错误让买方重新发起，也不冒重复结算风险。

## 8. 审计设计（精简版）

### 8.1 审计事件

只记录关键路径，不记录中间态：

| 事件 | 来源 | 说明 |
|------|------|------|
| `approval_granted` | buyer | 用户确认支付 |
| `approval_denied` | buyer | 用户拒绝支付 |
| `payment_submitted` | buyer | 带签名重试已发出 |
| `payment_succeeded` | buyer | 收到 200 |
| `payment_failed` | buyer | 收到非 200 |
| `challenge_issued` | seller | 返回 402 |
| `verify_result` | seller | verify 成功或失败 |
| `settle_result` | seller | settle 成功、失败、或超时 |
| `upstream_result` | seller | 业务 API 调用结果 |

### 8.2 审计表结构

```sql
CREATE TABLE audit_log (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    timestamp   TEXT    NOT NULL,  -- ISO 8601
    event       TEXT    NOT NULL,
    actor       TEXT    NOT NULL,  -- "buyer" | "seller"
    idem_key    TEXT,
    amount      TEXT,
    network     TEXT,
    pay_to      TEXT,
    tx_hash     TEXT,
    success     INTEGER,          -- 0 or 1
    detail      TEXT              -- JSON, 自由字段
);
CREATE INDEX idx_audit_idem ON audit_log(idem_key);
CREATE INDEX idx_audit_event ON audit_log(event, timestamp);
```

### 8.3 指标（logging 级别，不引入 Prometheus）

用 `structlog` 或标准 logging 输出结构化日志，包含：
- `x402.payment.success_count`
- `x402.payment.fail_count`
- `x402.verify.latency_ms`
- `x402.settle.latency_ms`
- `x402.approval.denied_count`

后续接入 Prometheus/Grafana 时，只需加一层 exporter，不改业务代码。

## 9. 安全设计

### 9.1 密钥隔离

**POC 阶段（同进程）**：

```
SDK httpx transport ──→ ApprovalAwareSigner
                              │
                   ┌──────────┴──────────┐
                   │  查 ApprovalStore   │
                   │  有审批 → 签名      │
                   │  无审批 → 拒绝      │
                   └─────────────────────┘
                              │
                   EthAccountSigner (持有私钥)
```

- `ApprovalAwareSigner` 是唯一接触私钥的包装层。
- SDK transport 和 ApprovalGate 都不直接持有 signer 引用。
- 私钥从环境变量加载，不写入文件或配置。

**Production 阶段**：见 Section 17（Production Upgrade Path）。

### 9.2 ApprovalStore 安全属性

- **短有效期**：60 秒过期
- **单次消费**：`check_and_consume()` 原子消费，不可重放
- **请求绑定**：digest 覆盖 EIP-3009 字段（to + value + validAfter + validBefore），篡改任何参数都无法匹配

### 9.3 防重放

- x402 协议自带 `max_timeout_seconds`，过期签名自动失效
- 卖方 `settlement_record` 去重防止同一签名多次结算
- ApprovalStore 单次消费防止同一授权多次签名

## 10. MCP 扩展位

首版不实现 MCP 语义，但：

- x402 SDK 的 `PaymentRequired.extensions` 和 `PaymentPayload.extensions` 字段天然支持透传
- `x402` SDK 已有 `x402.mcp` 模块，后续启用 MCP 时直接引入
- 审计日志的 `detail` JSON 字段会保留 extensions 原值

不需要自建 `shared/extensions/mcp/` 目录。

## 11. 代码组织

```text
X402-Payment/
├── plan.md
├── pyproject.toml
├── .env.example
├── buyer/
│   ├── __init__.py
│   ├── skill.py          # PaymentSkill: httpx hook 集成
│   ├── approval.py       # ApprovalGate + ApprovalStore: 用户确认 + 审批记录
│   └── signer.py         # ApprovalAwareSigner: 查 ApprovalStore + eth_account 签名
├── seller/
│   ├── __init__.py
│   ├── app.py            # FastAPI app + x402 middleware + 业务路由
│   └── hooks.py          # 审计 hook + SettlementStore (幂等 + unknown 跟踪)
├── shared/
│   ├── __init__.py
│   ├── audit.py          # SQLite 审计日志
│   └── config.py         # pydantic-settings 配置
└── tests/
    ├── __init__.py
    ├── test_approval.py  # approval gate 单元测试
    ├── test_signer.py    # signer 安全约束测试
    ├── test_seller.py    # 卖方 middleware 集成测试
    └── test_e2e.py       # buyer + seller 端到端测试
```

对比原 plan 的 20+ 目录 / 8 组件，精简到 **3 个目录 / 6 个模块**。

## 12. 实施阶段

### Phase 1：核心闭环（目标：端到端 happy path 跑通）

**交付物**：
- `shared/config.py` — 配置加载
- `seller/app.py` — FastAPI + x402 middleware，1 个收费路由
- `buyer/approval.py` — CLI 确认
- `buyer/signer.py` — eth_account 签名
- `buyer/skill.py` — httpx hook 集成
- `tests/test_e2e.py` — happy path 端到端

**完成标准**：
- 卖方对 `/api/weather` 返回标准 402
- 买方自动检测 402 → CLI 确认 → 签名 → 重试 → 拿到 200
- 用户拒绝时不发生签名

**链/facilitator**：Base Sepolia + Coinbase CDP facilitator

### Phase 2：安全与幂等

**交付物**：
- `buyer/signer.py` — approval_token 完整校验（HMAC + TTL + 单次消费 + 请求绑定）
- `seller/hooks.py` — 幂等检查 + 审计 hook
- `shared/audit.py` — SQLite 审计
- `tests/test_approval.py` — 安全约束测试（无 token 不能签、过期 token 拒绝、重放 token 拒绝、篡改摘要拒绝）
- `tests/test_signer.py` — signer 隔离测试
- `tests/test_seller.py` — 幂等 + 错误分类测试

**完成标准**：
- 无 approval_token 无法签名
- 同一 idempotency_key 不重复结算
- settle 超时返回 503，不自动重试
- 审计日志完整覆盖关键路径

### Phase 3：加固与 POC 收尾

**交付物**：
- facilitator 调用隔离（分离超时 + Semaphore 并发限制）
- `settlement_record` unknown 状态查询工具（CLI 或简单 API）
- 多路由定价支持（routes dict 扩展）
- structlog 结构化日志
- `.env.example` + 部署文档

**完成标准**：
- 3 个以上收费路由正常工作
- facilitator 超时不拖垮 FastAPI event loop（Semaphore 隔离）
- settle 超时记录 `status='unknown'`，可查询
- 审计日志可查询可导出

**注意**：Phase 3 完成 = POC 完成。从 POC 到生产还需要结构性升级（见 Section 17）。切换测试链→生产链是配置改动，但 signer 边界、确认入口、存储层的升级不是。

## 13. 首版验收标准（POC）

- [ ] 卖方受保护 API 返回标准 `402` + `PAYMENT-REQUIRED` header
- [ ] 买方 skill 自动检测 402 并发起 CLI 确认
- [ ] 用户确认后自动签名、重试、拿到业务响应
- [ ] 用户拒绝时零签名动作
- [ ] ApprovalStore 无有效审批时 `ApprovalAwareSigner` 拒绝签名
- [ ] 同一 idempotency_key 不重复结算（`settlement_record` 去重）
- [ ] settle 超时记录 `status='unknown'`，返回 503，不自动重试
- [ ] 审计日志覆盖所有关键事件
- [ ] facilitator 慢响应不拖垮 API（Semaphore 隔离）
- [ ] 全部测试通过

## 14. 开发前需确认的决策

### 推荐默认值（Recommended Defaults）

以下为首版推荐选择，启动前可根据实际需求调整：

| 项 | 推荐值 | 理由 | 可替换为 |
|----|--------|------|---------|
| 测试链 | Base Sepolia (`eip155:84532`) | SDK 默认支持，CDP facilitator 免费 1000 笔/月 | 任何 SDK 支持的测试网 |
| 生产链 | Base (`eip155:8453`) + USDC | x402 生态最活跃，gas 最低 | Polygon, Solana |
| facilitator | Coinbase CDP 托管 | 唯一公开可用的托管 facilitator | 自建 facilitator |
| 签名方式 | 本地 `eth_account` (`EthAccountSigner`) | SDK 原生集成，零额外依赖 | 托管钱包 / HSM / MPC |
| 确认入口 | CLI stdin（dev mode） | 最简实现，快速打通 | Web UI / Agent 宿主 callback |

### 待确认

| 问题 | 影响范围 |
|------|---------|
| 首个收费 API 是什么？ | 决定试点路由配置 |
| 上游 API 是否幂等？ | 决定"结算成功但业务失败"时是否可以重试上游 |
| 生产环境的确认入口在哪？ | 如果 agent 运行在无 stdin 环境，需要提前规划 |
| 生产是否接受 signer 与 agent 同进程？ | 决定 Production 阶段 signer 边界方案 |

## 15. 依赖清单

```toml
[project]
dependencies = [
    "x402[fastapi,httpx]>=2.3.0",  # 协议 SDK + FastAPI middleware + httpx client
    "eth-account>=0.13",            # 本地钱包签名
    "pydantic-settings>=2.0",       # 配置管理
    "uvicorn>=0.30",                # ASGI server
    "structlog>=24.0",              # 结构化日志（Phase 3）
]
```

## 16. Production Upgrade Path（POC → 生产的结构性升级）

POC 完成后，以下升级不是配置改动，需要额外开发：

### 16.1 Signer 边界升级

| 方案 | 说明 | 改动量 |
|------|------|--------|
| **本地 sidecar** | Unix domain socket，signer 运行在独立进程。`ApprovalAwareSigner` 改为 IPC 调用。 | 中等 |
| **独立 signer service** | HTTPS API，独立部署。买方通过网络调用。 | 较高 |
| **托管钱包 / HSM / MPC** | 接入 Coinbase Custody / AWS CloudHSM / Fireblocks 等。私钥完全不在本机。 | 最高 |

推荐路径：POC（同进程）→ Staging（本地 sidecar）→ Production（托管钱包或 HSM）。

关键：`ApprovalAwareSigner` 实现 SDK 的 `ClientEvmSigner` protocol，替换时只需换实现，不改调用方。

### 16.2 确认入口升级

| 方案 | 适用场景 |
|------|---------|
| **CLI stdin** | 本地开发 / 演示 |
| **Web callback** | Agent 运行在服务端，用户通过 Web 控制台确认 |
| **Agent 宿主 API** | Agent 运行在 Claude Code / LangChain 等宿主，通过宿主 UI 确认 |

关键：`ApprovalGate` 定义为 Protocol，替换实现即可：

```python
class ApprovalGate(Protocol):
    async def request_approval(self, context: ApprovalContext) -> bool: ...
```

### 16.3 存储升级

| 层 | POC | Production |
|----|-----|-----------|
| 审计日志 | SQLite | PostgreSQL / 云数据库 |
| settlement_record | SQLite | PostgreSQL + 定时对账 job |
| ApprovalStore | 内存 dict | Redis / 数据库（如需跨进程） |

### 16.4 可观测性升级

| 层 | POC | Production |
|----|-----|-----------|
| 指标 | structlog 结构化日志 | Prometheus + Grafana |
| 追踪 | request_id 日志关联 | OpenTelemetry distributed tracing |
| 告警 | 日志级别 WARNING/ERROR | PagerDuty / Slack webhook |

## 17. 参考资料

- x402 官方文档：https://www.x402.org/
- x402 GitHub：https://github.com/coinbase/x402
- x402 Python SDK (PyPI)：https://pypi.org/project/x402/
- x402 V2 发布说明：https://www.x402.org/writing/x402-v2-launch
- Coinbase CDP facilitator：https://docs.cdp.coinbase.com/x402/welcome
- x402 白皮书：https://www.x402.org/x402-whitepaper.pdf
