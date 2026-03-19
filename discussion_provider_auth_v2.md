# Provider 身份认证重设计（V2）

更新时间：2026-03-15
状态：讨论稿

> 本稿基于 discussion_provider_auth_design.md 的进一步收口。
> 核心调整：API key 不再是 provider 的主要交互方式，人类操作者全部走 Google 账号 + TOTP。

---

## 1. 重新定位 API key 的角色

### 1.1 原来的问题

原方案把 API key 作为控制平面的主要认证方式，provider 的所有操作（提交 manifest、发布接口、改收款地址）都靠 key 完成。

这有一个根本性缺陷：**API key 是给机器用的，不是给人用的。**

人类保管 API key 的问题：

- 容易写进代码然后提交到 git
- 丢了不知道去哪找
- 不知道 key 有没有被别人用过
- 一旦泄漏，攻击者可以静默地把收款地址换成自己的，provider 完全不知情

### 1.2 新的定位

```
人类操作者（provider 团队成员）
    └── Google 账号 + TOTP → 控制台所有操作

机器 / CI/CD
    └── API key → 仅用于自动化发布 manifest（只读或受限写）
                  key 由人类在控制台创建，创建本身需要 TOTP
```

API key 仍然存在，但：

- 不能用来做高风险操作（改收款地址、吊销 key、绑定新 TOTP 设备）
- 只能做中低风险的自动化操作（提交 manifest、查询账本）
- key 的生命周期由人类通过控制台管理，不能自己创建自己

---

## 2. 登录与操作认证模型

### 2.1 三层认证

```
层 1：Google OAuth（你是谁）
    provider 用 Google 账号登录，平台不管密码

层 2：TOTP（你现在持有什么）
    平台颁发 TOTP secret，绑定到 provider account
    每次高风险操作前实时验证

层 3：收款地址变更专属保护（待补充）
    ← 你的消息在这里被截断，等你补充
```

### 2.2 操作分级

| 风险等级 | 操作 | 认证要求 |
|---|---|---|
| **低** | 查 manifest 列表、查账本、查审计日志 | Google 登录 session |
| **中** | 提交 manifest、发布/下线 manifest | Google session + TOTP（15 分钟内有效） |
| **高** | 创建 API key、吊销 API key | Google session + TOTP（每次） |
| **极高** | 变更 `allowed_pay_to_addresses` | Google session + TOTP（每次）+ [待补充] |

### 2.3 API key 的权限上限

即使是 write-scoped API key，也被硬性限制：

```
API key 允许：
  ✓ POST /platform/providers/{id}/manifests       提交 manifest
  ✓ POST /platform/providers/{id}/manifests/{id}/publish   发布
  ✓ POST /platform/providers/{id}/manifests/{id}/unpublish 下线
  ✓ GET  /platform/providers/{id}/*               所有查询

API key 禁止（无论 scope）：
  ✗ PUT  /platform/providers/{id}/pay-to-addresses   改收款地址
  ✗ POST /platform/providers/{id}/api-keys           创建新 key
  ✗ DELETE /platform/providers/{id}/api-keys/{id}   吊销 key
  ✗ TOTP 绑定 / 解绑
```

这些被禁止的操作**只能由通过 Google + TOTP 认证的人类会话执行**，API key 无论多高权限都不行。

---

## 3. 收款地址变更的专属保护

收款地址（`allowed_pay_to_addresses`）是整个系统资金流向的最终决定者，改错了等于资金直接流向攻击者。

### 3.1 完整保护机制（已确认）

四层保护叠加：

```
层 1：Google session 在线（身份）
层 2：实时 TOTP 验证（第二因子）
层 3：6 小时延迟生效（时间窗口）
层 4：Gmail 通知（异步告警）
```

### 3.2 变更流程

```
[申请阶段]
Provider 在控制台点击"修改收款地址"
  → 弹出 TOTP 输入框（实时验证，不用 session 缓存的 TOTP 状态）
  → TOTP 通过
  → Provider 填写新地址列表，点击"提交变更"
  → 平台写入 pay_to_address_changes：
        status = pending
        effective_at = NOW() + 6 hours
  → 立即向 provider 的 Gmail 发送通知邮件（邮件 A）

[等待阶段 - 6 小时内]
Provider 可以在控制台"取消此次变更"
  → 取消同样需要 TOTP 验证
  → status = cancelled
  → 向 Gmail 发送取消确认邮件

[生效阶段]
6 小时到期，后台 job 扫描 pending 且 effective_at <= NOW() 的记录
  → 将新地址写入 providers.allowed_pay_to_addresses
  → status = effective
  → 向 Gmail 发送生效通知邮件（邮件 B）
  → 写审计日志（变更前后的地址列表、申请时间、生效时间、操作人）
```

### 3.3 两封邮件的内容

**邮件 A：变更申请通知（立即发送）**

```
主题：[X402 Platform] 收款地址变更申请 - 将于 6 小时后生效

您好，

我们收到了您的收款地址变更申请：

变更前：
  0xABC...（旧地址列表）

变更后：
  0xDEF...（新地址列表）

申请时间：2026-03-15 14:00 UTC
生效时间：2026-03-15 20:00 UTC（6 小时后）

如果这是您本人操作，无需任何操作，变更将在 6 小时后自动生效。

如果这不是您本人操作，请立即点击以下链接取消变更：
  https://platform.example.com/providers/xxx/pay-to-changes/yyy/cancel?token=zzz

取消链接有效期：5 小时 30 分钟

—— X402 Platform 安全团队
```

**邮件 B：变更生效通知（生效时发送）**

```
主题：[X402 Platform] 收款地址变更已生效

您好，

您的收款地址变更已于 2026-03-15 20:00 UTC 生效。

当前有效收款地址：
  0xDEF...（新地址列表）

如果您对此有疑问，请联系 support@platform.example.com

—— X402 Platform 安全团队
```

### 3.4 取消链接的安全设计

取消链接包含一个单次有效 token（不是 session cookie）：

```
token = HMAC-SHA256(change_id + account_id + created_at, PLATFORM_SECRET)
```

- token 绑定到具体的 change_id，不能跨申请复用
- 有效期 5.5 小时（留 30 分钟缓冲，6 小时到期前可取消）
- 点击后跳转到控制台，要求再次 TOTP 验证才能最终取消（防止邮件链接被第三方点击）
- 一旦用过或变更已生效，token 立即失效

### 3.5 为什么是 6 小时

- 太短（< 1 小时）：provider 可能正在睡觉，看不到邮件
- 太长（> 24 小时）：如果 provider 真的想更换地址，等待体验太差
- 6 小时：覆盖大多数时区的"一觉醒来能看到邮件"场景，同时不过度拖延正常操作

对于**首次注册时提交的初始收款地址**，不需要 6 小时等待（此时账户刚创建，没有历史资金流向可攻击），直接生效。

---

## 4. 账户数据模型

### 4.1 provider_accounts

```sql
CREATE TABLE provider_accounts (
    account_id        VARCHAR(64)  PRIMARY KEY,
    provider_id       VARCHAR(64)  NOT NULL,
    google_sub        VARCHAR(128) NOT NULL UNIQUE,
    email             VARCHAR(256) NOT NULL,
    display_name      VARCHAR(256),
    totp_secret_enc   TEXT,                          -- AES-256-GCM 加密
    totp_enrolled     BOOLEAN      NOT NULL DEFAULT FALSE,
    totp_recovery_enc TEXT,                          -- bcrypt hash 列表，加密存储
    role              VARCHAR(32)  NOT NULL DEFAULT 'member',  -- owner / member
    status            VARCHAR(32)  NOT NULL DEFAULT 'active',
    created_at        DATETIME(6)  NOT NULL,
    updated_at        DATETIME(6)  NOT NULL,
    INDEX idx_provider_id (provider_id)
);
```

### 4.2 provider_sessions

```sql
CREATE TABLE provider_sessions (
    session_id        VARCHAR(128) PRIMARY KEY,
    account_id        VARCHAR(64)  NOT NULL,
    provider_id       VARCHAR(64)  NOT NULL,
    totp_verified_at  DATETIME(6),     -- NULL = 本次 session 未做 TOTP
    totp_valid_until  DATETIME(6),     -- 中风险操作 TOTP 有效期
    expires_at        DATETIME(6)      NOT NULL,
    created_at        DATETIME(6)      NOT NULL,
    INDEX idx_account_id (account_id)
);
```

### 4.3 pay_to_address_changes（收款地址变更记录）

```sql
CREATE TABLE pay_to_address_changes (
    change_id         VARCHAR(64)  PRIMARY KEY,
    provider_id       VARCHAR(64)  NOT NULL,
    requested_by      VARCHAR(64)  NOT NULL,   -- account_id
    old_addresses     TEXT         NOT NULL,   -- JSON array
    new_addresses     TEXT         NOT NULL,   -- JSON array
    status            VARCHAR(32)  NOT NULL DEFAULT 'pending',
                                               -- pending / effective / cancelled
    totp_verified_at  DATETIME(6)  NOT NULL,
    effective_at      DATETIME(6)  NOT NULL,   -- 生效时间（提交时间 + timelock）
    cancelled_at      DATETIME(6),
    cancel_reason     VARCHAR(256),
    created_at        DATETIME(6)  NOT NULL,
    INDEX idx_provider_pending (provider_id, status)
);
```

### 4.4 对 provider_api_keys 的修改

新增字段：

```sql
ALTER TABLE provider_api_keys
    ADD COLUMN created_by_account_id VARCHAR(64),  -- 哪个人类账户创建的
    ADD COLUMN machine_only BOOLEAN NOT NULL DEFAULT TRUE;
                                                   -- 标记此 key 不能做高风险操作
```

---

## 5. 控制台 UI 流程

### 5.1 首次注册

```
访问控制台 → 点击"Google 登录"
           → Google OAuth 授权完成
           → 平台创建 provider_account，绑定 google_sub
           → 强制进入 TOTP 绑定页（跳过前不能进入控制台）：
               1. 展示 QR 码（otpauth://totp/X402:email@example.com?...）
               2. 引导用 Google Authenticator / Authy / 任意 TOTP app 扫码
               3. 输入当前 6 位 OTP 验证成功
               4. 展示 8 个备用恢复码，要求下载/复制后才能继续
           → 进入控制台主界面
```

### 5.2 日常登录

```
访问控制台 → Google OAuth（已有账号直接跳转）
           → 建立 session（低风险操作立即可用）
           → 触发中/高风险操作时，弹出 TOTP 输入框
```

### 5.3 变更收款地址（完整流程）

```
Provider → 控制台点击"修改收款地址"
         → 弹出 TOTP 输入框（每次实时验证，不使用缓存状态）
         → TOTP 通过后展示变更表单
         → Provider 填写新地址列表，点击"提交变更"
         → 写入 pay_to_address_changes（status=pending，effective_at=NOW+6h）
         → 立即向 Gmail 发送"变更申请通知"邮件（含取消链接）
         → 控制台展示"变更将于 [时间] 生效，6 小时内可取消"

         ---6 小时窗口---

         如果 Provider 点取消：
         → 弹出 TOTP 验证
         → status = cancelled
         → 发 Gmail 取消确认邮件

         6 小时到期，后台 job 触发：
         → 写入新地址到 providers 表
         → status = effective
         → 发 Gmail 生效通知邮件
         → 写审计日志
```

---

## 6. 安全存储要点

| 数据 | 存储方式 |
|---|---|
| Google OAuth token | 不存，只存 google_sub（唯一 ID） |
| TOTP secret | AES-256-GCM 加密，密钥通过 `PLATFORM_TOTP_ENCRYPTION_KEY` 环境变量注入 |
| 备用恢复码 | 每个码 bcrypt hash，原码只在生成时展示一次 |
| Session token | 存 DB 的 hash，Cookie 发给浏览器 |
| API key | SHA-256 hash，原码注册时展示一次 |

---

## 7. 实施分阶段

### Phase 2A：Google OAuth 登录（无 TOTP）

- 接入 Google OAuth 2.0 / OpenID Connect
- 创建 `provider_accounts`、`provider_sessions` 表
- 控制台支持 Google 登录，替代当前的 API key 注册流程
- 现有 API key 认证并行保留（机器访问不中断）

### Phase 2B：TOTP 绑定与操作门控

- 实现 TOTP 注册流程（secret 生成、QR 展示、验证、备用码）
- TOTP secret AES 加密存储
- 高风险 API 中间件增加 TOTP 校验
- `pay_to_address_changes` 表 + 变更流程（含待补充的时间锁/邮件机制）
- 审计日志补 `actor_account_id`、`totp_verified`

### Phase 2C：多成员协作

- `provider_accounts` 支持 N:1（一个 provider 多个成员账户）
- owner 角色可以邀请/移除成员
- 每个成员各自绑定 Google 账号和 TOTP
- 离职：删除成员账户，API key 和 manifest 不受影响

---

## 8. 待拍板项

- [ ] **Phase 2A 的触发时机**：是等控制台 UI 建立再做，还是先做 API 层，UI 后补？
- [ ] **旧有 API key 的迁移策略**：当 Google OAuth 上线后，旧 key 是继续有效还是要求重新绑定到 Google 账号？
- [ ] **Gmail 发送服务选型**：自建 SMTP、SendGrid、还是 Google Workspace API？
- [ ] **6 小时 job 的实现**：platformd 后台 goroutine（类似 pending_cleanup），还是独立的 cmd/paytochanged 进程？
