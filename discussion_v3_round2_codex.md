# X402 平台协议 V3 第二轮讨论补充评审（Codex）

时间：2026-03-14
基于：
- `discussion_v3_round2.md`
- `plan_v3.md`
- 本机已安装 `x402 2.3.0` SDK 行为核对

## 1. 总体判断

这一轮最重要的收获不是发现了新的架构方向，而是把 Phase 1 的 gateway 实现路径收口了：

- Phase 1 不建议使用官方 FastAPI middleware 作为主控制流
- 但也不需要手写整套 x402 协议
- 最稳的方案是：
  - 自定义 `/relay/*` 路由处理函数
  - 先查 `PublishedRoute`
  - 再复用 SDK core primitives 完成 `402 / verify / settle`

换句话说：

- 不是“middleware 和动态 manifest 根本不兼容”
- 而是“middleware 不适合当前平台化 relay 的控制流要求”

## 2. 核心结论

### 2.1 关于问题 1：我同意不用 FastAPI middleware，但不同意“根本冲突”的表述

本机核对 `x402 2.3.0` 后，事实是：

- `RouteConfig` 路径模式是启动时编译的，这一点是静态的
- 但 `PaymentOption.price` 和 `PaymentOption.pay_to` 支持按请求动态回调
- 路径模式也支持通配符

因此，技术上并不是完全无法表达“动态价格 / 动态收款地址”。

真正的问题在于官方 middleware 的控制流已经固定成：

1. 判断是否需要支付
2. `verify`
3. `call_next`
4. 响应 `< 400` 后再 `settle`

这会带来 3 个平台侧问题：

1. 你们想要的是 `registry-first` 路径控制，而不是先被 middleware 接管。
2. 你们想定义自己的 `settle failed after provider success` 语义。
3. 你们需要在 `PublishedRoute`、审计、账本、adapter 调用之间插入明确控制点。

所以建议结论应改写为：

- `Phase 1 选择不用 FastAPI middleware，不是因为 SDK 无法支持动态 manifest，而是因为平台 gateway 需要显式 registry-first 编排和自定义失败语义。`

### 2.2 最推荐的实现方案

推荐方案不是“手搓全部协议”，而是：

- 自定义 `/relay/{full_path:path}` handler
- 复用 SDK 的这些底层原语：
  - `create_payment_required_response`
  - `find_matching_requirements`
  - `verify_payment`
  - `settle_payment`

建议控制流：

1. `registry.match(method, path)`，没命中直接 `404`
2. 从 `PublishedRoute` 生成本次 `PaymentRequirements`
3. 没有 `PAYMENT-SIGNATURE` 就返回 `402 + PAYMENT-REQUIRED`
4. 有签名就 `find_matching_requirements -> verify_payment`
5. 调用一次 provider adapter
6. provider 成功后再 `settle_payment`
7. settle 失败时记录 `unknown`，对 buyer 返回 `503`，并附 `PAYMENT-RESPONSE`

这个方案的优点：

- 保留 SDK 的协议正确性
- 不再受 FastAPI middleware 固定控制流限制
- 更符合 `plan_v3.md` 里已经确定的平台账本 / 审计 / registry-first 设计

## 3. 对 `discussion_v3_round2.md` 各问题的意见

### 问题 1：x402 middleware 与动态 RouteConfig

结论：

- 方向对：Phase 1 不用 FastAPI middleware
- 表述需修正：不是“根本冲突”，而是“控制流不适合平台化 relay”

建议修改：

- 把方案名统一成：
  - `Custom Relay Handler + SDK Core Primitives`
- 不要写成“手动调用 verify(request, route.payment_option)”这类 SDK 中并不存在的接口

### 问题 2：§ 9.2 与 § 17 组件不一致

这是有效问题。

建议：

- 让 `§ 9.2` 作为逻辑组件图
- 让 `§ 17` 作为目录结构图
- 在文档里补一张映射表，明确：
  - `platform/control -> platform/control/`
  - `provider_registry -> platform/registry/`
  - `manifest_compiler -> platform/registry/publisher.py`
  - `provider_adapter -> platform/gateway/adapters.py`
  - `ledger -> platform/ledger/`
  - `audit -> platform/audit/`

### 问题 3：控制平面认证

这是有效问题，而且应直接拍板。

建议 Phase 1 固定：

- 控制平面全部使用 provider API key
- `Authorization: Bearer <prov_key>`
- key 与 `provider_id` 绑定
- 原始 key 只展示一次
- 数据库仅存 key hash，不存明文

### 问题 4：`auth_mode` 范围

同意这条。

建议 Phase 1 固定：

- `auth_mode = none`

原因：

- 一旦支持 upstream Bearer/API key，凭据管理就会从“manifest 发布”扩展成“secret 存储与注入”
- 这已经超出 Phase 1 的闭环目标

同时应明确：

- provider upstream 认证凭据未来不能放在 manifest 明文字段里
- 未来应改为 `credential_ref` + 平台 secret store

### 问题 5：header 过滤规则

方向正确，但建议把列表写得更完整。

请求转发到 provider 时至少过滤：

- `Connection`
- `Keep-Alive`
- `Transfer-Encoding`
- `TE`
- `Trailers`
- `Upgrade`
- `Proxy-Authorization`
- `Proxy-Authenticate`
- `Authorization`
- `PAYMENT-SIGNATURE`
- `Host`
- `Content-Length`

响应返回给 buyer 时至少过滤：

- 上述 hop-by-hop headers

可选安全裁剪：

- `Server`
- `X-Powered-By`

`X-Forwarded-For` 要单独拍板：

- Phase 1 最简单是平台自行决定是否注入，不做透明透传承诺

### 问题 6：Phase 1 provider 内部重试

同意直接拍板为：

- `Phase 1 不做 provider 内部重试`
- `max_provider_retries = 0`

这样做的好处：

- 降低状态复杂度
- 避免把 `InvocationRecord 1:N` 的设计立刻带入实现
- 先把第一次调用链打通

数据模型仍然保留 `1:N`，但 Phase 1 运行态先退化成 `1:1`。

### 问题 7：`two_phase` 接口占位

这不是 Phase 1 blocker，但建议保留一条占位说明：

- `two_phase` 未来要求 provider 实现 `prepare / commit / rollback`
- HTTP 规范与请求响应格式在 Phase 4 单独设计

## 4. 需要修正的技术细节

### 4.1 HTTP 头名应统一使用 v2 正式字段

文中伪代码若出现 `X-PAYMENT-SIGNATURE` / `X-PAYMENT-REQUIRED`，建议改为：

- `PAYMENT-SIGNATURE`
- `PAYMENT-REQUIRED`
- `PAYMENT-RESPONSE`

`X-PAYMENT*` 只保留 legacy 兼容语义，不应作为主计划文档的首选写法。

### 4.2 SDK 接口名应写实

建议在文档中引用 SDK 时使用真实可复用的原语：

- `create_payment_required_response`
- `find_matching_requirements`
- `verify_payment`
- `settle_payment`

避免出现不存在的示例 API，防止后续按错接口编码。

## 5. 我建议写回主稿的 6 条结论

1. Gateway Phase 1 采用 `Custom Relay Handler + SDK Core Primitives`，不用 FastAPI middleware。
2. `§ 9.2` 保留为逻辑组件图，`§ 17` 保留为目录结构图，并增加显式映射表。
3. 控制平面认证固定为 provider API key，数据库只存 key hash。
4. Phase 1 固定 `auth_mode = none`。
5. `§ 13.4` 补充请求 / 响应 header 过滤名单。
6. Phase 1 固定 `max_provider_retries = 0`。

## 6. 是否达到可以开始写代码的程度

我的结论是：

- 已经达到

但前提是上面 6 条要被明确写进主稿或被团队口头拍板为默认实现边界。

如果不写清：

- gateway 会有人按 middleware 思路做
- 也会有人按“完全手搓 x402”去做
- 最终会在实现路径上分叉

当前真正需要的是：

- 再做一轮文档收口
- 然后直接进入 Phase 1 骨架编码
