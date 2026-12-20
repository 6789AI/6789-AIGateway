# 6789 API 对齐 New API 官方版本方案

**建议采用官方 rc.53 核心，保留 6789 的业务规则与配置，分批迁移渠道。** 首先让同一笔请求在新旧两版产生一致的账单、奖励和用户可见结果。通过对账后再切流。本文记录实施前的方案和验收条件。已完成的本地工作、验证范围和上线前待办见[本地对齐记录](upstream-alignment-results.md)。

## 一、版本与实测结果

| 项目 | 核对结果 | 对实施的影响 |
| --- | --- | --- |
| 现有版本 | `main` 的 `fd9bfa4` 加当前工作区，包含 H3 和旧适配器清理。`VERSION` 为 rc.6，`DOCKERVERSION` 为 rc.23 | 本站发布号与官方版本各自管理。冻结工作区前另记生产镜像摘要，三者不能互相代替 |
| 官方起点 | 首次导入 `315ca57` 与 [官方 rc.24](https://github.com/QuantumNous/new-api/releases/tag/v1.0.0-rc.24) 相差 12 个路径 | rc.24 仅用于三方比对，两个仓库没有可直接使用的共同提交 |
| 目标 | [v1.0.0-rc.53](https://github.com/QuantumNous/new-api/releases/tag/v1.0.0-rc.53)，固定提交 `0143253591179419b6a1a374ee8e350018dd6c66` | 使用固定候选版做集成。验收期间固定该版本，后续版本另行评估 |
| 隔离试合并 | 官方前进 589 个提交。本站改动 554 个路径，双方同时改动 258 个。196 个冲突含 195 个同路径冲突和 1 个目录迁移冲突，其中 Go 87 个、Web 84 个、其他 25 个 | 新分支从目标版重建，按业务逐批移植。能自动合并的代码也要做行为验证 |
| 现版基线 | 活动、邀请、导航、横幅、额度等专项验证通过 91 个 Go 顶层测试、101 个前端测试。另有 H3 官方插件离线回放 22 项通过 | 这些结果只证明原有行为和插件原型，目标版本仍需重新验收 |

**已复现配置丢失。** 用同一份模拟配置，在两版中只切换一个无关开关，然后调用各自的解析和保存函数。本站保留了顶部帮助链接、侧栏“消费记录”别名和帮助跳转。[官方配置解析器](https://github.com/QuantumNous/new-api/blob/v1.0.0-rc.53/web/src/features/system-settings/maintenance/config.ts#L138-L243) 会丢掉顶部 `links`，把 `moduleLabels.console` 和 `customLinks.console` 变成布尔值。新版管理页接入真实配置前必须先修复这个往返过程。

## 二、保留清单与验收标准

下面五项都作为正式切换的前置条件。沿用现有设置键、默认值、权限与数据含义。新增字段采用增量合并，保留未知字段、显式关闭、零值和数组顺序。

### 1. 活动定价和使用次数

- 保留 `billing_setting.` 下的 `billing_mode`、`billing_expr`、`price_schedules`、`task_duration_multiplier`、`video_resolution_prices` 和 `free_model_banner_enabled`。保留指定日期、每周时段、时区、重叠规则择优、限免、折扣和一口价。保留模型广场、定价后台和上游价格同步，验证删除价格后刷新、重启、同步均不会无故恢复。
- **网关负责算钱，插件提供用量。** [官方插件计价分支](https://github.com/QuantumNous/new-api/blob/v1.0.0-rc.53/relay/relay_task.go#L330-L389) 有独立的预扣路径。同步、流式、插件即时完成和异步任务都要接入同一活动判断。固定价格先取画质单价，再按现有规则选活动价，再应用分组、时长等倍率。表达式按各自单位算基础价再做适用折扣，聊天表达式与插件任务表达式分开。一个请求只应用一次优惠、画质和时长。旧定价模型默认沿用本站配置，显式迁移后才启用 `plugin_billing_expr`。
- 原样保留 `promotion_usages`、`promotion_reservations`、活动标识、请求号和任务计费快照。按提交时间固定规则。相同活动跨模型共享次数，并发活动仍受现有总限额约束。累计消费按 `QuotaPerUnit` 折算，低于 10 时有 20 次，达到 10 后按消费额乘 3 向下取整，上限 2000 次。次数用尽按现版恢复正常价。
- **验收**　剩余 1 次时并发两个模型，最多一个享优惠。失败、取消和零价失败按原规则归还次数，成功只核销一次。活动结束后才完成、重启后重试、重复回调均按原快照结算。示例中 1080p 每秒 0.11、8 秒、五折、分组倍率 1 时，应收 0.44，未享优惠为 0.88，按相同内部额度单位精确比对。

代码入口为 `setting/billing_setting/tiered_billing.go`、`relay/helper/price.go`、`model/promotion_usage.go`、`service/task_billing.go`、`pkg/billingexpr/expr.md` 和 [视频定价说明](video-resolution-pricing.md)。

### 2. 全局公告与活动横幅

- 分开保留 `global_banner.*` 和 `marketing_banner.*`。保留文案、图标、配色、按钮文字、按钮颜色、跳转、倒计时、特效及表情。后台补查两组 `button_text`、`button_color` 是否都经过保存校验。
- 保留 `GET /api/free_model_promotions` 的 `models`、`active_models`、`global_banner`、`free_model_banner`、`server_time`、`next_change_at`。展示列表与真实生效列表分开，按服务端时间刷新。只关闭横幅或单条规则的 `show_banner`，不能让优惠消失。
- **验收**　分别测试只开公告、只开活动、同时开启、全部关闭、到期切换。手机和桌面下不遮挡抽屉保存按钮，无横幅时不留空白，同一账户开关横幅前后实际扣费一致。

代码入口为 `setting/system_setting/marketing_banner.go`、`controller/free_model_promotion.go` 和 `web/src/features/global-banner/`。

### 3. 顶部与左侧自定义按钮

| 原有数据 | 保留内容 | 合并规则 |
| --- | --- | --- |
| `HeaderNavModules` | 内置按钮、`comfyCanvas`、`links[]` 的名称、链接、开关、顺序、颜色，以及定价和排行榜登录要求 | 自定义条目按稳定 key 匹配，禁止用默认列表覆盖 |
| `SidebarModulesAdmin` | 四组模块开关、`moduleLabels`、`customLinks`、故障查询、兑换码充值 | 保持原有分组结构，补入新版审计与账号安全入口，只补缺失字段 |
| `SidebarNavColors`、`users.setting.sidebar_modules` | 路由颜色、用户个人显隐 | 继续叠加站点开关和用户角色。重命名后颜色页、菜单和编辑器显示同一名称 |

- **验收**　从旧配置读入，只改一个开关，保存、重新登录、重启，逐字段比较。访客、普通用户、管理员、超级管理员分别验证菜单与直接访问。插件管理和请求处理页面的站内链接、同源绝对链接、后端 API 均需遵循官方角色限制。自定义名称不能改变路由权限。
- 核心改动集中在 `web/src/features/system-settings/maintenance/config.ts`、`web/src/lib/nav-modules.ts`、`web/src/lib/sidebar-modules.ts`、`setting/system_setting/sidebar_links.go`、`/api/status` 和 `/api/option/`。使用同一套读写逻辑，避免管理端与展示端分别推断结构。

### 4. 邀请奖励、返利与风控

- 保留 `QuotaForInviter`、`QuotaForInvitee`、各自的 `Enabled` 开关、`AffiliateRebateEnabled`、`AffiliateRebatePercentage`，以及用户的 `aff_code`、`inviter_id`、`aff_count`、`aff_quota`、`aff_history` 和 `affiliate_rewards`。已有邀请码、链接、上下级和待转入奖励不变。迁移不补发历史奖励。
- [官方注册代码](https://github.com/QuantumNous/new-api/blob/v1.0.0-rc.53/model/user.go) 已有邀请发放逻辑。普通注册与 OAuth 只保留一条发放路径。保留支付合规条件，关闭注册奖励仍记人数。按实际到账额仅给直接邀请人返利，按配置比例向下取整，符合返利条件时至少发放一个内部额度单位。真实充值、兑换、勾选返利的人工补单分别验证。管理员直接加余额、订阅购买不参与。
- **验收**　同一支付或兑换来源重复提交只产生一条 `(source_type, source_id)` 记录。转入后待转入奖励减少，累计收入保持不变。管理员仍能查邀请关系，Root 回算只改人数。逐用户核对余额、累计消费、人数、待转入和累计奖励，允许差异为零。

代码入口为 `model/affiliate_reward.go`、`model/user.go`、`model/topup.go`、`model/redemption.go` 和 [邀请规则与查询说明](affiliate-risk-control.md)。

### 5. 防止上游额度和渠道信息外露

- 继续区分本站用户余额、本站令牌额度和上游账户不足。上游额度错误对用户统一显示 **“当前模型故障，请联系6789管理员”**。本站余额不足仍显示真实提示。正常回复中提到“余额不足”不能被替换。
- 在网关识别错误来源，再在所有用户响应出口做过滤。保留内部重试、渠道切换、退款及审计依据。普通用户日志可见既有渠道编号，隐藏真实名称、账户余额、供应商私有错误码、上游请求号、内部地址和凭据。管理员按现有权限排障，任何角色均不回显密钥。
- **验收**　直接检查原始 JSON、响应头、SSE 错误事件、WebSocket、插件原生响应、异步查单、退款记录、用户及令牌历史日志。用模拟上游返回唯一标记，要求用户侧零命中。专查 `other.channel_name`、`admin_info`、`stream_status` 和插件渲染后的数据。成功结果中按协议交付的公开资源链接继续可用。

代码入口为 `common/upstream_quota.go`、`controller/relay.go`、`relay/helper/common.go`、`relay/relay_task.go`、`model/log.go`。保留现有额度错误测试并扩展到插件路径。

## 三、适配器如何统一

采用[官方插件 API v1](https://github.com/QuantumNous/new-api/blob/v1.0.0-rc.53/pluginkit/v1.md) 管理新增异步协议；官方仍使用 Go 的同步适配器跟随[官方实现](https://github.com/QuantumNous/new-api/blob/v1.0.0-rc.53/relay/relay_adaptor.go)。插件负责请求转换、响应解析和用量采集。网关负责授权、价格、幂等、防重发、任务存储、重试策略、结算、退款和对外错误处理。

| 批次 | 迁移对象 | 必须保留的兼容行为 |
| --- | --- | --- |
| 1 | 独立类型 61 测试渠道，绑定 `fluxport_video` | H3 的 `/v1/videos`、202、参考图与音频顺序、画质时长、暂停与保存中状态、原凭据轮询、退避、断点下载。超时结果不明不得再次 POST。官方 MiniMax/Hailuo 单独保留 |
| 2 | 官方 Ali 插件及本站 New API 异步图片 | 官方 `openai_image` 对客户端同步。保留 `async=true`、`Prefer: respond-async`、202、原任务号、查询接口及下载鉴权。Ali、New API 继续独立选择 |
| 3 | FluxPort Midjourney 和 Tripo3D 分插件 | 保留父任务与操作计费、四图顺序和原图下载。3D 上传免费、生成和网格操作独立计价，保留幂等键和查单。超出插件能力的上传入口保留在网关 |
| 4 | Gemini / Vertex、OpenAI 图片及其他官方渠道 | 对比原生请求与 OpenAI 转换。保留 Nano 系列硬蒙版、透明输出、拆层、SVG、放大，以及 Seedream 比例映射。支持字段不丢失，不支持的组合明确报错 |

已停用并清理的渠道排除在迁移范围外。保留既有任务平台标识，按任务创建时的渠道、凭据引用、协议和计费快照查单。先验证旧任务下载所需元数据，不能仅靠同名插件接管旧单。每个任务同一时间只有一个轮询和结算处理器。旧任务清空且历史预览验证通过后，再移除过渡代码。同步维护[渠道端点矩阵](channel-endpoint-support.md)。

## 四、实施顺序与交付物

| 阶段 | 实施内容 | 放行条件 |
| --- | --- | --- |
| 0 · 冻结基线 | 保存当前未提交工作并标记恢复点，另记录生产镜像 digest、数据库种类、版本和配置。测试数据脱敏，真实凭据不进仓库 | 旧版在隔离环境可恢复，五项业务有可重复的输入、时间和预期输出 |
| 1 · 官方核心 | 以 rc.53 创建 `codex/align-rc53`，保留本站主线历史。先接官方依赖、数据库、认证、插件运行库，关闭外部支付、邮件、真实上游及生产任务轮询 | 空库、旧库副本、二次启动通过。配置和角色验证完成前禁止用原版后台保存本站配置 |
| 2 · 业务规则 | 先移植活动、邀请、错误保护和任务账务，再接配置 API、横幅、导航及后台页面。按功能独立提交 | 新旧版本对同一组模拟输入的账本、权限和配置逐项一致 |
| 3 · 渠道迁移 | 按上表逐批接入，优先复用官方插件。每批单独可关闭，并跑端到端测试 | 每条迁移路径覆盖创建、查询、下载、超时、退款、重复请求及跨版本旧单 |
| 4 · 完整回归 | 核对下方其他功能、构建流程、数据和回滚。保留本站源码历史与官方真实提交关系，集成分支用正常合并保留上游祖先 | 复核全部差异，验证官方目标提交是交付分支祖先，避免下次升级重新解决相同冲突 |
| 5 · 上线 | 单独候选镜像，测试账号先行，再按白名单、少量用户、全量分批启用。仅一个版本接收每笔真实支付回调或处理每个任务 | 每批完成对账与告警检查，至少跨过一轮活动起止及一轮异步任务终态后再扩大 |

**其他定制也纳入验收**　 保留隐藏分组与多选授权、兑换码同批次每人一次、供应商管理及自定义图标、模型价格可见性、故障查询、视频预览、个人设置、网关限流、人机验证、SMTP 与宝塔邮件。逐项记录复用官方、移植或明确停用的决定。未确认的业务差异不得以默认值覆盖。

**版本管理**　 在官方基线上完成移植后，从已冻结的本站分支创建集成分支，将移植分支按双方历史合并，核对最终文件树与已验收移植分支一致。保留两个父提交，禁止强推覆盖主线。保留本站构建和发布工作流，按需引入官方测试，排除本地实验脚本及已停用的桌面端发布任务。下一次从已记录的官方标签开始比较，优先检查业务规则接入点和插件接口变更。

## 五、数据库与发布前检查

1. 先在生产同构副本核对用户、令牌、模型、价格、分组、渠道、配置、充值、兑换、邀请、活动、任务、提交预留和日志。分别备份主库、独立日志库（如有）与运行配置，验证可恢复。检查 `options.key` 重名并人工确定有效值，再运行[官方主键迁移](https://github.com/QuantumNous/new-api/blob/v1.0.0-rc.53/model/option_primary_key_migration.go)。
2. [官方启动检查](https://github.com/QuantumNous/new-api/blob/v1.0.0-rc.53/model/main.go#L280-L324) 在自动迁移前验证 MySQL、PostgreSQL 的 `users.quota`、`used_quota`、`aff_quota`、`aff_history`。若仍是 32 位，先在副本独立扩为 BIGINT，核对索引、余额和旧版读写。SQLite 跳过该检查。生产库实际列类型尚未读取。[官方钱包上限与单次扣费上限不同](https://github.com/QuantumNous/new-api/blob/v1.0.0-rc.53/common/quota_math.go#L10-L25)。先沿用本站已验证的额度范围，测试大额充值、返利和回滚后再开放更大的钱包额度。
3. 保留原有业务表及索引。测试旧版 `tasks.private_data` 经新版读写后仍能恢复原凭据、活动、价格、退款及下载信息。核对 `task_submissions` 唯一约束。检查[旧个人访问令牌过渡期](https://github.com/QuantumNous/new-api/blob/v1.0.0-rc.53/model/user_access_token.go#L302-L318) 影响的脚本，区别于客户的模型 API 令牌。
4. 开发验证以 SQLite 为主，涉及迁移的改动补测 MySQL 和 PostgreSQL。主模块执行 `go test ./...`，`relaykit`、`pluginkit`、`tokenkit` 分别执行 `GOWORK=off go build ./...` 和 `GOWORK=off go test ./...`。前端执行受影响的 Bun 测试、类型检查、lint、生产构建及各角色浏览器验证。
5. 保留本站 GitHub Actions 与 GHCR 镜像地址，按[官方构建文件](https://github.com/QuantumNous/new-api/blob/v1.0.0-rc.53/Dockerfile) 补全 Go 工具链与三个本地模块。候选镜像用独立标签并固定摘要，避免提前更新 `DOCKERVERSION` 触发主线发布。发布记录同时包含本站版本、官方提交和镜像摘要。

## 六、停发条件与回滚

- 任一笔重复扣款、漏退款、重复返利、活动次数异常、按钮丢失、权限越界或上游额度外露，立即停止扩大流量。预演使用模拟请求或脱敏回放，禁止向真实上游重复发单。
- **单个渠道异常**　关闭该插件的新任务入口，其他渠道继续服务。已受理的任务仍交给原处理器，先查单再处理不确定请求。
- **整站异常**　冻结新写入和后台作业，记录最后成功订单、任务与回调。数据库向后兼容时切回已验证的旧镜像和配置。存在新旧不兼容写入时，先恢复到隔离库并核对切换后的增量订单、返利、额度与任务，再确定恢复点。禁止直接用切换前备份覆盖已经收到真实订单的数据库。
- **后续跟进官方**　按固定标签发起独立升级分支，复用五项业务验收和插件回放。每次记录官方更新范围、本站差异、数据变更与回滚验证。生产发布与版本对齐分开执行。
