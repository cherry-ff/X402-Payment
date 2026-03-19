# X402 Plan 讨论记录 — Round 2（Claude Opus vs Codex）

更新时间：2026-03-13

## 0. 背景

Codex 在 `plan_codex_review.md` 中提出了 7 个具体问题。本文逐条回应，并将最终共识修订到 `plan.md` 中。

---

## 1. 逐条回应

### 1.1 Codex 3.1 — "进程内 signer 仍满足强约束"不成立

**Codex 原话**：同进程对象边界不是安全边界。反射、猴子补丁、调试注入都可以破坏约束。

**回应：同意，措辞需修正。**

Codex 说得对。Python 同进程内，`Signer` class 的私钥可以通过 `signer._account._key` 或 `inspect.getmembers()` 直接提取。"仍满足强约束"这个表述确实不成立。

但首版真的需要 sidecar 吗？分析如下：

| 方案 | 安全性 | 首版复杂度 | 适用阶段 |
|------|--------|-----------|---------|
| 同进程 class | 代码约定级，防君子不防小人 | 最低 | POC / 本地演示 |
| 本地 Unix domain socket sidecar | 进程隔离，需 IPC | 中等 | Staging / 内部上线 |
| 独立 signer service (HTTPS) | 网络隔离，可独立部署和审计 | 较高 | 生产 |
| 外部托管钱包 / HSM / MPC | 最高，私钥不在本机 | 最高 | 金融级生产 |

**结论**：

- 首版（POC）用同进程 class，但明确标注为 `POC-only`，不声称满足安全强约束。
- plan 中新增 `Production Upgrade Path` 章节，明确 signer 边界升级路线。
- approval_token 校验仍然保留 — 即使同进程，它仍有工程价值：防止代码误调用、为后续升级提供稳定接口。

**→ 修改 plan：Section 5.1 加 POC/Production 双档说明。**

---

### 1.2 Codex 3.2 — 幂等模型被压缩过度

**Codex 原话**：`tx_hash` 只在 settle 成功后出现。settle 超时时既没有 `tx_hash` 也不能确认是否结算。至少要有 `settlement_record`。

**回应：同意，需补充 settlement_record。**

我之前把 4 个 ID 砍成 2 个确实砍多了。关键场景：

```
settle 请求发出 → 超时 → 进程崩溃 → 重启后：
  - 没有 tx_hash（settle 响应未收到）
  - 没有本地记录（如果不持久化 settlement attempt）
  - 无法判断链上是否已结算
  → 可能重复结算或丢失结算
```

但 Codex 建议的 `settlement_attempt_id` 实际上不需要单独暴露为 API 层面的 ID。它可以是 `settlement_record` 表的主键。

**修正方案：2 个标识 + 1 个记录**

| 层次 | 内容 | 说明 |
|------|------|------|
| 请求去重 | `idempotency_key` | 客户端生成，402 后重试复用 |
| 链上去重 | `tx_hash` | facilitator 返回，settle 成功后填入 |
| 状态跟踪 | `settlement_record` | 卖方本地，覆盖 settle 未知状态 |

`settlement_record` 表结构：

```sql
CREATE TABLE settlement_record (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    idempotency_key TEXT    NOT NULL UNIQUE,
    request_digest  TEXT    NOT NULL,
    status          TEXT    NOT NULL DEFAULT 'pending',  -- pending/settled/failed/unknown
    tx_hash         TEXT,                                 -- 成功后填入
    facilitator_url TEXT    NOT NULL,
    requested_at    TEXT    NOT NULL,                     -- ISO 8601
    resolved_at     TEXT,
    error_detail    TEXT
);
```

卖方 settle 流程：

1. settle 前：写入 `settlement_record(status='pending')`
2. settle 成功：更新 `status='settled', tx_hash=...`
3. settle 明确失败：更新 `status='failed', error_detail=...`
4. settle 超时/异常：更新 `status='unknown', error_detail=...`
5. 重启后：查询 `status='unknown'` 记录 → 人工排查或对账

**→ 修改 plan：Section 7 从"2 个标识"改为"2 个标识 + 1 个记录"。**

---

### 1.3 Codex 3.3 — facilitator 故障隔离不能简化成"超时+打日志"

**Codex 原话**：至少需要超时预算分开、并发隔离、unknown state 持久化。

**回应：部分同意。超时预算和 unknown 持久化接受，并发隔离用 asyncio.Semaphore 轻量实现。**

具体修正：

| 措施 | 实现方式 | 复杂度 |
|------|---------|--------|
| 分离超时 | `verify_timeout_s=5`, `settle_timeout_s=15`, `upstream_timeout_s=10` — 三个独立 httpx timeout | 极低（配置项） |
| 并发隔离 | `asyncio.Semaphore(max_concurrent_facilitator_calls=10)` | 极低（3 行代码） |
| unknown 持久化 | `settlement_record` 表（见 1.2） | 已包含 |
| 完整熔断器 | **不做** | — |

为什么不做熔断器：
- 首版单 facilitator，熔断后没有 fallback，等于直接变成 503 快速失败 — 和不熔断的行为一样。
- 熔断器的价值在多 facilitator 场景（熔断后切换到备用），首版不适用。
- Semaphore 防拖垮 + 超时防慢调用，已覆盖 80% 故障场景。

**→ 修改 plan：新增 Section 7.4 facilitator 调用隔离。**

---

### 1.4 Codex 3.4 — "已拍板"改为"推荐默认值"

**Codex 原话**：这些决策还在探讨阶段，不应写成已拍板。

**回应：同意。**

措辞从"已拍板"改为"推荐默认值（Recommended Default）"。在项目实际启动前，这些都可以调整。

但需要说明：这些推荐值不是随意选的，每个都有具体理由：

| 推荐值 | 理由 |
|--------|------|
| Base Sepolia (测试) | x402 官方 SDK 默认支持，CDP facilitator 免费 1000 笔/月 |
| Base USDC (生产) | x402 生态最活跃的链，gas 最低 |
| Coinbase CDP facilitator | 官方唯一托管 facilitator，首版不自建 |
| eth_account 本地签名 | SDK 原生集成 `EthAccountSigner`，零额外依赖 |
| CLI stdin | 最简确认入口，后续可替换 |

**→ 修改 plan：Section 14 改措辞。**

---

### 1.5 Codex 3.5 — buyer hook 方案需要更严谨的集成描述

**Codex 原话**：`PaymentCreationContext` 字段太少（只有 payment_required + selected_requirements），不适合当状态总线。建议方案 A：approval 写入审批存储，signer 签名前查审批存储。

**回应：同意方案 A，且经验证 SDK 源码确认可行。**

我验证了 SDK 源码：

```python
# x402 client hooks 的实际调用链：
# 1. 收到 402 → parse PaymentRequired
# 2. 选择 requirements → 构造 PaymentCreationContext
# 3. 调用 before_payment_creation hooks
#    → hook 可以 return AbortResult 来阻止支付
#    → hook 可以 return None 允许继续
# 4. 调用 SchemeNetworkClient.create_payment_payload()
#    → 这里面会调用 signer.sign_typed_data()
# 5. 调用 after_payment_creation hooks
```

关键发现：**签名发生在 `create_payment_payload()` 内部**，不是在 hook 里。hook 只能决定"是否允许进入签名流程"。

所以正确的集成方式是：

```
before_payment_creation hook → 用户确认 → 写入 approval_store
                                              ↓
SchemeNetworkClient.create_payment_payload() → 内部调用 signer
                                              ↓
自定义 ApprovalAwareSigner.sign_typed_data() → 查 approval_store → 有则签名，无则拒绝
```

这正是 Codex 说的方案 A。具体实现：

```python
class ApprovalStore:
    """线程安全的审批存储。"""
    def __init__(self):
        self._approvals: dict[str, ApprovalRecord] = {}  # key = request_digest

    def grant(self, digest: str, expires_at: float) -> None: ...
    def check_and_consume(self, digest: str) -> bool: ...

class ApprovalAwareSigner:
    """包装 EthAccountSigner，签名前检查审批。"""
    def __init__(self, inner: EthAccountSigner, store: ApprovalStore):
        self._inner = inner
        self._store = store

    @property
    def address(self) -> str:
        return self._inner.address

    def sign_typed_data(self, domain, types, primary_type, message) -> bytes:
        # 从 message 中提取 request_digest（to + value + validAfter + validBefore）
        digest = self._compute_digest(message)
        if not self._store.check_and_consume(digest):
            raise PaymentNotApprovedError("No valid approval for this payment")
        return self._inner.sign_typed_data(domain, types, primary_type, message)
```

这样 SDK 的整个 create_payment → sign → retry 流程不变，我们只是在 signer 层加了一个审批检查。

**→ 修改 plan：Section 5.2 改为方案 A（approval_store + ApprovalAwareSigner）。**

---

### 1.6 Codex 3.6 — 卖方 route 配置应贴近真实 SDK 接口

**Codex 原话**：plan 中的 routes dict 格式与 SDK 真实接口不一致。

**回应：同意，已验证 SDK 真实接口。**

SDK v2.3.0 的真实配置类型：

```python
# SDK 真实类型
from x402.http.types import RouteConfig, PaymentOption, RoutesConfig

# RoutesConfig = dict[str, RouteConfig] | RouteConfig
# RouteConfig 有这些字段:
@dataclass
class RouteConfig:
    accepts: PaymentOption | list[PaymentOption]
    resource: str | None = None
    description: str | None = None
    ...

@dataclass
class PaymentOption:
    scheme: str
    pay_to: str
    price: Price           # str | Money | AssetAmount
    network: Network       # str (CAIP-2)
    max_timeout_seconds: int | None = None
    extra: dict[str, Any] | None = None
```

正确的配置示例：

```python
from x402.http.types import RouteConfig, PaymentOption

routes: dict[str, RouteConfig] = {
    "GET /api/weather": RouteConfig(
        accepts=PaymentOption(
            scheme="exact",
            network="eip155:84532",      # Base Sepolia
            pay_to="0xRecipient...",
            price="$0.001",              # SDK 自动解析
        ),
        description="Weather API",
    ),
}
```

**→ 修改 plan：Section 6.2 改为正确的 SDK 配置格式。**

---

### 1.7 Codex 3.7 — "切到生产链只改配置"过于乐观

**Codex 原话**：POC → Production 至少有 signer 边界、approval 入口、存储 三个结构性升级。

**回应：同意。**

Phase 3 的描述需要更诚实。协议切换（Base Sepolia → Base mainnet）确实只是配置改动，但生产化需要：

| 项 | POC 状态 | 生产要求 | 改动量 |
|----|---------|---------|--------|
| 链配置 | Base Sepolia | Base mainnet | 配置改动 |
| signer | 同进程 class | 独立边界（sidecar / 托管钱包） | 结构性改动 |
| 确认入口 | CLI stdin | Web UI / Agent 宿主 callback | 需新开发 |
| 审计存储 | SQLite | PostgreSQL / 云数据库 | 需迁移 |
| settlement_record | SQLite | PostgreSQL + 对账 job | 需迁移 + 新增 |

**→ 修改 plan：Phase 3 拆成"协议切换"和"生产化升级"两部分，明确标注结构性改动。**

---

## 2. 讨论延伸：Codex 提出的 5 个待确认问题

Codex 建议聚焦的 5 个问题（Section 7），我给出首版推荐答案：

### Q1: 用户确认在生产里放在哪？

**推荐**：Agent 宿主 callback。

理由：x402 的核心用户是 AI agent。生产环境中 agent 运行在 Claude Code / LangChain / AutoGPT 等宿主里，确认入口应该是宿主提供的 UI callback（类似 Claude Code 的 AskUserQuestion）。

首版 CLI 是 dev mode，不需要现在就定生产方案。但 `ApprovalGate` 接口设计应为 callback 友好：

```python
class ApprovalGate(Protocol):
    async def request_approval(self, context: ApprovalContext) -> bool: ...
```

任何实现（CLI / Web / Agent 宿主）只需实现这一个方法。

### Q2: 生产是否接受 signer 与 agent 同进程？

**推荐**：不接受。

理由：agent 可能运行不受信任的 tool/plugin 代码，同进程的 signer 私钥会暴露给整个 agent runtime。生产必须至少做进程隔离。

但这是 Phase 3+ 的事，不阻塞首版开发。

### Q3: settle 超时后系统默认怎么做？

**推荐**：
1. 更新 `settlement_record.status = 'unknown'`
2. 返回 503 给买方
3. 写审计日志
4. 不自动重试

人工对账方式：查询 `settlement_record WHERE status='unknown'`，然后通过区块链浏览器或 facilitator API 核实。

### Q4: 上游 API 是否幂等？

**推荐**：首版假设**不幂等**。

这意味着"settle 成功 + upstream 失败"时，不自动重试 upstream。审计标注 `paid_but_upstream_failed`，人工处理。

如果确认上游幂等，后续可开启自动重试。

### Q5: 是否绑定 Coinbase CDP facilitator？

**推荐**：首版绑定。

理由：目前是唯一公开可用的托管 facilitator。首版不需要抽象多 facilitator。但代码应通过 `facilitator_url` 配置项引用，不硬编码。

---

## 3. 最终共识摘要

| 议题 | 原 plan | Codex 建议 | 最终共识 |
|------|---------|-----------|---------|
| 进程内 signer | "仍满足强约束" | POC only + 升级路径 | **采纳 Codex**：标注 POC-only，加升级路径 |
| 幂等模型 | 2 个标识 | 加 settlement_record | **采纳 Codex**：2 标识 + 1 settlement_record |
| facilitator 隔离 | 超时 + 日志 | 超时预算 + 并发隔离 + unknown 持久化 | **部分采纳**：加分离超时和 Semaphore，不做熔断器 |
| "已拍板" | 4 项已拍板 | 改推荐默认值 | **采纳 Codex**：改措辞 |
| buyer hook | 通过 hook context 传 approval_token | 方案 A: approval_store + signer wrapper | **采纳 Codex 方案 A**：经 SDK 源码验证可行 |
| 卖方 route 配置 | 自创 dict 格式 | 贴近 SDK 真实接口 | **采纳 Codex**：改用 RouteConfig + PaymentOption |
| 生产切换 | "只改配置" | 有结构性升级 | **采纳 Codex**：Phase 3 拆分，明确标注 |

---

## 4. plan.md 修订清单

以下修改将同步更新到 `plan.md`：

- [x] Section 5.1：signer 加 POC/Production 双档说明
- [x] Section 5.2：改为方案 A（ApprovalStore + ApprovalAwareSigner）
- [x] Section 6.2：改为 SDK 真实接口（RouteConfig + PaymentOption）
- [x] Section 7：从"2 个标识"改为"2 个标识 + 1 个 settlement_record"
- [x] Section 7.4：新增 facilitator 调用隔离（分离超时 + Semaphore）
- [x] Phase 3：拆分，标注结构性改动
- [x] Section 14：已拍板 → 推荐默认值
- [x] 新增 Section：Production Upgrade Path
