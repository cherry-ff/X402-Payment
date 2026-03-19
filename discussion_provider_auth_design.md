# Provider 身份认证设计讨论

更新时间：2026-03-15
状态：讨论稿，待拍板后写回实施计划

---

## 1. 目标

Provider 控制平面需要比"一串 API key"更强的人类身份保障：

- **身份**：确认操作者是谁（认证）
- **防泄漏**：单一凭据泄漏不足以造成破坏（2FA）
- **高风险操作门控**：变更收款地址、创建 API key 这类操作需要额外确认
- **机器友好**：CI/CD、自动化脚本不被 OAuth 流程阻断

---

## 2. 两个概念的分工

用户提到"Google 账号登录 + Google 验证器"，这是两件不同的事，需要先分清：

| 机制 | 本质 | 保护什么 |
|---|---|---|
| **Google OAuth** | 身份认证（你是谁） | 证明操作者持有某个 Google 账号 |
| **Google Authenticator（TOTP）** | 第二因子（你持有什么） | 证明操作者当下物理持有绑定设备 |

### 2.1 Google OAuth 已经内含 2FA 了吗？

是的，**但不可靠依赖它**。

- 如果 provider 的 Google 账号开了两步验证，Google OAuth 登录时 Google 会要求通过该账号的 2FA
- 但平台**无法控制也无法验证** provider 的 Google 账号是否启用了 2FA
- 如果 provider 图省事没有给 Google 账号开两步验证，平台侧就没有任何第二因子保护

结论：**平台不能把安全依托在 provider 是否给 Google 账号开了 2FA 上**。

### 2.2 建议的分工

```
层级 1：Google OAuth（登录，验证身份）
    └── 平台确认"这个 Google 账号已绑定某个 provider"

层级 2：平台自己的 TOTP（高风险操作的第二因子）
    └── 平台颁发 TOTP secret，provider 用任意 TOTP app 扫码绑定
    └── 不限于 Google Authenticator，Authy / 1Password / 微信均可
```

这里有一个关键设计决策：TOTP 是**每次登录都要求**，还是**仅高风险操作时要求**？

---

## 3. 建议方案：分级操作门控

### 3.1 核心思路

不是"登录时必须过 TOTP"，而是按操作风险分级：

```
低风险（普通登录后即可）：
  - 查看 manifest 列表
  - 查看账本和审计日志
  - 查看已发布路由

中风险（需要 TOTP 确认，session 内有效期 N 分钟）：
  - 提交新 manifest
  - 发布 / 下线 manifest

高风险（每次操作都需要 TOTP 实时确认）：
  - 变更 allowed_pay_to_addresses（收款地址白名单）
  - 创建新 API key
  - 吊销 API key
  - 绑定 / 解绑 TOTP 设备本身
```

### 3.2 理由

收款地址（`allowed_pay_to_addresses`）是资金流向的最终决定者。攻击者拿到 session cookie 后，能做的最严重的事就是把收款地址换成自己的。

对这类操作加一道实时 TOTP 确认，意味着：

- 即使 session 被劫持（XSS、cookie 盗取）
- 即使 Google 账号密码泄漏但 TOTP 设备没被拿走

攻击者都无法完成资金重定向。

---

## 4. 完整认证流程

### 4.1 首次注册

```
Provider → 点击"Google 登录"
         → Google OAuth 2.0 授权
         → 平台收到 id_token，取 sub（Google 唯一 ID）和 email
         → 创建 platform 账户，绑定 google_sub
         → 引导 provider 进入 TOTP 绑定页面
         → 平台生成 TOTP secret（RFC 6238）
         → 展示二维码（otpauth://totp/...）
         → Provider 用任意 TOTP app 扫码
         → Provider 输入 6 位 OTP 验证绑定成功
         → 生成备用恢复码（8 组，每组单次有效）
         → 账户就绪，颁发初始 write-scoped API key
```

### 4.2 日常登录

```
Provider → 点击"Google 登录"
         → Google OAuth 成功
         → 平台验证 google_sub 对应已注册账户
         → 建立 session（普通登录状态）
         → 可访问低风险操作
```

### 4.3 中/高风险操作

```
Provider → 请求高风险操作（如变更收款地址）
         → 前端弹出 TOTP 确认对话框
         → Provider 输入当前 6 位 OTP
         → 平台验证 TOTP（server-side，验证通过后不存明文 OTP）
         → 操作执行
         → 审计日志记录：操作者 google_sub + key_id + 操作类型 + TOTP 验证通过
```

中风险操作可以引入"TOTP session 有效期"（如 15 分钟内不重复验证），高风险操作每次都要求实时验证。

### 4.4 机器 / CI/CD 场景

```
CI/CD 脚本 → 携带 API key
           → Authorization: Bearer prov_key_xxx
           → 平台验证 key hash，确认 scope
           → 允许访问（不经过 OAuth，不经过 TOTP）
```

API key 不经过 OAuth 和 TOTP，因为这是机器场景。

但 API key 的**创建本身**需要高风险 TOTP 确认（人类操作），防止攻击者拿到 session 后悄悄生成新 key。

---

## 5. 数据模型变化

### 5.1 新增 ProviderAccount 表

```sql
CREATE TABLE provider_accounts (
    account_id      VARCHAR(64) PRIMARY KEY,   -- 平台内部 ID
    provider_id     VARCHAR(64) NOT NULL,       -- 关联 registry.providers
    google_sub      VARCHAR(128) NOT NULL UNIQUE, -- Google 唯一 ID
    email           VARCHAR(256) NOT NULL,
    display_name    VARCHAR(256),
    totp_secret     VARCHAR(256),               -- AES 加密存储
    totp_enrolled   BOOLEAN NOT NULL DEFAULT FALSE,
    totp_recovery_codes TEXT,                   -- 加密存储，bcrypt hash
    status          VARCHAR(32) NOT NULL DEFAULT 'active',
    created_at      DATETIME(6) NOT NULL,
    updated_at      DATETIME(6) NOT NULL
);
```

### 5.2 新增 ProviderSession 表

```sql
CREATE TABLE provider_sessions (
    session_id      VARCHAR(128) PRIMARY KEY,
    account_id      VARCHAR(64) NOT NULL,
    provider_id     VARCHAR(64) NOT NULL,
    totp_verified_at DATETIME(6),              -- NULL 表示本次 session 未做 TOTP 验证
    expires_at      DATETIME(6) NOT NULL,
    created_at      DATETIME(6) NOT NULL
);
```

### 5.3 审计日志新增字段

现有 `audit_events` 新增：

- `actor_account_id`：操作者平台账户 ID
- `actor_google_sub`：操作者 Google sub
- `totp_verified`：本次操作是否经过 TOTP 确认

### 5.4 对 provider_api_keys 的影响

新增 `created_by_account_id`，记录是哪个人类账户创建了这个 key，便于审计和离职清理。

---

## 6. TOTP secret 的安全存储

TOTP secret 是敏感数据，存入数据库前必须加密：

- 使用平台维护的 AES-256-GCM 密钥对 secret 加密
- 密钥通过环境变量（`PLATFORM_ENCRYPTION_KEY`）注入，不入库
- 恢复码存 bcrypt hash（类似密码），不存明文

这样即使数据库被拖走，攻击者也无法直接使用 TOTP secret。

---

## 7. Google OAuth 与 TOTP 的边界

一个容易产生的疑问：如果已经有 Google OAuth，为什么不让 Google 负责 2FA？

回答：

1. **控制权在 provider 手里，不在平台**：平台无法强制 provider 给 Google 账号开两步验证
2. **高风险操作的实时确认**：Google OAuth 的 2FA 在登录时做一次，session 有效期内不再要求。平台需要对特定操作（改收款地址）每次实时确认，这不是 Google OAuth 能提供的
3. **审计可追溯**：平台自己的 TOTP 确认可以在审计日志里精确记录"变更收款地址时经过了 TOTP 验证"，而 Google 2FA 是否触发对平台不可见

---

## 8. 边界情况处理

### TOTP 设备丢失

- Provider 使用预先生成的备用恢复码（注册时下载保存）
- 每个恢复码单次有效，用后作废
- 恢复码全部用尽时，需要联系平台人工核验身份重置 TOTP

### Google 账号被停用

- 平台 `provider_accounts.status = suspended`，禁止登录
- 已颁发的 API key 仍然有效（机器流量不中断）
- 运营可以手动把 provider 账户绑定到新 Google 账号

### 多人共用同一 provider_id

- 每个操作人员创建独立的 `provider_account`，都绑定自己的 Google 账号
- `provider_accounts` : `provider` = N:1
- 权限统一在 `provider` 级别，`provider_account` 只做身份区分
- 离职时只需要删除对应 `provider_account`，不影响其他成员和 API key

---

## 9. 实施阶段建议

### Phase 2A：Google OAuth 登录

- 接入 Google OAuth 2.0 / OpenID Connect
- 创建 `provider_accounts` 表，注册时绑定 `google_sub`
- 控制台 UI 支持 Google 登录跳转和 session 管理
- 现有 API key 认证继续有效，两条路径并存
- 此阶段无 TOTP，只是把注册从"填邮箱"改成"Google 登录"

### Phase 2B：TOTP 绑定与高风险门控

- 实现 TOTP 注册流程（生成 secret、二维码、验证绑定、备用码）
- `PLATFORM_ENCRYPTION_KEY` 加密存储 TOTP secret
- 高风险 API 加 TOTP 中间件：`PUT /platform/providers/{id}/pay-to-addresses`、`POST .../api-keys`、`DELETE .../api-keys/{keyID}`
- 审计日志补 `totp_verified` 字段
- 此阶段 TOTP 为**强制**（不绑定无法执行高风险操作）

### Phase 2C：多账户协作与离职管理

- 支持 provider 下多个 `provider_account`
- 控制台展示"操作成员列表"
- 成员移除不影响 API key 和 manifest

---

## 10. 与 Stripe 路径的关系

如果未来引入 Stripe 充值（Buyer 路径），Google OAuth 层可以被复用：

```
Google 账号
    ├── 作为 Provider Account → 管理 manifest、收款地址
    └── 作为 Buyer Account   → Stripe 充值、Agent API key 管理
```

同一个 Google 账号可以同时是 Provider 和 Buyer，控制台根据角色展示不同功能。

TOTP 绑定在账号级别，对两种角色的高风险操作都生效。

---

## 11. 结论

Google OAuth + 平台自有 TOTP 是正确的组合，但两者职责不同：

- Google OAuth 解决"是谁登录"的问题
- 平台 TOTP 解决"高风险操作的实时授权确认"问题
- 两者不能互相替代，也不重复

建议按 Phase 2A → 2B → 2C 顺序推进，不要试图一次性全部实现。Phase 2A（Google 登录）可以在没有 UI 的情况下先对接 OAuth 流程，Phase 2B 在控制台 UI 稳定后再做 TOTP 绑定体验。

API key 机制在整个过程中保留，作为机器访问层，不受 OAuth 和 TOTP 影响。
