# 验证码 App 下线

升级会自动执行迁移 255，关闭站点和已有账户的六位验证码 App 绑定状态。原来用密码或第三方账号登录的用户可继续使用这些凭据。已经切换为通行密钥登录的账户继续用通行密钥。注册、找回密码和绑定邮箱需要的邮件验证码仍按站点设置发放。

升级各网关实例后，刷新工作台即可使用新流程。升级前打开的验证码页面应重新发起登录。原先已迁移到通行密钥的部署应沿用有效的 WebAuthn 配置和登录域名。清空审计记录等需要重新核验的操作会要求当前密码或通行密钥。

迁移保留历史加密字段以兼容上一版数据库结构。保留部署中的 `TOTP_ENCRYPTION_KEY`，它也用于解密现有备份配置和其他存储凭据。

可用只读查询核对升级结果：

```sql
SELECT count(*) FILTER (WHERE totp_enabled) AS remaining_app_enabled,
       count(*) FILTER (WHERE passkey_required) AS passkey_accounts
FROM users
WHERE deleted_at IS NULL;
```
