# X402 平台协议 V3 讨论文档

时间：2026-03-13
状态：进行中，供多方讨论

---

## 背景

本文档基于 `plan_v3.md` 的评审讨论，记录已达成的共识和仍需讨论的问题，供后续讨论使用。

参考文件：
- `plan_v2.md`：单 seller 接入 x402 的基础方案
- `plan_v3.md`：升级为支持第三方发布收费接口的平台协议
- `review_v3.md`：V3 评审意见（详细问题列表）

---

## 一、已达成的共识

### 1.1 平台定位：中转协议（Relay Protocol）

**这是 V3 最核心的定位确认。**

平台的角色是 x402 协议中转层，不是让 provider 自己实现 x402：

```text
Buyer  <--->  Platform (x402 layer)  <--->  Provider (普通 HTTP)
```

具体含义：
- **buyer 视角**：只与平台交互，平台负责发 402、验证支付、转发请求
- **provider 视角**：收到的是平台发来的普通 HTTP 请求，完全不感知 x402 协议
- **平台**：承担全部 x402 协议复杂度，自己是 x402 的 seller，同时是 provider 的 caller

**直接推论：**
- provider 接入门槛低，只需要提供普通 REST API
- x402 协议细节对 provider 完全透明
- 平台是唯一的协议责任方

---

### 1.2 控制平面 + 数据平面分离

平台有两类接口，职责完全不同：

```text
控制平面 (Control Plane) — provider 使用
  ├── POST /platform/providers                       # provider 注册
  ├── POST /platform/providers/{id}/manifests        # 提交 manifest
  ├── GET  /platform/providers/{id}/manifests        # 查询已发布接口
  ├── PUT  /platform/providers/{id}/manifests/{iid}  # 更新 / 下线
  └── GET  /platform/ledger/...                      # 账本查询

数据平面 (Data Plane) — buyer 使用
  └── /* (通配符路由)   # x402 relay → provider upstream
```

**认证分离：**
- 控制平面：provider 用 API Key 认证，操作自己的注册信息
- 数据平面：buyer 走 x402 流程，不需要平台账号

**代码组织建议：**

```text
platform/
├── control/          # 控制平面
│   ├── app.py
│   ├── providers.py  # 注册、管理
│   └── manifests.py  # 提交、校验、发布
└── gateway/          # 数据平面
    ├── app.py
    ├── router.py     # 通配符路由 + 内部分发
    └── adapters.py   # relay 到 upstream
```

**数据平面动态路由实现策略（已确认方向）：**

FastAPI 不原生支持运行时添加路由，Phase 1 采用：

```
通配符路由 + 内部分发
@app.api_route("/{full_path:path}") 匹配所有路径
内部按 PublishedRoute 表查找对应 provider upstream 并转发
```

---

### 1.3 继续沿用的 V2 共识

- buyer 采用显式 `402 → approval → create_payment_payload → retry` 控制流
- 幂等主键收敛到 `payment-identifier.info.id`
- POC 采用 Direct-to-Provider（pay_to 直接写 provider 地址）
- Settlement 超时写 `unknown`，不自动重试

---

## 二、需要继续讨论的问题

### 问题 A（高）：SSRF 防护策略

**背景：**
`upstream_target` 由第三方 provider 提交，平台会直接向该地址发起 HTTP 请求。在中转协议模型下，平台是真正的 HTTP relay，SSRF 风险更加核心。

**当前状态：** 未决定

**待讨论：**
1. Phase 1 是否要加 SSRF 防护？还是只在内部测试环境中信任所有 provider？
2. 如果要加，最小防护规则是什么？

**建议的最小防护规则（供讨论）：**
```
- 必须 HTTPS（POC 可豁免 localhost）
- 禁止私有网段：10.x / 172.16-31.x / 192.168.x / 127.x / 169.254.x
- 禁止非 HTTP/HTTPS 协议
- DNS 解析后再校验 IP 段（防止 DNS rebinding）
```

---

### 问题 B（高）：execution_mode × interface_type 合法组合矩阵

**背景：**
manifest validator 需要知道哪些组合合法，但 V3 只定义了负向规则，没有完整矩阵。

**待确认的合法矩阵（供讨论）：**

| interface_type | proxy_after_verify | two_phase | provider_managed |
|---|---|---|---|
| `read_only` | ✓ | 不必要 | ✓ |
| `idempotent_write` | ✓ | ✓ | ✓ |
| `effectful_write` | ✗ | ✓ | ✓ |

**附加问题：**
- `two_phase` 在 Phase 4 前是否应被 validator 直接拒绝（返回"暂不支持"），防止 provider 提交后平台无法执行？

---

### 问题 C（高）：InvocationRecord vs SettlementLedgerEntry 基数关系

**背景：**
两个对象都有 `payment_id`，但关系未定义，影响 ledger 表结构和对账逻辑。

**待确认的语义（供讨论）：**
```
payment_id : SettlementLedgerEntry = 1:1（支付只结算一次）
payment_id : InvocationRecord = 1:N（平台到 provider 的调用可能有内部重试）
invocation_id 是每次 provider 调用的唯一实例标识
```

**附加问题：**
- 平台对 provider 做内部重试时，是生成新的 `invocation_id` 还是在同一条记录上更新状态？

---

### 问题 D（中）：provider upstream 响应是否原样透传给 buyer？

**背景：**
中转协议下，平台把 provider 的响应转发给 buyer，但没有说明是否做格式转换。

**两种选项：**

| 选项 | 描述 | 代价 |
|---|---|---|
| 透明透传 | provider 响应原样转发给 buyer | 简单，但 buyer 看到的是 provider 的原始格式 |
| 平台统一格式 | 平台对响应做 envelope 包装 | 复杂，但 buyer 体验一致 |

**影响：**
- manifest 里的 `response_schema` 描述的是 provider 返回的格式，还是 buyer 收到的格式？
- 如果两者不同，平台需要响应映射能力

**建议先确认 Phase 1 是否透明透传，再决定 response_schema 语义。**

---

### 问题 E（中）：manifest 版本升级与价格变更行为

**背景：**
manifest 有 `version` 字段，但没有定义升级行为。其中价格变更最需要关注：
- buyer 拿着旧价格签名的 payload 去 verify，如果平台价格已变更，facilitator 会拒绝

**待讨论：**
1. price 变更是否必须发布新版本 manifest？
2. 旧版本是否有过渡期（继续服务已有请求）？
3. 多版本并存在 Phase 几实现？

---

### 问题 F（中）：settle 失败但 provider 已执行的处理

**背景：**
`proxy_after_verify` 执行顺序：verify → call provider → settle

当 provider 调用成功但 settle 失败时：
- provider 已提供服务
- 链上资金没有被 settle
- buyer 已签名付款但 settle 没成功

**建议行为（供讨论）：**
```
- settlement_status = 'unknown'
- fulfillment_status = 'succeeded'
- 返回 503 给 buyer
- 记录审计：已执行 provider 但 settle 失败
- 不自动重试 settle
- 等待人工对账
```

---

### 问题 G（低）：signer 代码归属

**背景：**
V2 有 `buyer/signer.py`，V3 代码组织中消失了，但安全设计里仍提到 signer 边界。

**待确认：**
- signer 逻辑并入 `buyer/skill.py`？
- 还是保留独立 `buyer/signer.py`（Production 升级时替换边界更清晰）？

---

## 三、§ 20 新增待拍板问题

在 V3 § 20 原有 5 件事基础上，新增：

6. **SSRF 防护**：Phase 1 是否需要，还是仅限内部环境暂不处理？
7. **provider upstream 响应**：透明透传还是平台统一格式？
8. **two_phase**：Phase 4 前是否在 validator 层直接拒绝？
9. **signer 代码位置**：并入 skill.py 还是保留独立文件？
10. **控制平面与数据平面**：同一个 FastAPI app 还是两个独立服务？（Phase 1 建议同一个 app，Production 可拆）

---

## 四、Phase 1 当前可启动范围（再次确认）

基于中转协议定位和控制平面 + 数据平面分离，Phase 1 最小闭环：

```
1. provider 通过控制平面 API 注册并提交 read_only manifest
2. 平台校验 manifest，写入 PublishedRoute 表
3. buyer 调用数据平面通配符入口
4. 平台返回 402
5. buyer 确认、创建 payload、重试
6. 平台 verify → relay 到 provider upstream → settle
7. InvocationRecord + SettlementLedgerEntry 写入
8. 审计日志覆盖关键路径
```

**前提条件（必须在开工前拍板）：**
- 问题 A（SSRF）有明确态度
- 问题 B（合法组合矩阵）已定义
- 问题 D（响应透传策略）已确认
