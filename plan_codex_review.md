# X402 Agent Payment Plan 评审补充（Codex）

更新时间：2026-03-13
参考对象：`plan.md` 当前版本《X402 Agent Payment 建设计划 (V1 精简版)》

## 1. 目的

这份文档不直接覆盖现有 `plan.md`，而是把我认为需要继续讨论和修正的部分单独列出来。

目标有两个：

- 保留当前 plan 中合理的“SDK-first / 轻量化 / POC 优先”方向。
- 避免在 POC 精简过程中，把你最初明确要求的几个硬约束一起删掉。

## 2. 我同意保留的部分

当前 plan 有几项收缩方向是正确的，建议保留：

### 2.1 协议层优先复用官方 SDK

这一点是对的。

本机已确认 `x402==2.3.0` 存在以下能力：

- `x402Client`
- `x402ResourceServer`
- `x402.http.clients.httpx`
- `x402.http.middleware.fastapi`
- client hooks
- server hooks
- `x402.mcp`

因此首版没必要自建完整 `x402_core / transport / facilitator_adapter` 协议栈。

结论：

- 协议核心应以官方 SDK 为主。
- 自建部分应收敛到审批、签名边界、审计、幂等和业务集成。

### 2.2 卖方静态定价不用先抽象成独立 pricing 服务

这一点也合理。

首版只有少量固定价格路由时，用配置字典或配置文件即可，不必先做独立 `pricing_catalog` 组件。

### 2.3 实施阶段可以压缩

原 plan 的阶段确实偏多。

压缩成 3 个阶段是可以接受的，但前提是不能把可靠性最低线直接删掉。

### 2.4 首版确认入口可以先用 CLI

如果当前目的是本地演示和端到端打通，`CLI stdin` 可以作为开发态入口。

但它只能是：

- `POC/dev mode` 默认值

不能直接等同于：

- `production ready` 的确认入口

## 3. 我认为当前 plan 里不合理的地方

## 3.1 “进程内 signer 仍满足强约束”这个表述不成立

当前 plan 的核心表述是：

- skill 不碰私钥
- approval gate 做确认
- signer 是独立 class
- 因此仍满足“签名前必须人工确认”

这个结论对于 Python 同进程模型并不可靠。

原因：

- 同进程对象边界不是安全边界。
- 调用方仍可误用或绕过 signer 接口。
- 反射、猴子补丁、调试注入都可以破坏这个约束。
- `skill 持有 signer 引用` 只能算代码组织，不算安全隔离。

更准确的说法应该是：

- `POC`: 进程内 signer 仅用于快速验证主流程。
- `Production`: signer 必须升级为独立边界。

这个独立边界可以是：

- 本地 sidecar / 本地 agent wallet daemon
- 独立 signer service
- 托管钱包 / HSM / MPC / 外部钱包接口

建议修改为：

- 当前 plan 中所有“仍满足硬约束”的表述，改成“POC 条件下的工程约束”。
- 在计划里明确新增一条：生产前必须将 signer 从进程内 class 升级为进程边界或外部签名边界。

## 3.2 幂等模型被压缩过度

当前 plan 只保留：

- `idempotency_key`
- `tx_hash`

这个模型不够。

最大问题在于：

- `tx_hash` 只会在 settle 成功返回后出现。
- 最危险的场景是 `settle` 请求发出后超时，状态未知。
- 这种时候你既没有稳定的 `tx_hash`，也不能确认是否已经结算。

所以最少也要保留两个层次：

### 业务请求幂等

- `idempotency_key`
- 作用：同一个 paid request 的客户端重试去重

### 结算状态跟踪

- `settlement_attempt_id` 或 `payment_attempt_id`
- `settlement_state`

建议最小状态：

- `pending`
- `settled`
- `failed`
- `unknown`

其中 `unknown` 不能省略。

否则你无法正确处理：

- facilitator 超时
- 进程崩溃
- 网络中断
- 重复提交风险

结论：

- 不必恢复原 plan 那么重的 4 个 ID。
- 但至少要有 `idempotency_key + settlement_state record`。

## 3.3 facilitator 故障隔离不能简化成“超时 + 打日志”

你的原始要求里明确写了：

- `facilitator 故障隔离`

当前 plan 把这一块基本删掉了，只剩：

- 固定超时
- 返回 503
- 打日志

这不够。

即使首版只有单 facilitator，也至少需要这三件事：

### 超时预算

- verify 超时
- settle 超时
- 上游业务超时

三者要分别配置，不能混成一个默认请求超时。

### 并发隔离

即便不引入完整熔断器，也建议保留最小隔离策略：

- facilitator 调用独立连接池 / client
- 限制同时在飞的 verify / settle 数量
- 避免 facilitator 抖动拖垮整个 API 服务

### 未知状态持久化

当 settle 超时或结果不明时，必须本地落库：

- 原始请求摘要
- idempotency_key
- facilitator 请求时间
- 当前状态 `unknown`

这样后面才能：

- 查询
- 人工排查
- 对账
- 避免盲目重复 settle

结论：

- 不一定要上 full circuit breaker。
- 但“超时预算 + 并发隔离 + unknown-state persistence”应该写回 plan。

## 3.4 当前 plan 过早把很多事情写成“已拍板”

现阶段你们仍在方案探讨，当前 plan 中这些内容不应过早定死：

- `Base Sepolia + Base USDC`
- `Coinbase CDP facilitator`
- `eth_account`
- `CLI stdin`

这些都可以是：

- 推荐默认值

但不应直接写成：

- 已拍板

原因：

- facilitator 影响依赖绑定和容灾策略
- signer 形态影响安全边界
- CLI 还是 Web UI 取决于 agent 宿主环境
- 链和资产选择会影响钱包、gas、风控和验签/结算链路

建议改为：

- `Recommended default`
- `To be confirmed before implementation`

## 3.5 buyer hook 方案需要更严谨的集成描述

当前 plan 的思路是：

- 利用 `on_before_payment_creation` hook
- approval gate 生成 `approval_token`
- signer 使用 token 做签名

方向是可行的，但落点描述还不够严谨。

原因：

- `PaymentCreationContext` 字段非常少，只有 payment_required 和 selected_requirements。
- 不适合假设 hook context 天然是一个可变状态总线。

更稳妥的实现方式应该是二选一：

### 方案 A：自定义 signer wrapper

- approval gate 先把“本次请求已获批”的状态写入本地审批存储
- 自定义 signer 在签名前按请求摘要查询审批存储
- 没有有效审批则拒绝签名

### 方案 B：payment skill 外层显式调度

- skill 自己处理一次 `402 -> approval -> create_payload -> retry`
- 不依赖 hook context 传状态
- hook 只用于审计和观察，不承担核心授权流转

我的建议：

- POC 阶段可以用 A
- 因为它仍然复用 SDK client 创建 payload
- 同时不需要在 hook 上堆太多隐含状态

## 3.6 卖方 route 配置示例应改成 SDK 真实接口

当前 plan 的 seller 示例里，路由配置被写成：

```python
routes = {
    "GET /api/weather": {
        "price": "$0.001",
        "network": "eip155:84532",
        "pay_to": "0x...",
        "scheme": "exact",
    }
}
```

但 `x402 2.3.0` 的 FastAPI middleware 真实配置更接近：

```python
routes = {
    "GET /api/weather": {
        "accepts": {
            "scheme": "exact",
            "network": "eip155:84532",
            "payTo": "0x...",
            "price": "$0.001",
        }
    }
}
```

这不是大原则问题，但计划文档里的代码样例最好贴近真实接口。

否则后续实现阶段会出现“按 plan 抄代码却跑不起来”的低级偏差。

## 3.7 “切到生产链只改配置”写得过于乐观

当前 plan 给人的印象是：

- Phase 1 用 CLI + 进程内 signer + SQLite + 内存 token set
- Phase 3 主要只是把链从测试切到生产

这个描述不准确。

从 POC 到 production，至少还有三件结构性升级：

- signer boundary 升级
- approval entry 升级
- 审计 / 状态存储升级

所以更合理的表述应该是：

- `协议切换` 可能主要是配置变更
- `生产化切换` 不是纯配置变更

## 4. 建议加入 plan 的双轨表述

为了避免继续争论“要不要过度工程”，我建议把 plan 明确拆成两轨：

## 4.1 Track A：POC / Dev

目标：

- 尽快跑通真实的 x402 happy path

允许的简化：

- CLI 确认
- 进程内 signer
- SQLite
- 单 facilitator
- 单链
- 静态价格

但即便是 POC，也必须保留：

- 用户确认后才允许签名
- 审计最小事件
- settle unknown 状态记录

## 4.2 Track B：Production Readiness

必须新增的能力：

- signer 独立边界
- approval service 独立入口
- facilitator 调用隔离
- unknown settlement 对账与恢复
- 更强的审计 / 指标 / 告警
- 更清晰的错误语义和回放策略

这样你们讨论时就不会混淆：

- “POC 要不要轻”
- “生产要求要不要先设计”

正确答案通常是：

- POC 可以轻
- 但 production 的约束必须在 plan 中先占位

## 5. 我建议对当前 plan 的具体修改

如果后续要继续改 `plan.md`，我建议按下面这些点修：

### 5.1 保留 SDK-first，但把“协议内核不自建”改成“协议实现不重复造轮子”

建议表述：

- 直接依赖官方 `x402` Python SDK 作为协议实现基础。
- 仍需在项目内自建审批、签名前确认、审计、幂等和故障处理逻辑。

这样可以避免误解成：

- “既然 SDK 都有，那计划里就不需要再设计边界了”

### 5.2 把 signer 章节拆成 POC 与 Production 两档

建议新增明确文字：

- `POC`: 进程内 signer，仅用于本地验证主流程
- `Production`: signer 必须独立部署或接入外部钱包/HSM/MPC

### 5.3 把幂等章节从“2 个标识”改成“2 个层次”

建议最小化为：

- `idempotency_key`
- `settlement_record`

`settlement_record` 字段至少包括：

- `idempotency_key`
- `request_digest`
- `status`
- `facilitator_ref`
- `tx_hash` 可空
- `created_at`
- `updated_at`

### 5.4 把 facilitator 章节补回“最小隔离”

建议加入：

- verify / settle 单独超时
- 调用隔离或并发限制
- `unknown settlement` 持久化
- 后续对账接口或人工 runbook 占位

### 5.5 把“已拍板”改为“推荐默认值”

建议把以下内容都降级为推荐值：

- 测试链与生产链
- facilitator 供应商
- signer 方案
- 确认入口

只有当你已经明确决定时，才写成已拍板。

## 6. 一个更稳的最小方案

如果要在“别过度工程”和“别失去生产思维”之间取平衡，我建议这样收敛：

### 买方

- 继续用 SDK client
- 保留 CLI approval 作为默认 dev 入口
- signer 先做进程内 wrapper
- 但 signer wrapper 必须只接受“审批存储中存在的有效授权”

### 卖方

- 继续用 SDK FastAPI middleware
- 静态 routes config
- 审计 hook + 本地 settlement_record
- facilitator 超时单独配置

### 状态存储

- 审计日志：SQLite
- settlement_record：SQLite
- 内存缓存：可有可无，只做性能优化，不做唯一事实来源

### 生产占位

- plan 中明确写出 signer boundary 升级路径
- plan 中明确 `unknown settlement` 后续对账路径

## 7. 建议下一轮讨论聚焦的 5 个问题

后续讨论最有价值的，不是继续争论“组件多不多”，而是尽快把这 5 个点定下来：

1. 你要求的“用户确认”在生产里打算放在哪里？
2. 生产是否接受 signer 与 agent 同进程？
3. `settle` 超时后，你希望系统默认怎么做？
4. 上游 API 是否具备业务幂等？
5. 当前是否已经确定必须绑定 Coinbase CDP facilitator？

## 8. 结论

当前这版 `plan.md` 最大的优点是：

- 明确转向 `SDK-first`
- 把 POC 范围大幅收缩

但它也有一个明显风险：

- 为了“轻”，把你最初要求的几个关键生产约束降成了代码组织层面的约定

我建议下一轮不要回到原 plan 那种重平台化设计，也不要继续往“单文件 demo”方向削。

更合理的路线是：

- `协议实现` 走官方 SDK
- `产品安全边界` 和 `生产可靠性最低线` 仍然写进 plan
- 用 `POC / Production` 双轨把分歧拆开

这样后续再讨论，就会更聚焦，也更不容易在实现阶段返工。
