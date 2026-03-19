# X402 平台协议 V3 讨论整合稿

时间：2026-03-13
整合自：discussion_v3_round2.md + discussion_v3_round2_codex.md
状态：已收口，等待写回 plan_v3.md

---

## 一、对 round2 的修正（重要）

在进入结论之前，先修正 `discussion_v3_round2.md` 中的几处错误，否则后续实现时会按错误前提去做。

---

### 修正 1：问题 1 的诊断结论不准确

**原写法（round2 问题 1）：**

> x402 middleware 与动态 RouteConfig 存在根本冲突，动态 manifest 和 middleware 根本对不上。

**Codex 核对 SDK 2.3.0 后的事实：**

- `PaymentOption.price` 和 `PaymentOption.pay_to` 支持按请求动态回调，不是纯静态
- 路径模式也支持通配符
- 技术上并非"根本无法表达动态价格 / 动态收款地址"

**真正的问题是：** middleware 已经固定了控制流顺序（判断 paywall → verify → call_next → settle），导致：

1. 平台无法做 `registry-first` 路径控制（没命中 PublishedRoute 直接 404 的入口拿不到）
2. 无法优雅实现 `provider 已执行但 settle 失败 → 503 + unknown` 这条自定义语义
3. 无法在 PublishedRoute 查询、审计、账本写入、adapter 调用之间插入明确控制点

**正确结论应改写为：**

> Phase 1 选择不用 FastAPI middleware，不是因为 SDK 无法支持动态 manifest，而是因为平台 gateway 需要显式 registry-first 编排和自定义失败语义。

---

### 修正 2：伪代码中的 HTTP 头名称错误

**原写法：**

```python
if "X-PAYMENT-SIGNATURE" not in request.headers:
    return Response(402, headers={"X-PAYMENT-REQUIRED": encode(payment_required)})
```

**正确写法（x402 SDK v2 标准头）：**

```
PAYMENT-SIGNATURE      # buyer 带来的支付签名
PAYMENT-REQUIRED       # 平台返回的 402 challenge
PAYMENT-RESPONSE       # 平台返回的结算结果
```

`X-PAYMENT-*` 只保留 legacy 兼容语义，不应作为主计划文档的首选写法。

---

### 修正 3：伪代码中引用了不存在的 SDK 接口

**原写法：**

```python
await x402_resource_server.verify(request, route.payment_option)
```

**事实：** SDK 中没有这个接口。

**SDK 2.3.0 真实可复用的底层原语：**

```python
create_payment_required_response(...)   # 构造 402 响应
find_matching_requirements(...)         # 从 PaymentRequired 里找匹配的 PaymentOption
verify_payment(...)                     # 验证 buyer 提交的 payload
settle_payment(...)                     # 链上结算
```

HTTP 包装层有 `process_http_request` / `process_settlement`，也可以酌情复用。

---

### 修正 4：API key 存储表述自相矛盾

**原写法（round2 问题 3）：**

> key 明文存储（SHA256 hash）

"明文存储"和"SHA256 hash"在一句话里是矛盾的。

**正确表述：**

> 原始 API key 只展示一次，后端数据库仅存 key 的 hash，不存明文。

---

## 二、两轮讨论的最终共识

以下问题已经在两轮讨论中被充分讨论并达成一致，可以直接写回 plan_v3.md。

---

### 共识 1：Gateway Phase 1 实现方案

**方案名：Custom Relay Handler + SDK Core Primitives**

不使用 FastAPI middleware，改为自定义 `/relay/{full_path:path}` handler，内部复用 SDK 底层原语。

**控制流：**

```
1. registry.match(method, path)
   → 没命中：返回 404

2. 从命中的 PublishedRoute 构造本次 PaymentRequirements
   → 调用 create_payment_required_response

3. 检查请求头
   → 没有 PAYMENT-SIGNATURE：返回 402 + PAYMENT-REQUIRED

4. 有 PAYMENT-SIGNATURE：
   → find_matching_requirements
   → verify_payment

5. 调用 provider adapter（relay 到 upstream）

6. provider 返回成功（< 400）：
   → settle_payment

7. settle 失败：
   → settlement_status = unknown
   → fulfillment_status = succeeded
   → 对 buyer 返回 503 + PAYMENT-RESPONSE
   → 落审计日志
   → 不自动重试

8. provider 失败（>= 400）：
   → 不 settle
   → 透传 provider 错误响应给 buyer
```

**优点：**
- 保留 SDK 的协议正确性
- 完全掌控平台控制流
- registry-first 404、显式审计点、自定义 settle-failure 语义全部可实现

---

### 共识 2：§ 9.2 与 § 17 的关系

- § 9.2 作为**逻辑组件图**（描述职责边界）
- § 17 作为**目录结构图**（描述代码位置）
- 两者之间补一张显式映射表：

| § 9.2 逻辑组件 | § 17 代码位置 |
|---|---|
| platform/control | platform/control/ |
| provider_registry | platform/registry/ |
| manifest_compiler | platform/registry/publisher.py（编译逻辑在 publish 时执行）|
| provider_adapter | platform/gateway/adapters.py |
| ledger | platform/ledger/ |
| audit | platform/audit/ |

---

### 共识 3：控制平面认证

Phase 1 固定为 provider API Key：

```
- provider 注册时平台颁发 API key（格式：prov_key_<random>）
- 所有控制平面操作携带：Authorization: Bearer <prov_key>
- key 与 provider_id 绑定，禁止操作其他 provider 的资源
- 原始 key 只展示一次，后端数据库只存 key hash（SHA256）
```

---

### 共识 4：auth_mode Phase 1 范围

Phase 1 固定 `auth_mode = none`：

- provider upstream 必须是无需额外认证的公开接口
- 一旦支持 upstream Bearer / API key，凭据管理会扩展为 secret 存储与注入，超出 Phase 1 目标
- 未来支持 upstream 认证时，凭据不能放在 manifest 明文字段，应改为 `credential_ref` + 平台 secret store

---

### 共识 5：header 过滤名单

**请求转发到 provider upstream 时，必须过滤：**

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
# Hop-by-hop 同上（Connection, Keep-Alive, Transfer-Encoding 等）
```

**可选安全裁剪（推荐）：**

```
Server, X-Powered-By（避免暴露 provider 技术栈）
```

**`X-Forwarded-For`：** Phase 1 平台自行决定是否注入，不做透明透传承诺。

---

### 共识 6：Phase 1 不做 provider 内部重试

```
max_provider_retries = 0
```

- Phase 1 只做一次 provider 调用
- 失败直接返回错误给 buyer，不重试
- 数据模型保留 payment_id : InvocationRecord = 1:N（为后续重试扩展预留）
- Phase 1 运行态实际退化为 1:1，简化实现

---

## 三、仍然开放的小问题

以下问题在两轮讨论中没有被完全关闭，但都不是 Phase 1 blockers：

| 问题 | 状态 | 建议 |
|---|---|---|
| `two_phase` prepare/commit/rollback 接口规范 | 推迟到 Phase 4 | 在 § 10.2 加一行占位说明即可 |
| `InvocationRecord.http_status` 语义（upstream 还是 buyer 收到的）| 未明确 | 建议拆为 `upstream_http_status` + `buyer_http_status` |
| gateway 可用性 / 单点风险 | 未提及 | 在 Production Upgrade Path 中标注一行即可 |

---

## 四、写回 plan_v3.md 的 6 条结论

这是本文档最终产出。将以下 6 条更新进 plan_v3.md，Phase 1 即可开始编码：

1. **§ 4 新增 4.7**：Gateway Phase 1 采用 Custom Relay Handler + SDK Core Primitives，不使用 FastAPI middleware。说明控制流和不使用 middleware 的真实原因（控制流不适合，不是"根本冲突"）。

2. **§ 9.2 + § 17 增加映射表**：补充逻辑组件与代码目录的对应关系（见共识 2）。

3. **§ 8.1 补充认证方式**：控制平面固定为 provider API Key，原始 key 只展示一次，数据库只存 hash。

4. **§ 20 新增第 11 条**：Phase 1 固定 `auth_mode = none`，并注明未来 upstream 认证走 `credential_ref`。

5. **§ 13.4 补充 header 过滤名单**：按共识 5 的完整列表写入。

6. **§ 20 新增第 12 条**：Phase 1 固定 `max_provider_retries = 0`，数据模型保留 1:N，运行态先退化为 1:1。

---

## 五、结论

两轮讨论后，Phase 1 的边界和实现路径已经足够清晰。

上述 6 条写回主稿后，可以直接进入 Phase 1 骨架编码。不需要再开新一轮讨论。
