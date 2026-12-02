# 从验证码 App 迁移到通行密钥

启用迁移后，系统停止新开通六位验证码 App。旧账户可用原有验证码完成登录，然后在个人资料里添加通行密钥并确认迁移。迁移成功时清除旧的验证码密钥并撤销该账户原有的浏览器会话。之后用通行密钥登录，密码和第三方登录不能单独登录该账户。

1. 先升级所有网关实例，让它们支持迁移 254 和通行密钥账户。各实例使用相同的 `webauthn.rp_id` 和 `webauthn.rp_origins`，生产配置使用实际 HTTPS 地址。先保持 `webauthn.totp_retirement_enabled` 为 `false`。
2. 用管理员账户在实际访问域名创建通行密钥，退出后验证能用它登录。为每个管理员添加第二把独立通行密钥或硬件安全密钥。
3. 确认所有实例已升级且管理员能使用通行密钥后，统一启用 `webauthn.totp_retirement_enabled`，或设置 `WEBAUTHN_TOTP_RETIREMENT_ENABLED=true`，然后重新加载浏览器页面。启用后管理员敏感操作以通行密钥复核，清空审计日志仍要求单独验证。系统设置中的开关不能关闭通行密钥登录。
4. 通知已有绑定的用户前往个人资料完成迁移。未迁移账户保留原有六位验证码登录校验，迁移也允许没有已知密码的 OAuth 注册用户使用旧验证码添加通行密钥。迁移需要先出示旧验证码，再用通行密钥确认。迁移后须重新登录，账户至少保留一把通行密钥。

升级期间可以用只读 SQL 查看进度：

```sql
SELECT count(*) FILTER (WHERE totp_enabled) AS remaining_totp,
       count(*) FILTER (WHERE passkey_required) AS migrated_to_passkey
FROM users
WHERE deleted_at IS NULL;
```

如有旧验证码或通行密钥遗失的用户，先按站点的身份核验和恢复流程处理。迁移入口不会在缺少旧验证时批量切换账户，最后一把通行密钥也不能通过自助操作删除。待迁移数归零后，日常登录和敏感操作均可使用通行密钥。保留 `TOTP_ENCRYPTION_KEY`，网关也用它解密其他已存储的凭据。

开始迁移后，各实例继续使用已验证的 WebAuthn 配置和支持 `passkey_required` 的版本。回退到不认识该字段的版本会让已迁移账户失去登录策略保护。部署需要回退时，应使用保留该策略的版本，并在回退前验证通行密钥登录仍可用。
