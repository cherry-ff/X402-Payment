# plan_v3.md 讨论意见

审阅时间：2026-03-13

整体评价：V3 完成了从"单 seller 接入"到"平台协议"的关键升级，三方角色划分清晰，接口类型分级、执行模式分层的设计思路是对的。以下是需要进一步讨论的问题，按严重程度排列。

---

## 一、必须在编码前解决的问题

---

### 问题 1：`upstream_target` 存在 SSRF 攻击面

**位置：** § 6.2 PaidInterfaceManifest、§ 8.3 manifest 示例

**问题：**

manifest 中的 `upstream_target` 是由第三方 provider 提交的任意 URL。如果平台不加验证直接向该 URL 发起 HTTP 请求，恶意 provider 可以提交内网地址（如 `http://169.254.169.254/`、`http://10.0.0.1/`），导致平台 gateway 被用来探测内网或访问云服务的 metadata 接口。

这是一个经典 SSRF（Server-Side Request Forgery）攻击场景。

**建议在 § 8.2 manifest 校验规则中明确：**

```
upstream_target 校验规则：
- 必须是 HTTPS（POC 可允许 HTTP localhost 例外）
- 禁止 IP 地址（或仅允许白名单 IP）
- 禁止私有网段：10.x, 172.16-31.x, 192.168.x, 127.x, 169.254.x
- 禁止 file://, ftp://, 其他非 HTTP 协议
- 建议在 manifest_validator 中做 DNS 解析后的 IP 段检查
```

**严重程度：** 高（安全漏洞，必须在平台对外开放前解决）

---

### 问题 2：FastAPI 动态路由加载没有说明实现策略

**位置：** § 13.3、§ 17 代码组织

**问题：**

§ 13.3 说"gateway 在运行时加载已发布的 PublishedRoute"，但 FastAPI 的路由默认在启动时注册，运行时不能直接添加新路由。

当 provider 发布新 manifest 后，gateway 如何感知？有三种主要策略，各自代价不同：

| 策略 | 实现方式 | 代价 |
|---|---|---|
| 重启 gateway | manifest 发布触发重新加载 app | 简单，但有短暂服务中断 |
| 通配符路由 + 内部分发 | `@app.api_route("/{full_path:path}")` 匹配所有路径，内部按 PublishedRoute 表分发 | POC 友好，但失去 OpenAPI 自动文档 |
| 动态 APIRouter 挂载 | 运行时 `app.include_router()` + `app.router.rebuild()` | 可行但 FastAPI 不保证稳定 |

**建议：**

Phase 1 明确选择"通配符路由 + 内部分发"，这是 POC 最简单的实现，避免为动态路由注册写复杂框架代码。在 § 9 或代码组织中补充说明。

**严重程度：** 高（直接影响 Phase 1 架构选择）

---

### 问题 3：`execution_mode × interface_type` 合法组合矩阵未定义

**位置：** § 8.2 manifest 校验规则

**问题：**

§ 8.2 只说了两条负向规则：
- `effectful_write` 不得使用 `proxy_after_verify`
- 没有幂等保证的接口不得标成 `idempotent_write`

但没有给出完整的合法组合矩阵。实现 manifest validator 时会面临空白区。

**建议在 § 8.2 补充合法组合矩阵：**

| interface_type | proxy_after_verify | two_phase | provider_managed |
|---|---|---|---|
| `read_only` | ✓ | 不必要 | ✓ |
| `idempotent_write` | ✓ | ✓ | ✓ |
| `effectful_write` | ✗ | ✓ | ✓ |

同时建议补一条规则：`two_phase` 在 Phase 4 前应被 manifest validator 拒绝（返回明确的"暂不支持"错误），防止 provider 提交 two_phase manifest 进入 published 状态但平台没有能力执行。

**严重程度：** 高（直接影响 manifest validator 实现）

---

### 问题 4：`InvocationRecord` 与 `SettlementLedgerEntry` 的关系未定义

**位置：** § 6.4、§ 6.5

**问题：**

两个对象都有 `payment_id`，但没有说明它们之间的基数关系：

- 同一个 `payment_id` 是否可以对应多条 `InvocationRecord`？
  - 例如：buyer 第一次调用 provider 失败，重试后成功，两次都对应同一 `payment_id`
- `SettlementLedgerEntry` 是否一定是 1:1 于 `payment_id`？

如果不明确，ledger 查询、对账逻辑和幂等去重都会有歧义。

**建议明确语义：**

```
payment_id : SettlementLedgerEntry = 1:1（支付只结算一次）
payment_id : InvocationRecord = 1:N（平台侧的 provider 调用可能有重试）
invocation_id 才是每次 provider 调用的唯一实例标识
```

如果接受以上语义，还需要说明：当平台因 provider 失败做内部重试时，是否生成新的 `invocation_id`，还是在同一条记录上更新状态。

**严重程度：** 高（影响 Phase 2 ledger 实现）

---

## 二、需要在 Phase 1 启动前明确的问题

---

### 问题 5：provider 认证方式未定义

**位置：** § 8.1 provider 接入流程

**问题：**

§ 8.1 描述了 provider 注册→提交 manifest→平台校验→发布的流程，但没有说明：

- provider 如何认证自己的身份？
- manifest 提交是调用哪种 API？（REST API？管理后台？CLI 工具？）
- 不同 provider 是否有隔离的操作空间（避免 provider A 修改 provider B 的 manifest）？

如果 Phase 1 是单 provider 试点，可以先用最简单方案（如配置文件或 API key），但需要明确写出来，避免实现时默认"无认证"。

**建议：** 在 § 8.1 补充 POC 认证方式。最小可行方案：

```
POC：provider 提交 manifest 使用 API Key（Bearer Token），
     platform 在 provider 注册时颁发，
     manifest 操作必须携带对应 provider 的 key。
```

**严重程度：** 中（安全基线，Phase 1 前必须有答案）

---

### 问题 6：manifest 版本升级策略缺失

**位置：** § 6.2 PaidInterfaceManifest（`version` 字段）

**问题：**

manifest 有 `version` 字段，但 V3 没有讨论版本升级行为：

- provider 提交新版本 manifest 时，旧版本是否继续服务 in-flight 请求？
- 平台是否支持多版本并存？
- 价格变更是否需要特殊处理（如提前公告）？

这不是首版必须解决的全部问题，但**价格变更**这一点必须在 Phase 1 明确：

> 如果 provider 在 manifest 发布后修改了 `price`，正在处理中的支付（用旧价格签名的 payload）是否还有效？

x402 协议层对价格的验证是在 verify 时，facilitator 会校验 payload 中的金额是否与 `PaymentRequired` 一致。如果平台 manifest 价格更新了但 buyer 还在用旧的 `PaymentRequired`，verify 会失败。需要说明平台在这种情况下的行为。

**建议：** 在 § 8.2 补充一条规则：

> `price` 字段变更需要发布新版本 manifest，旧版本在过渡期内继续提供服务，新价格从新版本发布后的新请求生效。

**严重程度：** 中（不说清楚会在 Phase 2 踩坑）

---

### 问题 7：`proxy_after_verify` 中的 settle 失败场景

**位置：** § 4.2、§ 10.1

**问题：**

V3 § 4.2 已经正确指出了 middleware 的执行顺序：

```
verify → 调用 provider upstream → settle
```

但 § 10.1 对 `proxy_after_verify` 的描述里没有写清楚：当 **provider 调用成功但 settle 失败**时平台的行为。

这是一个关键的"paid but not settled"场景：

- provider 已经提供了服务
- buyer 的链上资金还在，没有被 settle
- 从 buyer 视角看，他们付了款（签名了 payload），但 settle 没成功
- 从 provider 视角看，他们提供了服务，但收款没确认

**建议在 § 10.1 补充：**

```
settle 失败时：
- 平台写入 settlement_status='unknown'，fulfillment_status='succeeded'
- 返回 503 给 buyer，不是 500（503 语义：服务暂时不可用，可能是暂态）
- 审计记录：已执行 provider 但 settle 失败
- 不自动重试 settle
- 等待人工对账
```

这个场景与 V2 中的 settle 失败场景相同，但在平台化之后影响范围扩大到了 provider 侧，需要专门说明。

**严重程度：** 中（Phase 1 happy path 之外的必要边界）

---

### 问题 8：`signer.py` 从代码组织中消失

**位置：** § 17 代码组织

**问题：**

V2 代码组织中有 `buyer/signer.py`，V3 的 § 17 中 buyer 目录只剩下：

```
buyer/
├── skill.py
└── approval.py
```

但 V3 § 16.3 仍然说"POC signer 不等同于生产级边界"，意味着 signer 逻辑还在，只是代码组织没有说明去哪了。

是合并进 `skill.py` 了，还是省略了？需要明确，否则实现时会疑惑。

**建议：** 在 § 17 明确 signer 的归属，例如：

```
buyer/
├── skill.py        # 显式 402 编排（包含 signer 封装，POC 阶段）
└── approval.py
```

或者保留单独文件 `buyer/signer.py`，这样 Production 升级时替换边界更清晰。

**严重程度：** 低（代码组织问题，但影响 Phase 1 实现一致性）

---

## 三、补充讨论点

---

### 讨论点 A：`two_phase` 协议草案应提前占位

**位置：** § 10.2、§ 18 Phase 4

**问题：**

V3 将 `two_phase` 推迟到 Phase 4，这是合理的，但 Phase 4 的交付物只列了"两阶段协议草案"——这意味着 Phase 4 开始时还要设计 provider prepare/commit 接口规范，届时所有已接入的 provider 都需要重新评估是否支持，接入成本很高。

**建议：** 在 § 10.2 中提前定义 `two_phase` 的接口草案（哪怕是最简版），让 provider 在接入时就知道未来需要支持什么：

```
two_phase 最小接口要求（占位草案）：
- POST /prepare   -> { prepare_id, expires_at, ...}
- POST /commit    -> { success, result }
- POST /rollback  -> { success }
```

这样 Phase 4 的工作就从"设计协议"变成"实现协议"，provider 也可以提前准备。

---

### 讨论点 B：gateway 可用性应明确作为 Production 升级项

**位置：** § 17、§ 19（或新增 Production Upgrade Path）

V3 与 V2 相比，platform gateway 成了所有 buyer 请求的单一入口，单点风险比 V2 更高。V3 目前完全没有提到这个问题。

建议在文档中明确标注（哪怕只是一行）：

> **Platform gateway 的高可用（多实例、负载均衡、健康检查）是 Production 升级项，首版 POC 不做，但需要知道这是 Production 前必须补齐的。**

---

### 讨论点 C：`InvocationRecord.http_status` 语义需要澄清

**位置：** § 6.4

`http_status` 字段含义不清楚：

- 是 provider upstream 返回给平台的状态码？
- 还是平台返回给 buyer 的状态码？

两者在 proxy 场景下通常不同（provider 返回 200，平台可能因为 settle 失败而对 buyer 返回 503）。

建议将字段名拆分为：
- `upstream_http_status`：provider 返回给平台的
- `buyer_http_status`：平台返回给 buyer 的

---

## 问题汇总

| # | 问题 | 严重程度 | 涉及章节 | 影响阶段 |
|---|---|---|---|---|
| 1 | upstream_target SSRF 风险 | 高 | § 6.2, § 8.2 | Phase 1 前 |
| 2 | 动态路由加载策略未定 | 高 | § 13.3 | Phase 1 |
| 3 | execution_mode × interface_type 合法矩阵缺失 | 高 | § 8.2 | Phase 1 |
| 4 | InvocationRecord vs SettlementLedger 基数关系 | 高 | § 6.4, § 6.5 | Phase 2 |
| 5 | provider 认证方式未定义 | 中 | § 8.1 | Phase 1 前 |
| 6 | manifest 价格变更行为未定义 | 中 | § 6.2, § 8.2 | Phase 2 |
| 7 | proxy_after_verify 的 settle 失败场景 | 中 | § 10.1 | Phase 1 |
| 8 | signer.py 代码归属消失 | 低 | § 17 | Phase 1 |
| A | two_phase 协议草案应提前占位 | 讨论 | § 10.2 | Phase 4 |
| B | gateway 可用性需标注为 Production 升级项 | 讨论 | § 17 | Production |
| C | InvocationRecord.http_status 语义需拆分 | 讨论 | § 6.4 | Phase 2 |

---

## 需要现在拍板的新增问题（补充 § 20）

在 § 20 的 5 件事基础上，补充以下需要拍板的问题：

6. **动态路由加载策略**：Phase 1 是否采用"通配符路由 + 内部分发"？
7. **upstream_target 安全策略**：是否加 SSRF 防护，还是 Phase 1 信任所有 provider（仅限内部测试）？
8. **provider 认证**：Phase 1 是否需要 API Key，还是暂时无认证（仅限本地开发）？
9. **signer 代码位置**：V3 中 signer 是并入 skill.py 还是保留独立文件？
