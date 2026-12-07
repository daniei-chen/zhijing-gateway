# 上游边界与回灌规则

## 当前同步状态

本轮同步基线为 Sub2API `v0.2.27`，提交 `4f41f253f4422753ce7ba16f7ad7ab5d0bdf05e5`。智境后端按 `v0.2.21` 三方基线逐文件合入上游至 `v0.2.27`，保留本地计费、安全、认证、住宅代理和部署扩展。`frontend/` 与 `backend/internal/web/dist/` 保持当前智境版本。

版本检测服务的 `upstreamBaselineVersion` 已更新为 `v0.2.27`，后续稳定发布会在管理台显示为待同步版本。

在此基线上单独回灌以下后端稳定性修复。

- `ff06dab68d956f4767232ad6204a2ca7c3b3a671` 将 Responses 断流熔断限定为账号与代理的组合，并为无可用账号诊断增加有界的 5 秒进程内缓存与并发查询合并。
- `337e33bda5a7cff215a0c88a15546ada8be961a3` 补记开始输出后的流内错误，每条失败流记录一次原始上游错误与请求编号。
- `d07f63ddf8dd57216151d227e21b350ff09bd746` 与补充修复 `332f45f858694c28f80314ea53ed7a67b3a3430c` 根据过载响应的原始 `Retry-After` 决定同账号重试或切号，覆盖 HTTP 429 包装的过载错误。

合并诊断缓存时保留智境现有的可用模型提示，并在缓存命中测试中验证提示内容。池模式仍沿用上游的有限同账号重试策略，过载信号保持请求级语义。上述回灌不更新整体上游版本基线，不引入数据库迁移、依赖升级或部署配置变更。

本次同时处理前端依赖安全告警。DOMPurify 升至 `3.5.1`，Vue I18n 及消息编译器升至 `11.4.25`，对应上游当前使用的 `^3.5.0` 与 `^11.4.25` 范围。上游仍使用 Vite 5 与 Vitest 2，本地为修复构建和测试工具告警，采用 Vite `6.4.6` 与 Vitest / coverage-v8 `4.1.12`，并更新有告警的间接依赖。依赖覆盖规则附有 ExcelJS 工作簿读写、带花括号路径的归档排除和 lint 缓存删除验证。构造函数模拟按 Vitest 4 要求调整，现有页面代码和样式沿用当前版本。上述依赖调整需随后续上游同步保留或用已修复版本替代，上游已升级的 DOMPurify 与 Vue I18n 无需重复回灌。

> 一句话：智境网关是 `Wei-Shaw/sub2api` 的改写版，**一切改动跟随上游**。改上游拥有的文件，PR 描述里必须写清「上游是否同样有该问题、是否需要回灌」。写不出这一句，说明边界没搞清。

## 2026-12-07 稳定性与安全回灌

在 `v0.2.27` 基线上接入上游已经修复的以下问题，整体同步基线继续标为 `v0.2.27`。

| 行为 | 上游提交与验证范围 |
|---|---|
| SSE 异步读取发生 panic 时，通过已有扫描错误通道结束当前请求，已收到终止事件时保留用量 | `cad3805f16d970dfc52b1b20d2747ca603650c7e`、`a70cfcdc22861a4b4d46e5bfe70286ef95e553f7`，覆盖首输出保护与终止后异常 |
| 容量降载转发移除客户端重试延迟，真实限流保留重置提示 | `c8c1e7e6496cbb400f4aed4fbf94836c5f0b98a6`，覆盖 SSE、WebSocket 与既有 HTTP 错误响应 |
| WebSocket 每轮在有界用户队列中等待最多 60 秒 | `7e0edb310f04f023e7b6ff1f7a7af7ed12cd9e21`，覆盖队列满、超时、取消和槽位释放，沿用智境动态并发与 API Key 槽位追踪 |
| 无法解析父响应或无法完整重放的续接请求明确报错，切换上下文窗口时清除旧重放状态 | `622ad4902`、`5746b50e8`、`e7bf4232c`、`ee99ee1e2`、`4e694a374`、`905893ca9`、`57a990faf`，覆盖账号粘连、HTTP 桥接、工具输出校验和当前轮故障转移 |
| 自定义 API Key 的格式、占用与插入冲突使用同一客户端错误 | `c678e772af21160efc875ef73bde29f4af594480`，覆盖成功创建、软删除后重用与唯一约束竞态 |
| Responses 终止事件只有推理项时按无可见输出处理，保留文本、拒绝、工具调用、生图与不完整终止事件的既有语义 | `470dba8363c906bdf2708ab9a1619d3a1fb084ff`，覆盖显式空错误、已累计用量和正常可见输出 |
| 非流式 JSON 被上游误标为 SSE 时保留 JSON 用量并纠正响应类型 | `02b4054f57bcc3923fe037a4fb05bb292e45c1d4`、`29965f06503b965e0c48f4398d75192f59c16a87`、`7586a4ecf`、`05dac5896`，覆盖普通与透传处理、真实 SSE、缓存和生图用量及本地 `data` 包装兼容 |
| GLM-5.3 系列与 GLM-5.4 的 `low` 推理档保持原生值，补齐 GLM-5.4 的 OpenAI 和 Anthropic thinking 归一化 | Sub2API #9264，合并提交 `50481942071ea7b0a68e407d324b00730eb719e2`，覆盖低、中、高档和旧模型保持行为 |
| MiniMax M4 支持显式 `max` 推理档，并补齐官方兜底价格与缓存用量计费 | Sub2API #9295，提交 `ec333013a8e9f34e1917221a655e261bdd58764b0`，通过完整 Responses 记录和余额结算回归核对 |

这些问题在 Sub2API 已有对应修复，本次采用定向回灌及智境兼容适配，无需重复向上游提交相同补丁。数据库迁移与代理设置沿用本地基线。

另外修复上游 HTTP 桥接补丁的一处遗漏。上游 `aa5d53fe8` 的 `prepareOpenAIWSHTTPBridgeBody` 仍会删除已接受的 API Key 续接父响应编号。智境对已绑定且允许存储的 API Key 续接保留该编号及后续轮的原生续接，使用本地完整重放时移除编号，避免历史重复。跨连接续接复用现有 HTTP 用户归属校验，并给桥接响应保存归属。新增测试核对跨用户拒绝、同用户多 Key 兼容及两轮上游请求体。这项修复适合以不含部署信息的独立补丁回灌上游。

当前轮故障转移的处理器测试同时检查两种历史来源。同连接保留完整历史时，替代账号收到全部输入和输出。跨连接原生续接的历史仅存在上游时，失败以可重试状态结束，禁止向替代账号发送缺少父历史的增量。后者修正了先前测试对不完整重放的错误预期。

MiniMax M4 的价格只加入现有硬编码 fallback 定价表，动态模型目录价和渠道覆盖仍保持优先；Requests 的 `max` 能力严格限定为 M4。GLM 推理归一化扩展到已由上游验证的三档模型名称，不改变 GLM-5.2 等较早型号的 `low` 映射行为。

公网工作台可以独立于 Docker 镜像保留旧构建。`deploy/zhijing/verify-workbench-dependencies.py` 在静态发布复制文件之前检查产物中的 DOMPurify 与 Vue I18n 版本，已修复依赖的全新构建须通过检查。该脚本及发布接入属于智境本地扩展。现网定制工作台含有单独的字体、品牌和会话脚本，发布时须使用对应定制源码构建并保留这些资源，检查脚本本身不会重建或发布现网资源。

## 2026-12-08 工作台交付与长上下文性能

定向回灌上游 `aa5d53fe8` 中的流式会话哈希及 JSON 规范化实现。`GenerateSessionHash` 保留请求头优先级，内容兜底直接计算当前 xxhash 和历史 SHA-256。独立保留优化前的参考实现，核对规范化输出及两种哈希，覆盖 malformed 输入回退、重复字段、深层嵌套、Unicode、Grok 与 WebSocket 信封。大请求体基准比较完整哈希路径，本轮未引入上游请求压缩和数据库迁移。这项性能实现来自 Sub2API，无需重复回灌。

已找到的定制工作台归档含编译产物，完整定制源码仍不齐全。本轮增加 `deploy/zhijing/build-workbench-security.mjs` 作为兼容交付流程，使用 `workbench-baseline.json` 的原文件摘要约束适用范围。它从当前锁定依赖构建安全运行库，按符号核对 DOMPurify 模块的隔离边界，复用原 Vue 导出，为现有入口可达的模块生成独立资源目录。原 CSS、字体和会话恢复脚本保留原始字节，应用模块仅按需要更新静态资源前缀。构建清单记录输入和输出摘要，未知基线及缺失依赖会使构建失败。该交付适配属于智境本地扩展，后续找齐定制源码时可恢复完整源码构建。

## 一、上游是谁

| 项 | 值 |
|---|---|
| 上游仓库 | <https://github.com/Wei-Shaw/sub2api>（公开） |
| 上游 Go module | `github.com/Wei-Shaw/sub2api` |
| 本地 Go module | `github.com/daniei-chen/zhijing-gateway` |
| 本仓库形态 | 独立仓库，**不是 GitHub fork**；`git remote -v` 只有 `origin`（git.capy.ai 镜像） |

证据：

- `DEV_GUIDE.md:9` —「上游仓库 Wei-Shaw/sub2api」。
- `AI_HANDOFF_PROTOCOL.md:277` —「官方上游是 Wei-Shaw/sub2api」。
- `AUDIT-20261114.md:118` —「基线：`Wei-Shaw/sub2api` 的 `v0.2.21` = commit `10ba8f9b4`」。
- 改名是机械的：把上游任一 `.go` 文件的 `github.com/Wei-Shaw/sub2api` 替换成 `github.com/daniei-chen/zhijing-gateway`，与本地同名文件逐字节相同。基线内的 1787 个文件属于这一类，见第三节。

## 二、上一轮申报的基线版本（历史记录）

**基线 = 上游 tag `v0.2.21` = commit `10ba8f9b4dc2e6023d4a9879ab77b21841babd10`（2026-11-11 09:37:34 +0800）。**

怎么定的，三步都能复核：

1. 仓库自己的审计已经申报过这个基线：`AUDIT-20261114.md:118`。
2. 内容比对独立复现：对基线文件集逐文件比 blob，`v0.2.20` 有 2548 个文件与本地不同，`v0.2.21` 2467，`v0.2.22` 2604，`v0.2.25` 2735，上游 `main` 2804。最小值落在 `v0.2.21`。
3. 变更方向核对：`v0.2.20→v0.2.21` 上游改了 200 个文件，本地在 81 个上等于新版、0 个等于旧版；`v0.2.21→v0.2.22` 上游改了 339 个，本地 142 个仍是旧版、只有 4 个是新版。→ 本地在 `v0.2.21` 之后没有整体前移。

**不确定度（读到这里别跳过）：这不是一份干净的 `v0.2.21` 快照。**

- 本地 root commit `e5247df` 的提交信息自报「follow upstream sub2api v0.2.20 (6b4b37db)」，之后 `bea53d9`、`30fa3da` 两次「回灌」把它推到了 `v0.2.21`。
- 406 个「非机械改名」差异文件里有 7 个的本地内容等于上游**另一个**版本，属导入漂移而非本地改动：`backend/Dockerfile`、`backend/ent/migrate/schema.go`、`backend/internal/service/admin_group_duplicate.go`、`backend/internal/service/api_key_auth_cache.go`、`frontend/src/views/admin/GroupsView.vue`、`frontend/src/views/admin/groupsOpenAIFast.ts`、`frontend/src/views/admin/__tests__/groupsOpenAIFast.spec.ts`。
- 因此准确表述是：**`v0.2.21` + 上述 7 个文件来自其他上游版本**。定不到更细的 commit，理由是本地历史与上游没有共同祖先——本地 280 个提交自成一条线，与上游做 `git merge-base` 为空，没有 ancestry 可用。
- 上游 `main` 在 2026-11-27 是 `4233cc3d`，自基线以来新增 175 个文件、改动 519 个。`AUDIT-20261114.md:119`「`v0.2.21` 之后只有 2 个提交」这句话已经过期。

## 三、目录边界表

统计口径：基线 `v0.2.21` 的 4649 个文件对本地 `main` 的 4841 个文件，逐文件比 blob。

- **完全一致**：blob 相同。
- **仅机械改名**：把上游内容做 module 路径替换后与本地逐字节相同——这种差异不算本地改动，同步时无冲突风险。
- **本地改过**：排除机械改名后仍不同的文件，共 406 个，其中 7 个是上节的导入漂移，其余 399 个是真实本地改动。
- **本地新增 / 本地删除**：上游基线没有、本地有 / 上游基线有、本地没有。

| 区域 | 上游文件 | 完全一致 | 仅机械改名 | 本地改过 | 本地新增 | 本地删除 | 归属 |
|---|---|---|---|---|---|---|---|
| `backend/` | 3527 | 1457 | 1784 | 286 | 161 | 0 | 上游拥有 |
| `frontend/` | 974 | 898 | 3 | 73 | 4 | 0 | 上游拥有 |
| `assets/` | 42 | 1 | 0 | 0 | 0 | 41 | 上游拥有 |
| `openspec/` | 24 | 24 | 0 | 0 | 0 | 0 | 上游拥有 |
| `skills/` | 4 | 1 | 0 | 3 | 0 | 0 | 上游拥有 |
| `tools/` | 1 | 0 | 0 | 1 | 0 | 0 | 上游拥有 |
| `.github/` | 12 | 3 | 0 | 9 | 1 | 0 | 上游拥有 |
| `deploy/`（除本地子目录） | 33 | 11 | 0 | 22 | 2 | 0 | 上游拥有 |
| `deploy/zhijing/`、`deploy/ops/`、`deploy/ZHIJING_ZERO_DOWNTIME.md`、`deploy/zhijing-gateway.service` | 0 | 0 | 0 | 0 | 23 | 0 | 本地扩展 |
| `docs/`（除本地文档） | 18 | 18 | 0 | 0 | 4 | 0 | 混合 |
| 根目录上游文件（`README*.md`、`Makefile`、`Dockerfile*`、`CLA.md`、`LICENSE`、`DEV_GUIDE.md`、`.gitignore`、`.dockerignore`、`.gitattributes`、`.goreleaser*.yaml`） | 14 | 2 | 0 | 12 | 0 | 0 | 上游拥有 |
| 根目录本地文档与脚本（`AUDIT-*.md`、`TECH-DEBT-*.md`、`SYSTEMIC-RISK-*.md`、`SILENT-FAILURES-*.md`、`TODO-SURVEY-*.md`、`FALSE-POSITIVE-CHECKLIST.md`、`AI_HANDOFF_PROTOCOL.md`、`HANDBOOK.md`、`.release-notes-v*.md`、`local-v002-baseline.json`、`snapshot_existing_source.py`） | 0 | 0 | 0 | 38 | 0 | 0 | 本地扩展 |

三个归属的含义：

- **上游拥有**——整片区域都是上游文件。改动 = 改上游文件，PR 必须写回灌判断；合并后该改动进「欠回灌」账。
- **本地扩展**——上游没有这些路径。改动不受回灌约束，但 PR 里要写明「本地独有」。
- **混合**——区域里两种文件并存，按文件判定：**文件在上游存在** → 按上游拥有处理；**不在** → 按本地扩展处理。

按文件判定的具体落点（脚本 `tools/upstream-diff.sh` 里是可执行副本，两者必须同步改）：

| 路径 | 归属 |
|---|---|
| `deploy/zhijing/**`、`deploy/ops/**`、`deploy/ZHIJING_ZERO_DOWNTIME.md`、`deploy/zhijing-gateway.service` | 本地扩展 |
| `deploy/tests/bind-host-default-test.sh`、`deploy/tests/ci-race-job-test.sh` | 本地扩展（`deploy/tests/` 其余文件是上游的） |
| `docs/README.md`、`docs/feature-gap-audit-2026-11.md`、`docs/cache-decision-2026-11.md`、`docs/releases/v0.0.8.zh-CN.md`、`docs/security/**`、`docs/UPSTREAM.md` | 本地扩展 |
| 根目录 `AUDIT-*`、`TECH-DEBT-*`、`SYSTEMIC-RISK-*`、`SILENT-FAILURES-*`、`TODO-SURVEY-*`、`FALSE-POSITIVE-CHECKLIST.md`、`AI_HANDOFF_PROTOCOL.md`、`HANDBOOK.md`、`.release-notes-v*`、`local-v002-baseline.json`、`snapshot_existing_source.py` | 本地扩展 |
| 其余一切（含 `.github/dependabot.yml` 这类上游没有但放在上游目录里的新文件——按「上游没有该文件」判为本地扩展） | 上游拥有 |

## 四、一条硬规则

**改上游拥有的文件，PR 描述必须回答三个问题，缺一不可：**

1. 上游是否也有这个问题？（给出上游文件路径与行号，不要猜）
2. 是否需要回灌？
3. 回灌的形态是什么？能否去掉智境专属的 IP、主机名、路径、产品名？

本地独有的改动同样要在 PR 里写明「本地独有」以及理由。这条规则的用途不是形式审查：不回灌的安全修复会在下次同步上游时被原样带回来，重复一遍排查。

## 五、回灌流程

### 比对环境

```sh
git clone https://github.com/Wei-Shaw/sub2api ~/.capy/work/upstream-sub2api
# 需要按某个基线比对时
git -C ~/.capy/work/upstream-sub2api checkout 10ba8f9b4
tools/upstream-diff.sh --upstream ~/.capy/work/upstream-sub2api --baseline v0.2.21
```

不要把上游代码提交进本仓库，也不要 `git fetch upstream --tags`：`AUDIT-20261114.md:125` 记过这个坑——上游 tag 会污染本地版本号空间，`git describe` 会选错。

### 补丁放哪

`deploy/zhijing/patches/`，命名 `NNNN-<kebab-slug>.patch`，序号递增、不复用。

先例：`0001-ci-race-job.patch` 曾放在这里，`c72e9e1` 提交进来，`0e20d7a`（#23）落地后删除。**补丁是临时的运输工具，不是档案**：改动进了上游或进了本地 CI，补丁文件就该消失，只在本节的「未回灌清单」里留一行记录。

### 补丁格式与提交信息

- 用 `git format-patch` 产出，一封补丁一个提交，上游可以 `git am` 直接吃。
- 提交信息沿用仓库习惯的前缀：`fix(deploy):`、`fix(config):`、`fix(security):`、`chore(ci):`。
- 正文写清三件事：问题是什么、改了什么、**升级影响**（默认值变化会打到现有部署时必须写）。

### 上游不接受时

1. 补丁**留在仓库**里，不要删——它是本地与上游分叉点的唯一记录。
2. 在下表登记一行，写清补丁号、上游 issue/PR 链接、拒绝理由。
3. 该改动从此按「长期本地补丁」对待：每次同步上游都要重放，**重放失败即同步失败**，不能悄悄跳过。
4. 如果上游接受了：删补丁、删登记行，改动随上游流入。

### 未回灌清单

| 补丁 | 上游 issue/PR | 状态 | 理由 / 重放要求 |
|---|---|---|---|
| （空） | | | 目前没有长期本地补丁；六条安全改动的回灌判定记在各自的 issue 上 |

上一轮对照 Sub2API `v0.2.26`。上游 [`289791ab`](https://github.com/Wei-Shaw/sub2api/commit/289791ab2b9022846a316facf990a5bf48228898) 的 Anthropic 原生流用量修复已回灌，普通转发和 API Key 透传均保留 `message_start` 中已收到的输出用量，后续累计值照常更新。本地缓存用量和计费规则继续生效。

上游 [`418bcedb`](https://github.com/Wei-Shaw/sub2api/commit/418bcedbbd1538b504c35011f627a628758e987b) 修复第三方首登表单与后端的验证码要求不一致。用户现在始终可取得并提交该流程强制要求的邮件验证码，普通注册页沿用全局设置。

智境已下线六位验证码 App。数据库升级会关闭既有绑定的启用状态，已有密码和第三方登录凭据继续可用，通行密钥账户按其登录策略处理。管理员敏感操作使用会话绑定的密码或通行密钥复核。上游 Sub2API `v0.2.26` 的 `backend/internal/server/routes/user.go` 仍注册 TOTP 接口，智境的下线策略属于本地功能。部署行为见 [迁移说明](../deploy/PASSKEY_MIGRATION.md)。

本轮回灌 Sub2API 的 [Antigravity 小数配额利用率](https://github.com/Wei-Shaw/sub2api/commit/2e8b1ad7f)、[Responses 工具调用不可重试后切换账号](https://github.com/Wei-Shaw/sub2api/commit/1d65de5ca)、[Chat 桥接补齐终止事件](https://github.com/Wei-Shaw/sub2api/commit/60793b1bd) 和 [空工具索引处理](https://github.com/Wei-Shaw/sub2api/commit/122cda989)。接入沿用智境现有页面和 API 调用。同步时保留智境的更新包校验、计费与已发布 SQL 的历史校验。

管理员工作台右上角的徽标自动显示 Sub2API 最新稳定版，发现比 `v0.2.21` 基线更新的发布时会提示。仅当 GitHub 的发布列表足以核实完整区间时才显示稳定发布数量。上一轮发布标签 `v0.2.26` 与上游版本号一致。本轮 `v0.2.27` 的同步范围记录在文档开头的当前同步状态中。以后整体更新基线时，同步更新 `backend/internal/service/update_upstream.go` 中的 `upstreamBaselineVersion`。在线检查与现有智境更新检查共用 GitHub API 连接及 `update.proxy_url`，有出网限制的部署需允许 `api.github.com`。

## 六、差异清单工具

```sh
tools/upstream-diff.sh --upstream ~/.capy/work/upstream-sub2api            # 差异最大的前 20 个文件
tools/upstream-diff.sh --upstream ~/.capy/work/upstream-sub2api --top 0    # 全部
tools/upstream-diff.sh --upstream ~/.capy/work/upstream-sub2api --class local --top 0
tools/upstream-diff.sh --upstream ~/.capy/work/upstream-sub2api --baseline v0.2.21 --missing
```

输出是 TAB 分隔的三列，按改动行数降序，`#` 开头的是注释行：

| 列 | 含义 |
|---|---|
| 改动行数 | `+` 行与 `-` 行之和，口径同 `git diff --numstat`；本地新增按 0 计，排在最后；二进制按 1 计 |
| 分类 | `mixed` / `local` / `missing` |
| 路径 | 相对仓库根 |

分类只有三种：

- `mixed`——上游文件，我们改过。**这是要写回灌判断的那一类。**
- `local`——上游没有这个文件（本地新增，或落在本地独有目录）。
- `missing`——上游有、本地没有，只在 `--missing` 时列出。多半是被删掉的上游能力，值得逐条问一句为什么。

三个实现细节值得知道：

- 比对前先把上游内容里的 module 路径换成我们的，所以机械改名不会进清单。
- 构建产物（`frontend/dist`、`frontend/coverage`、`build/`、`backend/build`、`plugins/`）跳过，但 `backend/internal/web/dist` 不跳——那是随仓库发布的嵌入式前端产物，是真正要比对的文件。
- 脚本自己锁 `LC_ALL=C`。`diff` 的输出是要被解析的，翻译过的「Files … differ」/「Only in …」会让解析器一条都认不出来，而脚本照样成功退出、报出 0 个差异——静默漏报比报错坏得多，所以不看调用方的 locale。

自测（构造两个假目录，不联网、不需要上游 checkout，覆盖归一化、三种分类、排序、`--top` / `--class` 过滤与参数校验）：

```sh
sh tools/upstream-diff-test.sh
```

这个自测没有接进 CI——本 PR 不碰 workflow。改 `tools/upstream-diff.sh` 的 `classify_area()` 时必须同时改本节的边界表并手动跑一遍自测。

## 七、已知漂移

这些不是「待办」，是当前状态的一部分，同步上游时必须先看一眼：

| 现象 | 证据 | 处理 |
|---|---|---|
| `assets/partners/**` 41 个上游文件被本地删除 | `8e44ece`「docs: remove the sponsor section from all three READMEs」 | 有意为之（去赞助商）。同步上游时不要恢复 |
| `.github/dependabot.yml` 是本地新增，上游没有 | 上游 `main` 的 `.github/` 只有 `SECURITY.md`、`audit-exceptions.yml`、`release-tools/`、`workflows/` | 本地扩展；上游若哪天加同名文件，先比内容再决定谁覆盖谁 |
| `docs/changes/2026-11-12-request-memory.md` 上游有、本地没有 | 基线之后新增，尚未同步 | 下次同步上游时一并带入 |
| 7 个文件的内容来自其他上游版本 | 见第二节 | 无实际影响；按「本地改过」计入统计 |
