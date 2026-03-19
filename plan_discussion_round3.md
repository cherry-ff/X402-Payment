# X402 Plan 讨论记录 — Round 3（聚焦剩余两处关键分歧）

更新时间：2026-03-13

## 0. 这轮只讨论什么

前两轮大的架构分歧基本已经收敛：

- `SDK-first` 基本成立
- 卖方继续用官方 FastAPI middleware
- `POC / Production` 双轨成立
- `settlement_record` 和最小 facilitator 隔离应保留

这轮不再回到“大而全平台化”争论，只聚焦两个还没有真正闭环的问题：

1. 买方 `approval` 和 `signing` 到底如何严丝合缝地绑定？
2. `idempotency_key` 到底走什么载体传给 seller，才能和 x402 协议本身对齐？

我的结论先写在前面：

- 当前 `plan.md` 比上一版已经好很多，但 buyer 侧仍然存在“控制流过于隐式”的问题。
- 我现在更倾向于：`seller 保持 SDK middleware；buyer 不使用全自动 auto-pay transport，而改为显式 402 编排`。
- `idempotency_key` 建议优先使用官方 `payment-identifier` extension，而不是自定义 HTTP header 作为主语义。

## 1. 这轮新增的本地验证结论

以下结论来自本机实际查看 `x402==2.3.0` 源码，不是猜测。

### 1.1 `x402AsyncTransport` 很轻，但也很“黑盒”

SDK 的 `x402AsyncTransport` 实际流程很简单：

1. 先发原始请求
2. 如果收到 `402`
3. 解析 `PaymentRequired`
4. 直接调用 `client.create_payment_payload(payment_required)`
5. 自动加 `PAYMENT-SIGNATURE`
6. 自动重试

关键问题：

- 它不会自动传入额外 `resource`
- 它不会自动传入额外 `extensions`
- 它不会自动注入你自定义的 `idempotency_key`
- 它也不会替你保留“本次请求是经过用户确认后才允许创建 payment payload”的业务上下文

这意味着：

- 如果你需要显式审批、显式 payment id、显式请求绑定，`auto-pay transport` 反而会把关键控制点藏起来

### 1.2 `x402Client.create_payment_payload()` 支持覆盖 `extensions`

SDK 的 `x402Client.create_payment_payload()` 真实签名是：

```python
create_payment_payload(payment_required, resource=None, extensions=None)
```

并且底层在包装最终 `PaymentPayload` 时会使用：

```python
extensions = extensions or payment_required.extensions
```

这说明两件事：

- 你完全可以在 buyer 侧显式传入 patched `extensions`
- 不一定要把所有审批和幂等逻辑都塞进 hook

### 1.3 `PaymentRequired` 对象是可变的

本地已验证：

- `payment_required.extensions` 可以在运行时修改

所以如果你坚持保留 hooks，也可以在 `before_payment_creation` 里给 `ctx.payment_required.extensions` 打补丁。

但“能改”不代表“应该靠这个作为核心控制流”。

### 1.4 SDK 已内置官方 `payment-identifier` extension

本机源码确认 SDK 自带：

- `payment-identifier` extension
- server declaration helper
- client append helper
- extract / validate helper

它的官方语义就是：

- client 提供一个 payment id
- seller 用它做 dedupe / idempotency

这和我们当前想要的 `idempotency_key` 基本是同一件事。

### 1.5 但 `payment-identifier` 当前有一个依赖前提

本机直接导入 `x402.extensions.payment_identifier` 时触发了：

- `jsonschema` 缺失

原因是 `x402.extensions` 包初始化时会连带加载其他 extension 模块。

这意味着如果 plan 要正式采用这个 extension，依赖层面要二选一：

- 安装 `x402[extensions]`
- 或者单独安装 `jsonschema`

否则你只能：

- 手写 extension dict 结构，不使用 SDK helper

## 2. 当前 plan 剩下的最大技术问题

## 2.1 `ApprovalAwareSigner` 方案仍然不够顺

round2 采用了：

- `before_payment_creation` hook 负责审批
- `ApprovalStore` 记录授权
- `ApprovalAwareSigner` 在真正签名时检查授权

这个方向比最初版本更严谨，但仍然有一个结构性问题：

- hook 看见的是 `payment_required + selected_requirements`
- signer 看见的是最终 EIP-712 / EIP-3009 的 `domain/types/message`

这两边看到的上下文不是同一层对象。

尤其是：

- `nonce`
- `validAfter`
- `validBefore`

这些最终签名消息字段是在 `ExactEvmScheme.create_payment_payload()` 里生成的。

也就是说：

- 审批发生在生成最终签名消息之前
- signer 校验发生在最终签名消息已经形成的时候

如果你想让审批和签名完全对同一份 digest 对齐，就会发现：

- hook 阶段拿不到最终签名消息
- signer 阶段又拿不到完整审批上下文

这就是当前 plan 最别扭的地方。

## 2.2 `idempotency_key` 目前只有概念，没有正式 transport

现在 plan 已经写了：

- buyer 生成 `idempotency_key`
- seller 用它去重

但还没有真正拍板：

- 这个 key 放在哪里
- 由谁生成
- 如何在 402 后重放时保持一致
- seller 从哪一个字段提取它

如果不把 transport 层定死，后面实现很容易出现两套键：

- 一套是自定义 HTTP `Idempotency-Key`
- 一套是 x402 payload 内部 extension

这会把审计和幂等搞乱。

## 3. 方案对比：buyer 到底怎么做

我现在建议把 buyer 方案分成 3 种候选，而不是默认“继续堆 hook”。

## 3.1 方案 A：继续使用 auto-pay transport + ApprovalAwareSigner

### 做法

- 继续使用 `x402AsyncTransport`
- `before_payment_creation` hook 做用户确认
- `ApprovalStore` 记录审批
- `ApprovalAwareSigner` 负责签名前校验

### 优点

- 和 SDK 现成自动化路径最接近
- 代码量最少

### 问题

- 审批和签名处于两个不同语义层
- `payment_id` / `extensions` 注入点不够显式
- `request context` 很难自然带到 signer
- 为了让它工作，需要较多隐式共享状态

### 我的判断

- 可以跑通
- 但作为 plan 主方案不够干净
- 更像“把 SDK 魔法硬拧成审批系统”

## 3.2 方案 B：继续使用 hooks，但把关口下移到自定义 Scheme wrapper

### 做法

- `before_payment_creation` hook 负责审批
- 不直接做 `ApprovalAwareSigner`
- 改成 `ApprovalAwareExactEvmScheme`
- 它包装官方 `ExactEvmScheme`
- 在 `create_payment_payload(requirements)` 前检查审批记录

### 优点

- hook 和 scheme 都围绕 `selected_requirements`
- 比 signer wrapper 少一层语义错位
- 对 SDK 的侵入仍然较小

### 问题

- `scheme.create_payment_payload(requirements)` 仍然拿不到完整资源上下文
- 如果同样金额 / 网络 / 收款地址出现在多个 route，审批绑定仍然不够精确
- 最终还是要借助额外 side-channel（例如 ContextVar 或额外审批 ticket）

### 我的判断

- 比 `ApprovalAwareSigner` 更顺
- 但仍然不是我最推荐的 buyer 主路径

## 3.3 方案 C：buyer 不用 auto-pay transport，改为显式 402 编排

### 做法

买方 skill 自己显式处理一次支付闭环：

1. 发送原始 HTTP 请求
2. 收到 `402`
3. 解析 `PaymentRequired`
4. 生成本次 `payment_id`
5. 组织完整确认信息给用户
6. 用户确认后，显式调用 `x402Client.create_payment_payload(payment_required, extensions=patched_extensions)`
7. 生成 `PAYMENT-SIGNATURE`
8. 带原始请求重新提交

### 关键点

- 仍然使用官方 SDK 做 `PaymentRequired` 解析和 `PaymentPayload` 生成
- 只是不用 `x402AsyncTransport` 的全自动黑盒重放
- 这不会重造协议，只是把 buyer 控制流拿回来

### 伪代码

```python
async def send_with_payment(request: httpx.Request) -> httpx.Response:
    response = await raw_httpx_client.send(request)
    if response.status_code != 402:
        return response

    payment_required = x402_http_client.get_payment_required_response(
        lambda name: response.headers.get(name),
        response.json() if response.content else None,
    )

    payment_id = generate_payment_id()
    patched_extensions = dict(payment_required.extensions or {})
    patched_extensions["payment-identifier"] = {
        "info": {"required": True, "id": payment_id}
    }

    approved = await approval_gate.request_approval(
        method=request.method,
        url=str(request.url),
        body_hash=sha256(request.content).hexdigest(),
        payment_required=payment_required,
        payment_id=payment_id,
    )
    if not approved:
        raise PaymentDeclined()

    payload = await x402_client.create_payment_payload(
        payment_required,
        extensions=patched_extensions,
    )
    payment_headers = x402_http_client.encode_payment_signature_header(payload)

    retry_request = request.copy()
    retry_request.headers.update(payment_headers)
    return await raw_httpx_client.send(retry_request)
```

### 优点

- 审批点非常显式
- `payment_id` 注入点非常显式
- `request context`、用户确认、payment payload 生成都在同一段控制流里
- 不需要把关键状态塞进 hook / signer / contextvar 的组合拳
- 更符合你一开始的要求：`skill 注入支付能力，但签名前必须经过用户确认`

### 代价

- 比 auto-pay transport 多写几十到一百行 buyer 代码
- 失去一部分 SDK 自动 transport 的“省心感”

### 我的判断

- 这是当前最适合写进 plan 的 buyer 主方案

## 4. 我对 buyer 的最新建议

如果你问我现在该怎么收口，我建议是：

### 4.1 seller 继续保持 SDK middleware

这一点不变：

- seller 用 `payment_middleware`
- `RouteConfig + PaymentOption`
- hooks 做审计和 settlement_record

因为 seller 侧 SDK 封装已经很贴合你的目标。

### 4.2 buyer 从“全自动 transport”切到“显式 skill 编排”

理由很简单：

- buyer 这边的核心诉求不是“自动支付”
- 而是“审批优先、签名受控、上下文完整”

这三个点，显式 skill 编排比 auto transport 更自然。

### 4.3 如果还想保留 hooks，只把它当补充机制

例如：

- hook 用于审计
- hook 用于统计
- hook 用于调试

而不是把 buyer 核心授权语义完全压在 hook 上。

## 5. 关于 `idempotency_key`，我现在更推荐官方扩展方案

## 5.1 推荐将 `payment-identifier` 作为 canonical idempotency key

建议正式统一：

- x402 内部 canonical key = `payment-identifier.info.id`
- 这个值由 buyer 为每次原始请求生成一次
- seller 从 `PaymentPayload.extensions` 提取它
- `settlement_record.idempotency_key` 直接使用它

这样有几个好处：

- 语义和 x402 v2 自带扩展一致
- 不需要再额外发明一套主幂等协议
- seller 的 dedupe 与 payment payload 直接绑定
- 对审计、回放和对账都更自然

## 5.2 是否还需要 HTTP `Idempotency-Key` header？

我的建议：

- 可以有，但不是 canonical source

更合理的定位是：

- 用于网关日志关联
- 用于你自己的上游业务 API 语义
- 用于调试 / tracing

但 x402 支付层的幂等主键，建议统一还是：

- `payment-identifier`

## 5.3 seller 如何声明它

seller route config 建议显式声明：

```python
extensions = {
    "payment-identifier": {
        "info": {"required": True},
        "schema": {...}
    }
}
```

更理想的写法是直接用 SDK helper：

```python
declare_payment_identifier_extension(required=True)
```

但要注意依赖问题：

- 如果这么做，最好把依赖升级为 `x402[extensions]`

## 5.4 buyer 如何携带它

如果采用我推荐的显式 buyer 编排，则过程很清楚：

1. 收到 `PaymentRequired`
2. 生成 `payment_id`
3. 往 `extensions` 里补 `payment-identifier.info.id`
4. 再调用 `create_payment_payload()`

这比“希望 auto transport 某个 hook 正好能把它塞进去”要干净得多。

## 6. `approval` 该绑定什么字段

如果改成显式 buyer 编排，我建议用户确认至少绑定这些字段：

- seller host
- HTTP method
- resource URL
- body hash
- `scheme`
- `network`
- `asset`
- `amount`
- `pay_to`
- `max_timeout_seconds`
- `payment_id`

这样用户确认的就不只是“我要付 0.001 USDC”，而是：

- “我要为这一次具体 HTTP 请求支付这笔钱”

## 7. settlement_record 还需要补一张状态语义表

当前 plan 虽然已经有 `settlement_record`，但状态动作还不够细。

建议明确：

| 已有状态 | 再次收到相同 `payment_id` | seller 行为 |
|---------|---------------------------|------------|
| `pending` | 重复并发请求 | 返回 409/503，拒绝再次 settle |
| `settled` | 重放 | 返回已知结果或明确拒绝重复执行业务 |
| `failed` | 重放 | 返回既有失败，避免再次 settle |
| `unknown` | 重放 | 返回 503，要求人工排查或对账 |

关键不是状态名字，而是：

- 每个状态对应的 seller 行为必须预先定义

否则实现阶段很容易出现：

- 表里有状态
- 但网关对同 key 的请求不知道该怎么处理

## 8. 我建议对 `plan.md` 的下一轮改动

如果下一轮继续收口 `plan.md`，我建议做这些具体修改：

### 8.1 buyer 主方案改为“显式 skill 编排”

把当前 buyer 主方案从：

- `x402AsyncTransport + before hook + ApprovalAwareSigner`

改成：

- `raw httpx + x402HTTPClient/x402Client + 显式 402 处理 + 显式 approval + 显式 retry`

### 8.2 `payment-identifier` 升级为主幂等键

把当前 plan 中的 `idempotency_key` 明确映射为：

- `payment-identifier.info.id`

seller 的 `settlement_record.idempotency_key` 直接存这个值。

### 8.3 依赖项补充 `extensions`

依赖建议从：

```toml
"x402[fastapi,httpx]>=2.3.0"
```

改成：

```toml
"x402[fastapi,httpx,extensions]>=2.3.0"
```

或者至少显式加入：

```toml
"jsonschema>=4"
```

### 8.4 `ApprovalGate` 从“hook 名称”升级为稳定接口

建议最终用：

```python
class ApprovalGate(Protocol):
    async def request_approval(self, context: ApprovalContext) -> bool: ...
```

然后：

- CLI 只是一个实现
- Web callback 只是一个实现
- Agent 宿主确认也是一个实现

## 9. 这轮我的最终判断

当前整体方案已经不需要再回到第一版那种重平台化设计。

真正要避免的，是另一种极端：

- 为了“简单”，把 buyer 侧最关键的审批与签名控制流藏进 SDK 自动 transport 的黑盒里

所以我现在的建议很明确：

- `seller`: 保持现在方向，不需要推翻
- `buyer`: 从“auto transport 驱动”改成“skill 显式编排”
- `idempotency`: 统一收敛到官方 `payment-identifier`

如果按这个方向改，整个 plan 会更一致：

- 协议不重造轮子
- buyer 的用户确认更可控
- seller 的幂等语义更标准
- POC 到 Production 的升级路径也更清楚

## 10. 下一轮最值得拍板的 3 件事

我建议下一轮只决定这三件事，不要再发散：

1. buyer 是否接受放弃 `x402AsyncTransport`，改为显式 402 编排？
2. `payment-identifier` 是否作为 canonical idempotency key？
3. 依赖是否直接升级到 `x402[extensions]`？

这三件一旦定下来，`plan.md` 基本就可以进入最终定稿。
