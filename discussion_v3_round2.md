# X402 平台协议 V3 第二轮讨论

时间：2026-03-13
基于：plan_v3.md（已更新版）
上轮文档：discussion_v3.md

---

## 一、本轮已解决的问题（确认关闭）

以下问题在本次 plan_v3.md 更新中已明确，不再需要讨论：

| 问题 | 处理位置 | 结论 |
|---|---|---|
| 路由歧义 | § 4.4 | /platform/* 控制平面 + /relay/* 数据平面，Phase 1 不用根通配符 |
| 单 network 约束 | § 4.5 | Phase 1 固定 X402_NETWORK，所有 manifest 必须匹配 |
| SSRF 防护 | § 4.6、§ 16.5 | Phase 1 必须实现，两层校验（publish + 运行时） |
| execution_mode 合法矩阵 | § 8.2 | 矩阵已定义，Phase 1 只允许 read_only + proxy_after_verify |
| InvocationRecord vs Settlement 基数 | § 14.3 | 1:1 vs 1:N 已明确 |
| 响应策略 | § 13.4 | Phase 1 透明透传 + header 过滤 |
| signer.py 位置 | § 17、§ 20 | 保留独立文件 |
| 价格/路径变更策略 | § 8.2 | 必须发布新版本，不允许原地覆盖 |

---

## 二、新发现的问题

---

### 问题 1（高）：x402 middleware 与动态 RouteConfig 的根本冲突

**位置：** § 4.4、§ 9.1、§ 10.1

**这是本轮最核心的技术问题。**

官方 x402 FastAPI middleware 在启动时接收静态 `RouteConfig` 字典：

```python
routes = {
    "GET /api/weather": RouteConfig(
        accepts=PaymentOption(price="$0.001", pay_to="0xABC", ...)
    )
}
app.add_middleware(x402_middleware, routes=routes)
```

但 V3 的通配符 relay 模型中，`/relay/*` 下的每一条路径对应不同 manifest 的不同 `price` 和 `pay_to`，这些路由在运行时动态加载。

**直接矛盾：**

- x402 middleware 需要知道"这条路径收多少钱、收款地址是什么"——这是静态的
- V3 的 manifest 随时可以新增，每条路由的 price/pay_to 各不相同——这是动态的

**三种解法，需要拍板一个：**

| 方案 | 描述 | 代价 |
|---|---|---|
| A：绕过 middleware，手动实现 x402 协议层 | 通配符路由处理函数中，查 PublishedRoute 表得到 price/pay_to，手动调用 SDK 底层方法 verify/settle | 不依赖 middleware，但需要自己拼 PaymentRequired 和处理 settle |
| B：用 SDK 底层 API，不用 middleware | 使用 `x402Client` / `x402ResourceServer` 的底层方法，而不是 middleware 封装 | 工作量与方案 A 相近，但更贴近 SDK 设计意图 |
| C：manifest 发布时重建 RouteConfig，触发热重载 | 每次新 manifest 发布都重新构建完整 RouteConfig，通过信号或内部机制触发重载 | 有短暂空窗期，实现复杂，Phase 1 不推荐 |

**推荐方向（供讨论）：**

方案 B。在通配符路由处理函数中：

```python
@gateway_app.api_route("/relay/{full_path:path}", methods=["GET", "POST", ...])
async def relay_handler(full_path: str, request: Request):
    route = await registry.match(request.method, full_path)
    if not route:
        return 404

    # 第一次请求：发 402 challenge
    if "X-PAYMENT-SIGNATURE" not in request.headers:
        payment_required = build_payment_required(route)  # 用 route.price/pay_to 构造
        return Response(402, headers={"X-PAYMENT-REQUIRED": encode(payment_required)})

    # 重试请求：verify -> relay -> settle
    await x402_resource_server.verify(request, route.payment_option)
    response = await provider_adapter.call(route, request)
    if response.status_code < 400:
        await x402_resource_server.settle(...)
    return response
```

---

### 问题 2（高）：§ 9.2 组件列表与 § 17 代码结构不一致

**位置：** § 9.2 vs § 17

§ 9.2 列出了 8 个内部组件：

```
2. platform/control
3. platform/gateway
4. platform/provider_registry
5. platform/manifest_compiler
6. platform/provider_adapter
7. platform/ledger
8. platform/audit
```

但 § 17 代码结构中，这些组件的边界不清晰：

- `platform/control/manifests.py` 和 `platform/registry/manifest.py` 是两个文件——职责是什么关系？
- `manifest_compiler` 在 § 9.2 是独立组件，但 § 17 没有对应目录，逻辑去哪里了？
- `platform/gateway/routes.py` 和 `platform/gateway/router.py` 分别是什么？

**建议澄清映射关系，例如：**

```
§ 9.2 组件            → § 17 代码位置
platform/control      → platform/control/
manifest_compiler     → platform/registry/publisher.py（编译逻辑在 publish 时执行）
provider_adapter      → platform/gateway/adapters.py
provider_registry     → platform/registry/
ledger                → platform/ledger/
audit                 → platform/audit/
```

或者干脆把 § 9.2 的组件划分与 § 17 的目录结构对齐，二选一作为权威。

---

### 问题 3（高）：provider 控制平面的认证方式仍未定义

**位置：** § 8.1、§ 9.2

V3 依然没有说明 provider 如何认证到控制平面。控制平面的接口（注册、提交 manifest、查账本）全都需要知道"是哪个 provider 在操作"，否则：

- 任何人都可以替另一个 provider 提交 manifest
- 任何人都可以修改已发布的接口
- 账本查询没有隔离

**Phase 1 最简可行方案（建议直接写入计划）：**

```
控制平面 API Key 认证：
- provider 注册时平台颁发 API Key（格式：Bearer prov_key_<random>）
- 所有控制平面操作必须携带 Authorization: Bearer <key>
- key 与 provider_id 绑定，禁止操作其他 provider 的资源
- Phase 1 key 明文存储（SHA256 hash），Production 再升级
```

---

### 问题 4（中）：`auth_mode` 字段定义缺失

**位置：** § 6.2 PaidInterfaceManifest

manifest 里有 `auth_mode` 字段，但 V3 没有说明：

- 支持哪些 auth_mode 枚举值（`none`？`bearer`？`api_key`？）
- 平台在调用 provider upstream 时如何根据 auth_mode 注入认证凭据
- provider 的认证密钥存储在哪里（平台侧，在 manifest 里，还是在 provider 注册信息里）

**关键问题：**

如果 provider upstream 需要 Bearer Token 才能访问，provider 在提交 manifest 时把 token 也一起提交吗？
如果是，这个 token 如何安全存储（不能明文写在 manifest 里）？

**建议 Phase 1 最小化处理：**

```
Phase 1 只支持 auth_mode = none（provider upstream 无需额外认证）
```

并在 § 20 的默认值中补充第 11 条：

```
11. Phase 1 只支持 auth_mode = none，provider upstream 必须是公开可访问的接口。
```

---

### 问题 5（中）：header 过滤规则没有定义具体列表

**位置：** § 13.4

> 只对 hop-by-hop 和安全敏感 header 做过滤或重写

但没有给出具体列表，实现时会有歧义。

**建议补充最小 header 过滤规则：**

转发到 provider upstream 时，需要过滤（不转发）的 header：

```
# Hop-by-hop（RFC 7230 规定不得转发）
Connection, Keep-Alive, Transfer-Encoding, TE, Trailers, Upgrade,
Proxy-Authorization, Proxy-Authenticate

# 平台自身的安全 header（不能泄露给 provider）
Authorization（如控制平面 API Key 混入了请求头）
X-PAYMENT-SIGNATURE（不需要转发给 provider，provider 不感知 x402）

# 建议添加（可能泄露 buyer 真实 IP 策略）
X-Forwarded-For（是否转发由平台策略决定，需明确）
```

返回给 buyer 时，需要过滤（不从 provider 响应透传）的 header：

```
# Hop-by-hop 同上
# provider 内部实现细节（可选过滤）
Server, X-Powered-By（视安全策略决定）
```

---

### 问题 6（中）：Phase 1 provider 内部重试策略未定义

**位置：** § 14.3、§ 10.1

§ 14.3 说"平台内部对 provider 的重试会产生新的 invocation_id"，但没有说 Phase 1 是否实现内部重试，以及重试策略是什么。

对于 `read_only` 接口，重试是安全的，但：

- 重试触发条件是什么？（5xx？timeout？网络错误？）
- 最大重试次数？
- 重试间隔？

**建议：**

Phase 1 明确不做内部重试，`InvocationRecord` 只记一次调用结果。如果 provider 失败，平台直接返回错误给 buyer，不重试。

这样可以把重试逻辑延后，同时让 1:N 的基数关系在 Phase 1 实际上退化为 1:1（简化实现）。

---

### 问题 7（低）：`two_phase` 完全没有接口占位草案

**位置：** § 10.2、§ 18 Phase 4

Phase 4 的交付物包含"two_phase 协议草案"，但 § 10.2 中只描述了流程，没有定义 provider 需要实现的接口规范（prepare/commit/rollback 的 HTTP method、URL 约定、请求/响应格式）。

**这不是 Phase 1 的问题，但建议在 § 10.2 中加一行占位说明：**

> two_phase 要求 provider 实现平台规定的三个接口（prepare / commit / rollback），具体接口规范将在 Phase 4 设计文档中定义。provider 在接入时无需关心，但未来升级时需要按规范实现。

防止 Phase 4 开始时 provider 因接口规范不明而需要大规模返工。

---

## 三、Phase 1 开工前的最终确认清单

基于本轮讨论，开工前需要拍板的问题：

| # | 问题 | 状态 | 建议 |
|---|---|---|---|
| 1 | x402 协议层实现方案 | **未决定** | 推荐方案 B（SDK 底层 API + 手动 verify/settle） |
| 2 | § 9.2 与 § 17 代码结构对齐 | **未解决** | 二选一作为权威，删除另一个 |
| 3 | 控制平面认证方式 | **未定义** | Phase 1 用 API Key，bearer token 绑定 provider_id |
| 4 | auth_mode 支持范围 | **未定义** | Phase 1 只支持 none |
| 5 | header 过滤规则 | **未定义** | 补充具体列表到 § 13.4 |
| 6 | Phase 1 内部重试策略 | **未定义** | 明确 Phase 1 不做内部重试 |

---

## 四、本轮讨论后 plan_v3.md 的建议修改

1. **§ 4 新增 4.7**：x402 协议层实现策略（采用方案 B，手动 verify/settle）
2. **§ 9.2 与 § 17 对齐**：选一个为准，删除另一个的歧义
3. **§ 8.1 或新增 § 8.0**：控制平面认证方式（Phase 1：API Key）
4. **§ 13.4 补充**：header 过滤具体列表
5. **§ 20 新增第 11 条**：Phase 1 只支持 auth_mode = none
6. **§ 20 新增第 12 条**：Phase 1 不做 provider 内部重试
