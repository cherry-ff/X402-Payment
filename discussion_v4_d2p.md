# Direct-to-Provider 决策讨论

时间：2026-03-13
结论：支持 Direct-to-Provider 作为当前默认模式，理由充分，但有几个新问题需要讨论。

---

## 一、为什么 Direct-to-Provider 是正确选择

### 1.1 与 x402 协议设计意图一致

x402 exact v2 的原生设计就是 buyer → facilitator → provider 的直接结算路径。`pay_to` 字段的语义本来就是"这笔钱直接给谁"。Platform-Collect 是对这个字段的语义劫持，需要额外的协议层解释，而 Direct-to-Provider 不需要。

### 1.2 平台的核心价值不在于持有资金

平台的真正价值是：

- 统一的 x402 paywall 入口（buyer 不需要理解每个 provider 的协议细节）
- Provider 注册与接口发布基础设施（registry + manifest + routing）
- 全链路审计（谁付了、付给谁、付了多少、调用成功了没有）
- 幂等与状态追踪（settlement / invocation ledger）

这些价值不依赖平台持有资金。

### 1.3 Platform-Collect 引入的复杂度远超 Phase 1 目标

上轮讨论已经验证：Platform-Collect 需要解决 `pay_to` 注入语义、`platform_fee` 计算规则、`ProviderPayoutEntry` 状态机、手工 payout 流程、treasury 地址管理、链上余额对账……这些都是独立的工程模块，全部叠加到 Phase 1 会让首版变成一个资金托管系统，而不是协议基础设施。

### 1.4 阶段目标更聚焦

Direct-to-Provider + Phase 1 = 把以下核心路径跑通：

```
provider 注册 → manifest 发布 → buyer 发现并支付 → provider 直接收款 → 平台审计全链路
```

这已经足够验证三方协议的可行性，也足够作为产品演示。

---

## 二、Direct-to-Provider 带来的实现简化

相比 Platform-Collect，Phase 1 实现可以直接删除：

| 删除的模块 | 原因 |
|---|---|
| `ProviderPayoutEntry` 实现 | D2P 下不需要内部记账，对象保留定义但 Phase 1 不实现 |
| `gross / fee / net` 计算逻辑 | 没有平台抽成，不需要分账 |
| treasury 地址配置 | `pay_to` 完全由 provider 的 manifest 决定 |
| payout 状态机 | 不代收，没有待打款队列 |
| admin payout API | 不需要手工 payout 流程 |

这让 Phase 1 的 `platform/ledger/` 只需要实现：

```
settlement.py    # SettlementLedgerEntry
invocation.py    # InvocationRecord
# payout.py 暂不实现
```

---

## 三、Direct-to-Provider 引入的新问题

切换到 D2P 之后，有几个新问题需要明确。

---

### 问题 1（高）：`pay_to` 地址验证 — 能否写任意地址？

**位置：** § 8.2 manifest 校验规则

在 Platform-Collect 下，`pay_to` 是平台地址，只需要验证格式。在 D2P 下，每个 manifest 的 `pay_to` 都是 provider 自己填的，带来一个安全问题：

- provider 账号被盗后，攻击者可以提交新 manifest，把 `pay_to` 改成攻击者地址
- buyer 支付时看到的 `pay_to` 是攻击者地址，但以为是 provider 的合法收款地址
- 平台对此没有防护

**建议：** manifest 校验时，`pay_to` 必须与 Provider 注册信息中的 `default_pay_to` 一致（或属于 provider 预先登记的地址白名单）。

```
校验规则补充：
- D2P 模式下，manifest.pay_to 必须等于 provider.default_pay_to
- 或 manifest.pay_to 在 provider 预先登记的地址集合中
- 禁止任意地址绕过 provider 身份绑定
```

这条规则需要写进 § 8.2，否则 D2P 模式在资金流向安全上比 Platform-Collect 更弱。

---

### 问题 2（中）：平台的可持续性 / 商业模式

**位置：** § 7.4、§ 3 平台目标

D2P 的最大代价是：平台在每笔交易中没有直接收益。

这不是阻塞 Phase 1 的问题，但需要在文档里有一个明确的态度，否则每次讨论都会绕回来。

**建议明确写进 § 7.4：**

```
Phase 1 平台不从交易中直接抽成，可持续性通过以下路径实现（按优先级）：
1. 短期：POC / 演示阶段，不要求盈利
2. 中期：provider 付订阅/接入费（平台外收费，不通过 x402）
3. 长期：Platform-Collect 或 Native Split Payout（待协议能力成熟后升级）
```

把这个写清楚，后续就不会再反复纠结"要不要切 Platform-Collect"。

---

### 问题 3（中）：`Provider.payout_mode` 和 `Provider.default_pay_to` 字段在 D2P 下的语义

**位置：** § 6.1 Provider 对象

Provider 模型保留了 `payout_mode` 字段，但 D2P 下这个字段的值只能是 `direct`，没有实际选择余地（Phase 1 只支持 D2P）。

**两个选项：**

- **保留字段**：Phase 1 固定值为 `direct`，未来切 Platform-Collect 时才有意义
- **Phase 1 删除字段**：等到真正需要多模式时再加回来，避免代码里出现无用的 enum

**建议：** 保留字段但在 § 20 默认值里明确：

> Phase 1 所有 Provider 的 payout_mode 固定为 `direct`，manifest_validator 应拒绝任何非 `direct` 的 payout_mode。

---

### 问题 4（低）：`ProviderPayoutEntry` 是否从 Phase 1 实现中彻底删除

**位置：** § 6.6

当前写法：

> 当未来采用"平台代收"模式时，需要这个对象。当前默认模式不依赖它。

这个表述是对的，但实现层面需要明确：

- Phase 1 代码里不实现 `platform/ledger/payout.py`，只有 `settlement.py` 和 `invocation.py`
- 数据库 schema 里不创建 `provider_payout_entry` 表
- 测试里不需要覆盖 payout 逻辑

建议在 § 18 Phase 1 交付物里删除之前误加的 `ProviderPayoutEntry 模型`（这条是 Platform-Collect 时期遗留的）。

---

## 四、D2P 决策对控制流的影响

Gateway 控制流（§ 9.1.1）不变，但 step 6 之后的审计语义要稍作说明：

```
6. provider 成功（< 400）→ settle_payment
   → 资金直接到 provider 地址（pay_to）
   → SettlementLedgerEntry.settlement_status = settled
   → SettlementLedgerEntry.pay_to = manifest.pay_to（provider 地址）
   → 不创建 ProviderPayoutEntry（D2P 下不需要）
```

这个细节不影响控制流，但影响 SettlementLedgerEntry 的写入逻辑，需要在实现时明确。

---

## 五、汇总

| # | 问题 | 优先级 | 建议 |
|---|---|---|---|
| 1 | manifest pay_to 必须绑定 provider 注册地址 | 高 | 写进 § 8.2 校验规则 |
| 2 | 平台商业模式 | 中 | 写进 § 7.4，明确短/中/长期路径 |
| 3 | Provider.payout_mode Phase 1 固定为 direct | 中 | 写进 § 20 默认值 |
| 4 | ProviderPayoutEntry Phase 1 不实现 | 低 | 从 § 18 交付物中删除 |

---

## 六、结论

Direct-to-Provider 是 Phase 1 的正确选择：

- 与 x402 协议原生能力对齐
- 平台价值在基础设施，不在持有资金
- 实现大幅简化，Phase 1 聚焦在协议闭环
- Platform-Collect 保留为未来可选路径，不需要现在决定

写回主稿的最小修改：

1. **§ 8.2**：补充 D2P 下 `pay_to` 必须绑定 provider 注册地址的校验规则
2. **§ 7.4**：补充平台短/中/长期可持续性说明
3. **§ 18 Phase 1 交付物**：删除 `ProviderPayoutEntry 模型`
4. **§ 20 新增第 14 条**：Phase 1 所有 Provider 的 `payout_mode` 固定为 `direct`
