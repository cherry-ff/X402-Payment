# plan_v2.md Review 意见

审阅时间：2026-03-13

整体评价：结构清晰、分轨合理，POC/Production 分轨、显式审批流、幂等键收敛等核心决策方向正确。以下为发现的具体问题，按严重程度排列。

---

## 问题 1：伪代码 Bug — `request.copy()` 不存在

**位置：** § 6.3，行：

```python
retry_request = request.copy()
retry_request.headers.update(payment_headers)
```

**问题：**
`httpx.Request` 是不可变对象，没有 `.copy()` 方法，也不支持直接 `.headers.update()`。此代码在运行时会直接抛出 `AttributeError`。

**建议修改为：**

```python
retry_request = httpx.Request(
    method=request.method,
    url=request.url,
    headers={**dict(request.headers), **payment_headers},
    content=request.content,
)
```

**严重程度：** 中（代码会 crash，需在 Phase 1 前修正）

---

## 问题 2：双重 402 场景未处理

**位置：** § 6.3 伪代码末尾

**问题：**
带 `PAYMENT-SIGNATURE` 重试后，若 seller verify 失败仍返回 402，当前伪代码没有处理，会静默把 402 返回给上层调用者，缺乏明确错误语义。

**建议在重试后补充检测：**

```python
final_response = await raw_httpx_client.send(retry_request)
if final_response.status_code == 402:
    # 已付款但 seller 拒绝，需记录审计并抛出明确错误
    raise PaymentFailed("payment submitted but server rejected verify")
return final_response
```

**严重程度：** 中（静默失败，排障困难）

---

## 问题 3：`request_digest` 未定义计算方式

**位置：** § 8.3 settlement_record 表、§ 10.2 公共字段

**问题：**
`request_digest` 在 settlement_record 表中为 `NOT NULL` 字段，在审计公共字段中也出现，但文档始终未说明其计算方式。buyer 和 seller 若各自实现不一致，将导致对账困难。

**建议在 § 8.3 或 shared/payment_id.py 中明确定义，例如：**

```python
# shared/audit.py 或 shared/payment_id.py
def compute_request_digest(method: str, url: str, body: bytes) -> str:
    body_hash = hashlib.sha256(body).hexdigest()
    raw = f"{method.upper()}:{url}:{body_hash}"
    return hashlib.sha256(raw.encode()).hexdigest()
```

**严重程度：** 中（影响 Phase 2 对账与幂等实现）

---

## 问题 4：`pending` 状态的并发幂等状态码语义混用

**位置：** § 8.4 行为矩阵

```
| `pending` | 并发重复请求 | 返回 `409/503`，不重复 settle |
```

**问题：**
409 和 503 语义差异显著：
- **409 Conflict**：表示资源状态冲突，适合"该 payment_id 已在处理中"
- **503 Service Unavailable**：表示服务不可用，会触发客户端重试，反而可能加剧并发冲突

两者并列会造成实现歧义。

**建议：** 统一为 **409**，response body 说明原因：

```json
{"error": "payment_in_progress", "payment_id": "..."}
```

**严重程度：** 低（可操作性问题，但实现时容易踩坑）

---

## 问题 5：Replay 攻击防护未明确

**位置：** § 11 安全设计

**问题：**
`payment-identifier` 提供幂等键，但 § 11 未明确说明 seller 是否必须校验 `PaymentPayload` 的有效期字段（如 `valid_until` 或 `max_timeout_seconds`）。若 seller 不校验，过期的 payload 可以被重放。

`max_timeout_seconds` 有一定缓解作用，但需要 seller 明确拒绝超出有效窗口的 payload。

**建议在 § 11 补充：**

> seller 必须验证 payload 的有效期字段，拒绝时间窗口已过期的 payload，返回 `400 Bad Request`。SDK middleware 若已内置此校验，需确认并在文档中注明。

**严重程度：** 低（安全设计缺口，首版应明确态度）

---

## 问题汇总

| # | 问题 | 严重程度 | 涉及章节 | 影响阶段 |
|---|---|---|---|---|
| 1 | `request.copy()` 不存在 | 中 | § 6.3 | Phase 1 |
| 2 | 双重 402 未处理 | 中 | § 6.3 | Phase 1 |
| 3 | `request_digest` 未定义 | 中 | § 8.3, § 10.2 | Phase 2 |
| 4 | 409/503 语义混用 | 低 | § 8.4 | Phase 2 |
| 5 | Replay 防护未明确 | 低 | § 11 | Phase 3 |

---

## 待讨论点

1. **问题 1** 是否在 plan_v2 中直接修正伪代码，还是留到实现时处理？
2. **问题 3** `request_digest` 的计算方式是否在 `shared/` 层统一，还是 buyer/seller 各自计算？
3. **问题 5** SDK middleware 是否已内置 payload 有效期校验？如果是，§ 11 只需注明"依赖 SDK 校验"即可。
