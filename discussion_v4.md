# X402 平台协议 V4 讨论

时间：2026-03-13
基于：plan_v4.md（Platform-Collect 为默认结算模式）

V4 的结构性升级是从 Direct-to-Provider 切换到 Platform-Collect。这个决策带来了一批新问题，以下按优先级排列。

---

## 一、Phase 1 开工前必须解决的问题

---

### 问题 1：manifest 的 `pay_to` 字段语义不清

**位置：** § 6.2、§ 8.3

§ 6.2 说：

> `pay_to`（在 `Platform-Collect` 下由平台收款地址覆盖）

§ 8.3 的 manifest 示例里写的是：

```json
"pay_to": "0xPlatformTreasury"
```

**矛盾：**

- 如果 provider 提交 manifest 时要写平台地址，他怎么知道这个地址？（不同环境地址不同，provider 无法提前知道）
- 如果写 provider 自己的地址，平台在编译时覆盖成平台地址，那 manifest 里的 `pay_to` 实际上是被忽略的
- 如果干脆留空，由平台自动填充，字段定义就需要允许 null

**三种处理方式，需要拍板一种：**

| 方式 | 描述 | 影响 |
|---|---|---|
| A：Provider 写平台地址 | manifest 示例当前的做法 | provider 需要知道平台地址，换环境要改 manifest |
| B：Provider 写自己地址，平台编译时覆盖 | 覆盖逻辑在 manifest_compiler 里 | provider 和 direct-to-provider 写法一样，但实际无效，容易误解 |
| C：Platform-Collect 下 `pay_to` 留空，平台自动注入 | 字段语义清晰 | 需要 validator 允许此字段为空，编译时从配置注入 `X402_TREASURY_ADDRESS` |

**建议：** 方案 C 最干净，同时在 § 8.2 validator 规则里明确：

> Platform-Collect 模式下，`pay_to` 字段必须为空；manifest_compiler 在编译时从 `X402_TREASURY_ADDRESS` 注入。

---

### 问题 2：`platform_fee` 计算方式未定义

**位置：** § 6.6 ProviderPayoutEntry、§ 15.3

ProviderPayoutEntry 有 `gross_amount / platform_fee / net_amount`，但没有说明：

- `platform_fee` 怎么算？（固定金额？百分比？梯度费率？）
- 费率在哪里配置？（全局配置？provider 级别？manifest 级别？）

**这不是实现细节，是业务规则，必须在开工前定义。**

**建议 Phase 1 最简方案：**

```
platform_fee = gross_amount × PLATFORM_FEE_RATE
net_amount = gross_amount - platform_fee
```

其中 `PLATFORM_FEE_RATE` 是平台全局配置，Phase 1 用单一费率。

需要补充到 § 20 默认值，例如：

> 14. Phase 1 platform_fee 采用全局费率 `PLATFORM_FEE_RATE`，计算方式为 `gross_amount × fee_rate`，配置于 `shared/config.py`。

---

### 问题 3：控制流缺少 `ProviderPayoutEntry` 创建步骤

**位置：** § 9.1.1

当前 Gateway 控制流：

```
6. provider 成功（< 400）→ settle_payment
7. settle 失败 → 503 + unknown
```

settle 成功后没有写明创建 `ProviderPayoutEntry`。这是 Platform-Collect 的核心动作之一：平台收到资金后，必须立即给 provider 记一笔应付账款。

**建议在 step 6 之后补充：**

```
6a. settle 成功 → 创建 ProviderPayoutEntry
    gross_amount = manifest.price
    platform_fee = gross_amount × PLATFORM_FEE_RATE
    net_amount = gross_amount - platform_fee
    payout_status = accrued
```

不补这一步，Platform-Collect 的内部记账就是空的。

---

### 问题 4：§ 11.2 "不能开工"范围与 Phase 1 矛盾

**位置：** § 11.2

§ 11.2 "现在还不能直接开工的范围"里写着：

> - 平台抽成和 provider 分账

但 V4 的 Phase 1 现在就是 Platform-Collect，即平台代收并按 `gross / fee / net` 记账，`platform_fee` 本质上就是抽成。

**建议修改 § 11.2，把这一条替换为：**

> - provider 自动 payout（Phase 1 只做手工 payout）
> - 多费率、梯度抽成、provider 协商费率

---

### 问题 5：`ProviderPayoutEntry` 缺少 `asset` 和 `network` 字段

**位置：** § 6.6

当前 ProviderPayoutEntry 字段：

```
gross_amount, platform_fee, net_amount, payout_status, payout_ref ...
```

金额字段没有 `asset` 和 `network`。在单 network 单 asset 的 Phase 1 可以从关联的 SettlementLedgerEntry 推断，但：

- 对账时需要跨表 join
- 未来多 network 时会出问题

**建议直接在 ProviderPayoutEntry 加两个字段：**

```
- asset      # e.g. "USDC"
- network    # e.g. "eip155:84532"
```

---

## 二、需要在 Phase 1 中明确的中优先级问题

---

### 问题 6：`ProviderPayoutEntry` 状态机转换条件未定义

**位置：** § 6.6

当前状态枚举：

```
accrued → payable → paid / failed / held
```

但没有说明：

- `accrued → payable` 的触发条件是什么？（时间到期？金额超阈值？人工审批触发？）
- `held` 状态什么时候使用？（风控拦截？纠纷？provider 被暂停？）
- `failed` 后是否允许重新发起 payout？

**建议 Phase 1 最简状态机：**

```
accrued  → （人工触发批准）→ payable
payable  → （执行链上转账）→ paid
payable  → （转账失败）    → failed
accrued  → （provider 被暂停或违规）→ held
```

Phase 1 不需要自动化 `accrued → payable`，由运营人员手动触发即可。

---

### 问题 7：手工 payout 流程没有定义

**位置：** § 18 Phase 1 交付物

Phase 1 交付物里有：

> - provider 手工 payout 流程说明

但文档里没有说这个流程是什么。即使是手工流程，也需要明确：

- 谁有权限发起 payout？（平台运营人员，通过什么入口？）
- 发起时需要确认哪些信息？（provider_id、net_amount、目标地址、asset）
- 执行后如何记录？（更新 payout_status → paid，写 payout_ref）
- 失败了怎么处理？

**建议 Phase 1 最小手工 payout 流程：**

```
1. 运营从控制平面查询 payable 余额（GET /platform/admin/payout-queue）
2. 人工链上转账（链外操作）
3. 通过 API 确认完成（POST /platform/admin/payouts/{payout_entry_id}/confirm）
   - 提交 payout_ref（链上 tx_hash 或外部转账凭证）
   - 平台更新 payout_status = paid
```

这个流程需要一个 `/platform/admin/*` 的最小 admin API，目前代码组织中没有体现。

---

### 问题 8：buyer 确认界面需要更新说明

**位置：** § 12 Buyer 侧延续方案

V4 切换到 Platform-Collect 后，buyer 在确认支付时看到的 `pay_to` 是平台地址，不再是 provider 地址。

这对 buyer 的 ApprovalContext 有影响——buyer 不知道他付的钱是通过平台中转，还是直接付给了一个不知名的地址。

这是一个**信任透明度问题**，V4 没有提到。

**建议在 § 12 补充：**

> buyer 的确认界面应在 `pay_to` 旁边显示平台身份标识（如平台名称或 "Platform Treasury"），并标注这是平台代收模式，让 buyer 知道资金流向。

---

## 三、补充讨论点

---

### 讨论点 A：链上余额对账机制

Platform-Collect 让平台成为资金责任方，平台地址会持续累积 USDC。但 V4 没有提到：

- 平台如何确认链上资金已到账（仅凭 tx_hash？还是需要定期轮询链上余额？）
- settle 成功但链上迟迟未到账该怎么处理？

Phase 1 可以先依赖 facilitator 的 settle 结果（settle 返回 success 即认为到账），但建议在 § 15 或 § 16.7 里明确这一假设，作为 Production 升级时需要补齐的点。

---

### 讨论点 B：`gateway/routes.py` 与 `gateway/router.py` 职责仍不清晰

**位置：** § 17 代码结构

```
platform/gateway/
├── app.py
├── router.py
├── routes.py      ← 这两个文件有什么区别？
└── adapters.py
```

`router.py` 和 `routes.py` 同时存在，但职责没有说明。在通配符路由 + 内部分发模式下，建议明确：

```
router.py  → 定义通配符路由 /relay/{full_path:path}，处理 x402 层（verify/settle）
routes.py  → 运行时维护 PublishedRoute 的内存索引，提供 match(method, path) 方法
adapters.py → 调用 provider upstream 的 HTTP 客户端封装
```

---

## 四、问题汇总

| # | 问题 | 优先级 | 影响阶段 |
|---|---|---|---|
| 1 | manifest pay_to 字段语义 | 高 | Phase 1 开工前 |
| 2 | platform_fee 计算方式 | 高 | Phase 1 开工前 |
| 3 | 控制流缺 ProviderPayoutEntry 创建步骤 | 高 | Phase 1 |
| 4 | § 11.2 与 Phase 1 范围矛盾 | 高 | 文档一致性 |
| 5 | ProviderPayoutEntry 缺 asset/network | 高 | Phase 1 |
| 6 | payout 状态机转换条件 | 中 | Phase 1 |
| 7 | 手工 payout 流程 + admin API | 中 | Phase 1 |
| 8 | buyer 确认界面 pay_to 透明度 | 中 | Phase 1 |
| A | 链上余额对账机制 | 讨论 | Production |
| B | router.py vs routes.py 职责区分 | 讨论 | Phase 1 实现 |

---

## 五、写回 plan_v4.md 的建议修改

1. **§ 6.2**：明确 Platform-Collect 下 `pay_to` 由 manifest_compiler 从 `X402_TREASURY_ADDRESS` 注入，provider 提交时留空
2. **§ 6.6**：ProviderPayoutEntry 补充 `asset` 和 `network` 字段
3. **§ 9.1.1**：控制流 step 6 后补充创建 ProviderPayoutEntry 的步骤
4. **§ 11.2**：修正"平台抽成"为"自动 payout / 多费率"，与 Phase 1 实际范围对齐
5. **§ 12**：补充 buyer 确认界面 pay_to 显示规则
6. **§ 17**：补充 router.py / routes.py 职责说明
7. **§ 20 新增第 14 条**：platform_fee 全局费率计算方式
