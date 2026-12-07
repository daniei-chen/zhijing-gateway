# 智境网关生产运维脚本

本目录存放**生产机实际运行的**发布与运维脚本。脚本入仓的目的是让这些逻辑可审计、可 diff、可回滚，而不是散落在生产机磁盘上（此前 `japan_maintenance.py` 只存在于 `/opt/zhijing-sub2api/`，版本无法追溯）。

## japan_maintenance.py

日本生产机的健康看护与备份脚本，由两个 systemd 单元驱动：

| 单元 | 周期 | 调用 |
| --- | --- | --- |
| `zhijing-japan-health.timer` | 60s | `python3 japan_maintenance.py watch` |
| `zhijing-japan-backup.timer` | 每日 | `python3 japan_maintenance.py backup` |

### 部署位置

生产机路径为 `/opt/zhijing-sub2api/japan_maintenance.py`，权限 `0755 root:root`。更新方式：

```sh
# 先备份，再覆盖，再语法校验，最后跑一次只读 watch 验证
cp -a /opt/zhijing-sub2api/japan_maintenance.py \
      /opt/zhijing-sub2api/japan_maintenance.py.bak-$(date -u +%Y%m%dT%H%M%SZ)
install -m 0755 deploy/zhijing/japan_maintenance.py /opt/zhijing-sub2api/japan_maintenance.py
python3 -m py_compile /opt/zhijing-sub2api/japan_maintenance.py
/usr/bin/python3 /opt/zhijing-sub2api/japan_maintenance.py watch
```

脚本改动**不需要重启容器、不需要 reload Nginx**：下一次 timer 触发即生效。

### watch 的输出契约

一次 `watch` 输出一行 JSON，关键字段：

- `local_health`：`http://<当前主实例端口>/health` 是否 200（端口从 Nginx `upstream` 的 peers 块解析）
- `ops.certs[]`：Nginx 实际在用的每一张证书的剩余天数
- `ops.cert_days_left` / `cert_ok`：取所有证书中最早到期的一张
- `ops.backup_ok` / `backup_age_hours`：最近一次备份的年龄（>12h 视为异常）
- `ops.disk_ok` / `disk_free_gb`：根分区使用率是否低于 85%
- `ops.db_ok`：宿主机直连 PostgreSQL 执行 `select 1`
- `ops.billing_ok` / `billing_failures_pending`：待重放计费失败数（>0 需人工介入）
- `ops.pitr_ok` / `pitr_age_hours`：48h 基础备份与保留策略清理是否按时完成

### 自动重启默认关闭

`watch` 在老版本里会对本机健康失败执行 `docker restart`。重启窗口内请求必然失败，与"不停机"要求冲突，因此**默认关闭**：只有显式设置环境变量 `ZHIJING_AUTO_RESTART=1` 才恢复旧行为。默认行为是记录状态并置 `restart_skipped=auto_restart_disabled`，由人工或发布流程处置。

### 已知边界

- `check_ops_baselines()` 里的证书检查会逐个读取 Nginx 配置中出现的证书路径；如果某张证书文件不存在会被跳过，不会报错。
- 备份是「库完整性优先」：`pg_dump -Fc` + `pg_restore --list` 校验 + Redis `SAVE`，但 Redis 快照与数据库不同步（`redis_snapshot_simultaneous_with_database=false`），恢复时以数据库为计费权威。
- 源站备份落在同一块磁盘（`/var/backups/zhijing-sub2api`），所以额外有异地副本（见下）。

## 异地备份（入口机侧）

源站的 `/var/backups/zhijing-sub2api` 与生产在同一块盘，磁盘故障会同时带走两者。入口机 `175.27.132.225` 上有 `/usr/local/bin/zhijing-offsite-pull.sh`（0700），用既有的 `wb2api_backup_ed25519` 主动从源站拉最新一份备份到 `/srv/zhijing-offsite/<stamp>/`，保留最近 3 份：

```sh
sudo /usr/local/bin/zhijing-offsite-pull.sh
# offsite ok: 20261114T061826Z -> /srv/zhijing-offsite/20261114T061826Z (7.2M)
```

脚本自带三道校验：远端找不到备份即失败、rsync 后 `database.dump` 缺失即失败、只轮转保留最新 3 份。

**定时调度需要手动安装一次**（入口机与本机 guard 都不允许自动写 cron/systemd 配置）：

```sh
echo '17 */6 * * * root /usr/local/bin/zhijing-offsite-pull.sh' | sudo tee /etc/cron.d/zhijing-offsite
```

在此之前可手动执行。恢复演练做法见 `AUDIT-20261114.md` 的"备份恢复演练"一节（临时库 `pg_restore` 后比对表数/行数，再 `DROP DATABASE`）。

## nginx/

`nginx/zhijing.kaogong.art.edge.conf` 是国内入口机（`175.27.132.225`）终止 TLS 并回源日本生产机的站点配置模板。源站侧的完整站点配置包含大量主机特定路径与历史回滚注释，不入仓；发布脚本与 `zero-downtime-deploy.sh` 通过 `# ---- zhijing-peers-begin/end ----` 标记块管理 upstream 主备。

## zero-downtime-deploy.sh

零停机发布脚本，见 `../ZHIJING_ZERO_DOWNTIME.md`。要点：候选实例先在独立 loopback 端口通过 `/readyz`，再改 upstream、`nginx -t`、`reload`，失败自动恢复快照。

## 源站敏感端点拒绝清单与校验

`nginx/zhijing.origin.deny.conf` 是源站侧的 403 模板：换二进制（`/api/v1/admin/system/{update,rollback,restart}`）、备份整组、导出类接口都在 Nginx 层直接拒绝，不依赖源站站点配置里的手工条目。源站站点配置仍然不入仓，但这份清单入仓后可以 diff、可以检查 —— 在站点 `server { }` 块里 `include` 它即可。

`verify-sensitive-endpoints.sh` 从外部逐条探测这些路径，不带凭据，任何一条不是 403 就非零退出并打印实际状态码：

```sh
deploy/zhijing/verify-sensitive-endpoints.sh --base-url https://<host>
# 需要指定站点名或按 IP 校验时：--host <name> / --resolve <host>:443:<addr>
```

`zero-downtime-deploy.sh` 可以用 `VERIFY_SENSITIVE_ENDPOINTS=1` 把它接进发布流程（默认关闭）。

## 控制台升级 Docker 网关

控制台分别显示智境正式发布和 Sub2API 上游版本。管理员确认智境目标版本并完成现有会话的二次验证后，应用通过 Unix socket 提交该版本。宿主机从智境 GitHub 最新稳定发布下载 `docker-release.json`，核对发布附件的 SHA-256、Git tag 指向的完整提交和本机架构对应的 GHCR 摘要。完整发布和精简发布均由 Release 工作流从 Buildx 推送结果生成该附件。

发布执行端只监听 Unix socket。套接字目录 `/var/lib/zhijing-upgrade/socket` 由 root 持有，访问限于专用组。目录持久化，Docker 可在宿主机重启后先启动容器，执行端随后重建套接字。宿主机按摘要拉取镜像，核对 OCI 来源、版本和提交，在独立 loopback 端口检查候选的就绪状态和 `/api/release`，再 reload Nginx。切流与观察期间会验证源站响应版本及业务错误计数。失败时回切并核验旧路由。宿主机保存任务状态和回切快照，执行端重启时会先处理未完成的回切。

### JP147 后续部署顺序

1. 发布包含本功能的智境正式镜像。确认 release 同时有 `docker-release.json`，并核查候选与当前版本能在同一 PostgreSQL、Redis 和数据挂载上并行运行。回切恢复的是 Nginx 路由，数据库迁移随镜像启动执行。
2. 核对 JP147 的活动主实例、在线备实例、Nginx 源站及 PostgreSQL 容器参数，再安装 host agent。以下命令从拟部署提交的工作树根目录执行。

   ```sh
   getent group zhijing-upgrade >/dev/null || sudo groupadd --system zhijing-upgrade
   sudo install -d -m 0755 -o root -g root /opt/zhijing-upgrade
   sudo install -m 0755 -o root -g root \
     deploy/zhijing/docker-upgrade-agent.py deploy/zhijing/zero-downtime-deploy.sh \
     deploy/zhijing/verify-sensitive-endpoints.sh /opt/zhijing-upgrade/
   sudo install -m 0644 -o root -g root deploy/zhijing/zhijing-docker-upgrade.service \
     /etc/systemd/system/
   ```

   在 root 管理的 `/etc/zhijing-docker-upgrade.env` 配置 `NGINX_SITE`、`PUBLIC_HOST`、`PG_CONTAINER`、`PG_USER` 和 `PG_DB`。设置 `VERIFY_SENSITIVE_ENDPOINTS=1` 并验证源站现有拒绝清单，包括 `/api/v1/admin/system/update`。配置文件由 systemd 加载。

   ```sh
   sudo systemctl daemon-reload
   sudo systemctl enable --now zhijing-docker-upgrade.service
   sudo curl --unix-socket /var/lib/zhijing-upgrade/socket/agent.sock http://localhost/
   ```

3. 用宿主机运维流程引导首次升级。用经核实的官方镜像摘要启动支持控制台升级的候选，沿用 `zero-downtime-deploy.sh` 的现有镜像、活动容器和 Nginx 参数，并设置 `UPGRADE_SOCKET_DIR=/var/lib/zhijing-upgrade/socket` 及 `UPGRADE_SOCKET_GID=$(getent group zhijing-upgrade | cut -d: -f3)`。脚本会给候选加专用组和只读 socket 目录，并设置 `SECURITY_DOCKER_UPGRADE_SOCKET=/run/zhijing-upgrade/agent.sock`。核对源站 `/readyz`、`/api/release`、主备路由和管理员读取 `GET /api/v1/admin/system/docker-upgrade`。原地换二进制的入口继续受现有 403 限制。
4. 从同一提交构建独立的公网工作台。Release 工作流生成镜像内嵌的前端，工作台构建使用独立输出目录和 `/app-assets/` 基路径。

   ```sh
   workbench_dist=$(mktemp -d)
   (
     cd frontend
     pnpm install --frozen-lockfile
     pnpm run check:i18n
     pnpm exec vue-tsc --noEmit
     pnpm exec vite build --base=/app-assets/ --outDir "$workbench_dist"
   )
   sudo env DIST="$workbench_dist" PUBLIC_HOST="$PUBLIC_HOST" deploy/zhijing/deploy-workbench-static.sh
   ```

   用管理员登录工作台，打开版本菜单并刷新，核对当前版本、智境正式发布和上游基线。后续有更新的智境正式镜像时，确认目标、完成二次验证，等待宿主机任务给出结果。

   静态发布脚本会先核对构建产物中的 DOMPurify 和 Vue I18n 版本，拒绝含有已知旧依赖的构建。也可以单独执行 `python3 deploy/zhijing/verify-workbench-dependencies.py "$workbench_dist"` 检查待发布目录。定制工作台从对应源码构建时应保留字体、品牌样式与会话脚本。符合下述摘要基线的现有产物也可以使用兼容构建流程。Docker 镜像更新后，公网静态工作台仍需独立发布。

   v0.2.29 为现有定制工作台提供兼容安全构建。基线目录应来自经核验的现有工作台快照，包含 `index.html` 和 `app-assets/`。构建器核对原运行库摘要，复用既有 Vue 运行时，从锁定依赖重建 DOMPurify 和 Vue I18n，并输出独立版本的资源目录。CSS、字体及会话恢复脚本保留原始字节，Logo 等资源随版本目录交付。输入快照和输出目录应分别保存。

   ```sh
   pnpm --dir frontend install --frozen-lockfile
   node deploy/zhijing/build-workbench-security.mjs "$baseline" "$workbench_dist" v0.2.29
   python3 deploy/zhijing/verify-workbench-dependencies.py "$workbench_dist"
   sudo env DIST="$workbench_dist" PUBLIC_HOST="$PUBLIC_HOST" deploy/zhijing/deploy-workbench-static.sh
   ```

   `workbench-manifest.json` 记录依赖版本及输入、输出文件的 SHA-256。发布工作台附件时同时提供该清单、输入快照和校验和，便于复现。静态脚本在入口切换前复制完整新目录，验证失败恢复旧入口。旧资源支持已打开页面继续加载。

宿主机日志可用 `journalctl -u zhijing-docker-upgrade.service` 查看。若控制台显示回退未能通过验证，先排查源站 Nginx 和旧容器，再重启执行端恢复待处理快照。控制台会在确认恢复后重新接受升级。
