# 平台扩展方案讨论

更新时间：2026-03-15
状态：讨论稿

## 1. 背景

当前平台在两个维度上存在可扩展的设计空间：

1. **Provider 身份认证**：目前采用平台自发 API key，有无更合适的方式？
2. **支付入口**：目前只有 x402 链上支付，是否可以并存传统支付（Stripe 充值 + 配额消费）？

这两个问题在方向上相互独立，但落地时会在数据模型和账户层产生交叉，需要放在一起讨论。

---

## 2. Provider 身份认证：Google OAuth vs 当前 API key

### 2.1 当前方案回顾

Provider 注册后，平台颁发 `prov_key_xxx` 格式的 API key。key 与 provider_id 绑定，后端只存 SHA256 hash，支持多 key、scope 分级（read/write）、手动吊销和轮换。

所有控制平面写操作通过 `Authorization: Bearer <prov_key>` 完成。

### 2.2 引入 Google OAuth 的动机

- Provider 是**有人类操作者的第三方团队**，不是无人值守的机器服务
- 人类更习惯"用 Google 账号登录"而不是保管一串随机 hex
- 降低 provider onboarding 摩擦，减少"我的 key 丢了怎么办"的支持成本
- 平台可以用 Google 账户作为 provider 账户的根身份，而不是由平台自己管理账号体系

### 2.3 两种方案的对比

| 维度 | 当前 API key | Google OAuth |
|---|---|---|
| **Onboarding 体验** | 需要平台单独注册流程 | 点击"Google 登录"即可，无需额外注册 |
| **身份管理** | 平台自己管账号，需要密码/key 找回流程 | Google 负责身份，平台不管密码 |
| **多人协作** | 一个 provider 发多个 key 分发给团队成员，无法区分谁操作 | 每个团队成员用自己的 Google 账号，操作有个人归属 |
| **Key 泄漏风险** | 开发者容易把 key 提交到 git | OAuth token 短期有效，泄漏影响可控 |
| **机器对机器场景** | API key 天然适合，可长期使用 | OAuth token 需要定期刷新，不适合无人值守脚本 |
| **实现复杂度** | 当前已实现，简单 | 需要接入 Google OAuth 2.0，管理 session，引入新依赖 |
| **私有化部署** | 无外部依赖 | 依赖 Google，私有化场景有障碍 |

### 2.4 建议的融合方案

不是"二选一"，而是**两层身份**：

```
Google 账号（人类身份层）
    └── 绑定 Provider 账户（平台业务层）
            └── 颁发 API key（机器操作层）
```

具体含义：

- Provider **注册**和**控制台操作**（提交 manifest、更新收款地址）走 Google OAuth，人类友好
- Provider **发布的 manifest 被机器调用、CI/CD 集成**时继续用 API key，机器友好
- Google 账户是 provider 账户的**所有者**，可以创建/吊销 API key，但 API key 本身不依赖 Google

这样：

- 团队成员登录控制台时用 Google，操作有明确归属，审计日志能看到是谁发布了哪个 manifest
- 自动化脚本和 CI/CD 继续用 API key，不受 OAuth token 过期影响
- 如果团队成员离职，吊销其 Google 账号的控制台访问，不影响已有 API key 的机器流量

### 2.5 Phase 1 建议

当前 Phase 1 **不引入 Google OAuth**，理由：

- 现阶段 provider 数量极少，摩擦感不强
- OAuth 集成需要 session 管理、回调 URL、Google Console 配置，引入额外复杂度
- 当前控制台还没有 UI，Google 登录依附的 Web 界面本身也没有

**Phase 2 建议**：当开始建设 provider 控制台 UI 时，同步接入 Google OAuth，此时两者结合才有真实收益。API key 机制保留，作为机器访问层。

---

## 3. 支付入口扩展：Stripe 充值 + 配额消费

### 3.1 动机

x402 是链上支付，有几个现实摩擦点：

- Buyer 必须持有加密货币钱包和 USDC
- 企业采购部门难以接受链上支付（财务合规、发票问题）
- 个人用户"充值一点钱试用"的体验比"先买 USDC"复杂得多

引入 Stripe 充值路径，可以让**不懂 Web3 的用户也能消费平台上的付费接口**。

### 3.2 方案描述

```
用户 → Stripe 充值（法币）→ 平台账户余额（credits）
                                  ↓
                          平台颁发 API key 给 Agent
                                  ↓
Agent → 携带 API key 调用 /relay/* → 平台扣减余额 → 转发给 Provider
```

与当前 x402 路径并存：

```
x402 路径：  Buyer 链上付款 → Provider 直接收 USDC（当前已实现）
Stripe 路径：用户充值 credits → Agent 带 key 调用 → 平台内部记账 → Provider 定期结算
```

### 3.3 这个方案带来的新模块

引入 Stripe 路径意味着平台必须承担之前刻意回避的职责：

| 新增职责 | 说明 |
|---|---|
| **用户账户体系** | 需要区分 Provider 账户和 Buyer 账户（当前没有 Buyer 账户概念） |
| **余额账本** | 每个 Buyer 账户有法币余额（credits），需要精确记账 |
| **消费扣减** | 每次 API 调用后从余额扣减，需要幂等、防并发超扣 |
| **Provider 结算** | 平台代收法币后，需要定期把 Provider 应得部分打出去（银行转账或 USDC） |
| **Stripe 集成** | Webhook 处理、退款、争议、发票 |
| **合规与 KYC** | 平台持有用户法币资金，触发资金托管合规要求 |
| **汇率与手续费** | 法币充值 → credits 的换算规则、平台抽成规则 |

这实际上是把 plan_v4.md 里刻意延后的 **Platform-Collect** 模式重新引入，并且比链上版本更复杂（因为涉及法币和监管）。

### 3.4 与当前架构的冲突点

#### 冲突 1：当前没有 Buyer 账户

现在 `/relay/*` 完全无状态，buyer 通过链上签名证明支付，平台不认识"这个 buyer 是谁"。

Stripe 路径需要：
- Buyer 先注册平台账户
- 充值后平台记录 `buyer_id → balance`
- API key 与 `buyer_id` 绑定

这是一个全新的账户层，与当前架构不冲突但需要新建。

#### 冲突 2：`/relay/*` 的认证模型变了

当前 relay 不做 buyer 身份认证，只验签名（x402）。

引入 Stripe 路径后，带 API key 的调用需要：

1. 验 key → 找到 buyer_id
2. 查余额是否足够
3. 执行调用
4. 扣减余额（幂等）

这个流程需要在 relay 里加一层 buyer key 认证分支，与 x402 路径并存。

#### 冲突 3：pay_to 变成了平台

Stripe 路径下，provider 的收款不再是"buyer 直接付给 provider"，而是平台代收后再结算。这就是 Platform-Collect 模式，需要 `ProviderPayoutEntry` 和结算流程，plan_v4.md 里明确标注为"Production 可选，POC 不做"。

### 3.5 方案分解：两个独立子问题

Stripe 路径可以拆成两个相对独立的问题：

**子问题 A：Buyer 账户 + 余额管理**

- 用户注册、Google OAuth 登录
- Stripe Checkout 充值
- Credits 余额账本
- API key 颁发（绑定 buyer_id）

这部分与 Provider 侧相互独立，不影响当前 relay 路径。

**子问题 B：relay 层支持 buyer API key 路径**

- relay 检测到 `Authorization: Bearer buyer_key_xxx` 时走余额扣减路径
- 检测到 `PAYMENT-SIGNATURE` 时走 x402 路径
- 两条路径最终都落到同一套 settlement ledger 和 audit

子问题 B 的关键设计点：

```
relay 入口：
  ├── 有 PAYMENT-SIGNATURE → x402 路径（现有）
  │     pay_to = provider 地址，平台不介入资金
  └── 有 Authorization: Bearer buyer_key_xxx → Stripe/Credits 路径（新增）
        pay_to = 平台地址（Platform-Collect）
        平台扣减 buyer credits
        平台定期结算给 provider
```

这两条路径的 settlement 语义不同，需要在 SettlementLedgerEntry 里区分 `payment_method`（`x402` vs `platform_credits`）。

### 3.6 Provider 侧的感知

理想情况下，provider 不需要感知 buyer 用哪种支付方式。

从 provider 视角：
- Provider upstream 收到的请求格式相同
- Provider 的账单由平台统一结算（两种支付方式都走 Platform-Collect）

但这意味着 **x402 路径也需要改成 Platform-Collect** 才能统一，或者维持两种结算模式并存。

并存的代价：
- x402 路径：provider 直接收 USDC，账单在链上自证
- Stripe 路径：provider 等平台结算，账单在平台数据库

Provider 需要分别查两个地方看自己的收入，体验割裂。统一的代价是把 x402 路径也改成 Platform-Collect，则放弃了当前"平台不碰资金"的承诺。

### 3.7 优先级与路线建议

| 阶段 | 建议 |
|---|---|
| **Phase 1（当前）** | 只做 x402，Direct-to-Provider，不引入 Stripe |
| **Phase 2** | 建立 Buyer 账户体系和 Stripe 充值（子问题 A），但还不接入 relay |
| **Phase 3** | relay 支持 buyer API key 路径（子问题 B），引入 Platform-Collect 结算 |
| **Phase 4** | 统一两种支付方式的 provider 账单视图 |

Stripe 路径在商业上有价值，但引入时机应该在平台有足够用户量、provider 生态已经建立之后。过早引入会让 Phase 1 变成一个资金托管系统，偏离"先跑通三方协议"的初始目标。

---

## 4. 两个方案的交叉影响

如果同时推进 Google OAuth 和 Stripe，它们在"用户账户"层天然交汇：

```
Google 账号（统一身份）
    ├── 作为 Provider 登录 → 管理 manifest、收款地址
    └── 作为 Buyer 登录  → Stripe 充值、查消费记录、创建 Agent API key
```

这是一个自然的账户统一方案：平台只认 Google 身份，根据角色展示不同的控制台功能。同一个人可以既是 Provider（发布付费接口）也是 Buyer（消费别人的接口）。

---

## 5. 结论与建议

### 短期（Phase 1 不动）

- Google OAuth：不引入，等控制台 UI 建立后一起做
- Stripe 路径：不引入，当前专注 x402 协议闭环

### 中期（Phase 2~3）

优先级排序：

1. **Google OAuth + provider 控制台**：解决 provider onboarding 体验，收益明确，风险低
2. **Buyer 账户 + Stripe 充值**（不接 relay）：独立建设，不改现有数据平面
3. **relay 双路径**：最后接入，涉及 Platform-Collect，需要独立评估合规风险

### 需要拍板的前置问题

在真正开始 Stripe 路径之前，必须先决定：

1. x402 路径是否也改成 Platform-Collect，以统一 provider 账单视图？
2. 平台持有用户法币资金是否已经做好合规准备（资金托管资质）？
3. Provider 结算的频率和方式（每周银行转账？还是链上 USDC 打款？）？

这三个问题不决定，Stripe 路径落地时会反复返工。
