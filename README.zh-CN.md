# cpa-key-quota

给 [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI) 用的「按客户端 Key 限额」插件。

它**不签发** Key，也不替代 Plus 鉴权。绑定的是已经在 Plus `api-keys` 里的 Key。**美元金额按 CPA-Manager-Plus 的价目表记账**（本插件自己没有价表）。绑定且启用的策略超过日/周 USD 或 RPM 时返回 HTTP 429。未绑定或已停用的策略零动作（Plus 照常放行）。

| | |
|---|---|
| **插件 ID** | `cpa-key-quota` |
| **许可证** | MIT |
| **English** | [README.md](./README.md) |

## 环境

- 能 `dlopen` c-shared `.so` 的 CLIProxyAPI v7 宿主。用 glibc 镜像，例如 `eceasy/cli-proxy-api`。Alpine / `CGO_ENABLED=0` 的宿主加载不了本插件。
- Linux `amd64` 或 `arm64`，且与 CPA 宿主架构一致（`CGO_ENABLED=1`）。
- **USD 限额依赖 CPA-Manager-Plus**。插件读取 Plus `GET /v0/management/model-prices`，按该表记账。没有 Plus 时 RPM 仍然有效。
- Codex 账号绑定还要求宿主支持 `scheduler.pick`、`scheduler_across_priorities`；目录读取使用可选的 `host.auth.list` 回调。不能仅凭 ABI version 1 判断这些能力存在。

**不要**声明 `frontend_auth_provider`。超限必须 `Terminate` 429，不能靠 `Authenticated: false`。

## 部署

插件是 CPA `dlopen` 的 `.so`。常见布局：CPA 与 CPA-Manager-Plus 在同一 Docker 网络，`.so` bind-mount 进 CPA 的 `plugins/`。

### 1. 构建 `.so`

在与 CPA 同架构的 Linux 上：

```bash
make build-linux-amd64   # 或：make build-linux-arm64
```

产物：`dist/cpa-key-quota_linux_<arch>.so`。

本机是 macOS（或架构与 CPA 不同）时用 Docker 交叉编译。CPA 是 x86_64 就必须编 `linux/amd64`，即使笔记本是 ARM：

```bash
docker build --platform linux/amd64 -f e2e/Dockerfile.plugin -t cpa-key-quota-so:amd64 .
cid=$(docker create --platform linux/amd64 cpa-key-quota-so:amd64)
mkdir -p dist
docker cp "$cid":/cpa-key-quota.so dist/cpa-key-quota_linux_amd64.so
docker rm "$cid"
file dist/cpa-key-quota_linux_amd64.so   # 必须是：ELF 64-bit LSB shared object, x86-64
```

ARM 的 CPA 用 `--platform linux/arm64` 和 `cpa-key-quota_linux_arm64.so`。不要把 ARM 的 `.so` 拷到 amd64 宿主（反之亦然），CPA 会加载失败。

### 2. 安装文件

拷到 CPA 会加载的目录（`config.yaml` 里的 `plugins`，常见挂载为 `/CLIProxyAPI/plugins`）：

```text
plugins/linux/amd64/cpa-key-quota.so
```

ARM 宿主用 `plugins/linux/arm64/cpa-key-quota.so`。

### 3. 指向 CPA-Manager-Plus

把 [配置](#配置) 里的片段写入 CPA 的 `config.yaml`。`plus_base_url` 必须是 **CPA 容器里能访问到的 Plus 地址**（Docker DNS，不要填公网域名），例如 `http://cpa-manager-plus:18317`。`plus_management_key` 是 **Plus 的 admin key**（`CPA_MANAGER_ADMIN_KEY`），用来读价表，以及 **同步** 时读 Plus `api-keys` 和可选的 `api-key-aliases`。它不是 CPA 的 `remote-management.secret-key`。

这两项配好、且 Plus 里已有模型价格之后，USD 限额才会生效。见 [价目表](#价目表)。

### 4. 重启 CPA

`plugins/` 经常是只读挂载。只覆盖 `.so` 不够，必须重启 CPA 进程才会 `dlopen` 新文件：

```bash
docker restart cli-proxy-api
```

只更新插件时，不必重启 Plus 或反向代理。

### 5. 验收

用 CPA 的 management key：

```http
GET /v0/management/plugins
GET /v0/management/plugins/cpa-key-quota/status
```

期望 `cpa-key-quota` 为 `registered: true`、`effective_enabled: true`；Plus 返回价表后 `prices_available: true`。CPA 日志应有 `plugin loaded plugin_id=cpa-key-quota path=plugins/linux/<arch>/cpa-key-quota.so`。

管理界面嵌在 `/v0/resource/plugins/cpa-key-quota/index.html`（Plus 面板菜单 **Key Quota**）。

以后发新版本：重新构建、覆盖同一路径的 `.so`、只重启 CPA。

## 价目表

**USD 记账依赖 CPA-Manager-Plus。** 本插件不自带、也不提供编辑价表的界面。改价去 Plus，插件只读。

| | |
|---|---|
| **依赖服务** | CPA-Manager-Plus（compose 里常见 `seakee/cpa-manager-plus`） |
| **接口** | `GET {plus_base_url}/v0/management/model-prices`，Bearer `plus_management_key` |
| **回退** | 该路径 HTTP 404 时再试 `GET …/v0/management/billing/model-prices`（Home / 旧版 Plus） |
| **没有 Plus** | `plus_base_url` 为空，或还没有任何价表：USD 门关闭。RPM 仍有效。 |

价表缓存 30 秒。之后拉取失败会保留上一次成功的表，避免 USD 限额被打掉。没有按模型家族写死费率（例如不会特判 GPT-5/6）：Plus 列表里出现的名字就会按该表记账。

## 配置

完整示例见 [`config.example.yaml`](config.example.yaml)。最少片段：

```yaml
plugins:
  enabled: true
  dir: "plugins"
  configs:
    cpa-key-quota:
      enabled: true
      priority: 10
      state_file: "cpa-key-quota-state.json"
      plus_base_url: "http://cpa-manager-plus:18317"
      plus_management_key: "your-plus-admin-key"
```

没有其他 scheduler 插件时，`priority: 10` 已足够；仅提供 provider 的插件不会竞争该能力。CPA **只调用一个** scheduler：插件 priority 最高者，同值按插件 ID 排序。以后加其他 scheduler 时须确保本插件最高。返回 `Handled:false` 会交还原生调度，不会继续试低 priority 插件。**Home 派发会绕过插件 scheduler**；使用绑定时应关闭 Home。提高 priority 或看到过 pick 调用，都不能证明 Home 状态或宿主能力已被确认。

| 字段 | 作用 |
|---|---|
| `enabled` | 不卸载插件的情况下暂停限额 |
| `state_file` | 绑定策略和用量的 JSON（不存在会创建，权限 600） |
| `plus_base_url` | CPA-Manager-Plus 地址（建议 Docker 内网）。见 [价目表](#价目表) |
| `plus_management_key` | Plus admin 的 Bearer，用于价表以及 **同步**（`GET /v0/management/api-keys` 和可选的 `GET /v0/management/api-key-aliases`） |
| `keys` | 可选种子。状态文件一旦存在，以文件为准 |

用量在内存里累计，大约每 15 秒原子写入状态文件（临时文件 + rename）。

## 绑定与同步

**绑定**（界面 **新增**，或 API）：把已有 Plus Key 的**明文提交一次**。插件只存 `sha256:`、截断 preview、CPA `caller_scope`。明文不落盘，列表/status JSON 也不返回明文。

```http
POST /v0/management/plugins/cpa-key-quota/keys
Authorization: Bearer <CPA remote-management secret-key>
Content-Type: application/json

{"id":"k-team","name":"team","key":"sk-...","daily_limit_usd":0.5,"weekly_limit_usd":0,"rpm":0}
```

限额填 `0` 表示不限。同一路径 PATCH 可改限额、改名、启用/停用，或再贴明文换绑（立刻哈希）。

**从 Plus 同步**（**同步**）：`POST /v0/management/plugins/cpa-key-quota/keys/sync` 使用同一 admin Bearer 拉取 Plus `GET /v0/management/api-keys` 和可选的 `GET /v0/management/api-key-aliases`，按明文 Key 的 SHA-256 小写十六进制值匹配别名，不带 `sha256:` 前缀。新 Key 优先使用 Plus 别名；没有别名时，有名称的条目沿用名称，字符串条目使用脱敏 preview。新 Key 默认启用且不限额。已在 Plus `api-keys` 中删除的本地 Key 会在同步时自动移除（同时清理对应的 RPM/用量状态），拉取期间并发手动新增或换绑的 Key 不会被误删。

已有 Key 仅在名称仍等于其脱敏 `key_preview` 且 Plus 有别名时改名；自定义名称、限额、启用状态和 Codex 绑定保持不变。删除 Plus 别名不会重置已有名称。身份仍由 key hash/caller_scope 识别，修改使用稳定策略 `id`，不以显示名称为键。

响应包含 `added/skipped/renamed/removed/total` 和可选的 `added_ids/renamed_ids/removed_ids`。`skipped` 仍计入全部已有 Key，包含本次 `renamed` 的子集。旧版 Plus 不支持别名端点、网络失败或别名响应无效时，同步仍成功，以无别名方式同步；通过脱敏 `warnings` 和 UI 提示说明降级，不暴露上游 URL、响应正文或明文 Key。若 `api-keys` 响应为空或缺少有效列表字段，同步会报错中止而不会误删现有策略。

停用（`enabled: false`）对**新请求**同时暂停限额和 Codex 绑定，Plus 侧 Key 仍可用。**移除插件策略**（原“解绑”）删除该 Key 在插件中的限额/Codex 策略，不删除 Plus API key；**清除 Codex 绑定**则只清分配，保留插件策略和限额。已放行的在途请求保留其签名分配。从 Plus `api-keys` 删掉才会 401。

**查看与重置**：`GET /v0/management/plugins/cpa-key-quota/keys/usage?id=<id>` 返回单个 Key 的 24h/7d 金额、请求数、窗口开始/重置时间，以及卡片里展示的按模型明细。`POST /v0/management/plugins/cpa-key-quota/keys/reset-windows` 传 `{"ids":["k-a","k-b"]}`，把这几个 Key 的滚动 24h/7d 用量和 RPM 分钟桶清零；限额数值、名称、启用状态都不变，Plus 侧用量也不动。未知 id 会出现在 `failed` 里。

## 绑定上游 Codex 账号

编辑 Key 时可以多选账号、按 ID/邮箱/标签/状态搜索、手填 AuthID、设置可选分组，以及显式允许回退；卡片会显示绑定摘要。名称只用于显示：无名称时使用脱敏 Key 预览，改名不丢分配。AuthID 应填宿主凭证记录的 `id`，不是 `auth_index`、邮箱、OAuth account ID，更不是下游明文 Key。

现有 `/keys` GET/POST/PATCH 支持以下逐 Key 字段，state 中存于 `keys[]`：

| 字段 | 行为 |
|---|---|
| `codex_auth_ids` | AuthID 白名单，去两端空白、去重、大小写精确匹配；空数组表示不加 ID 条件 |
| `codex_group` | 可选 `plan_type`，缺失时兼容 `tier`；trim/小写，与 ID 条件取 AND |
| `codex_fallback` | 默认 `false`：无匹配返回 503，错误码 `codex_binding_unavailable`；显式 `true` 仅在无绑定匹配时放宽到其他可用 Codex，不跨 provider |

IDs 与 group 都空表示不限制，返回 `Handled:false` 保留 CPA 原生调度/会话亲和。绑定不能越过宿主候选集；冷却、停用、模型不支持、重试已排除的账号均不能强行选中。清空绑定时须明确 PATCH 空数组、空分组、`false`；未提供的字段不修改：

```http
PATCH /v0/management/plugins/cpa-key-quota/keys
Authorization: Bearer <CPA remote-management secret-key>
Content-Type: application/json

{"id":"k-team","codex_auth_ids":["codex-auth-record-id"],"codex_group":"","codex_fallback":false}
```

**会话粘性**：只绑定一个账号时直接选它。多账号时，同一可见会话保持在仍被允许且出现在本次候选中的账号上，即使更高 priority 的允许账号恢复也不抢回。粘性账号消失时才在允许集合内换绑。新会话和无会话请求按最高允许 priority 层、稳定 AuthID 顺序轮询。插件声明 `scheduler_across_priorities=true`，避免低优先级白名单账号被无关的高优先级账号遮住。

会话键优先取宿主 `Options.Metadata.canonical_session_id`（已综合 header/body），其次按宿主顺序提取会话头，再退到 `execution_session_id`、`lcp_affinity_session_id`、`derived_session_id`。支持 Claude/Codex session/agent/thread，以及通用 session/affinity/slot/conversation/client-request 头。scheduler ABI 没有正文，正文会话依赖宿主增强，不重新解码 interceptor Body，也不复刻完整 LCP/父子会话缓存。粘性仅保存 SHA-256 会话身份，按 key 指纹、签名分配、provider/model 隔离；上限 4096 条、1 小时滑动 TTL、惰性过期/FIFO 容量淘汰。新分配使用独立粘性，在途旧请求不能覆盖新分配的映射。轮询池另限 4096 个。

**分配变更语义**：每次 admission 读取最新已发布的内存策略，不长期缓存策略，也不在额度检查后第二次查表。仅额度放行后写 `X-Cpa-Key-Quota-Binding`：版本化、HMAC-SHA256 签名的自包含快照，包含不可逆 key 身份、允许的 AuthID、group/fallback 和 restricted 标志，不含下游明文或显示名。PATCH/reconfigure 不换进程签名密钥；每次 pick（含凭证重试）只读快照，不读实时策略。新请求立即用新分配，在途请求沿旧分配跑完。客户端同名头会被清除/覆盖；缺头交还原生，验签失败返回 `codex_binding_invalid`/403；`request.intercept_after` 在执行前清掉内部头。进程/插件重新加载会换密钥，不保证跨重载继续在途请求。

**调度错误响应**：ABI 错误的 message 携带完整 OpenAI 风格 JSON，确保 CPA 保留 `codex_binding_unavailable` / `server_error`（503）及 `codex_binding_invalid` / `permission_error`（403），不被通用错误码替换。非流式及流式首帧前错误保留 HTTP 状态；SSE 已提交后，错误事件保留错误详情，但无法更改已发送的 HTTP 状态。

**凭证目录**：`GET /v0/management/plugins/cpa-key-quota/codex-auths` 返回 `available/source/accounts/diagnostics`。来源为 `host.auth.list`，并补充上限 1024 条的最近候选缓存。账号只返回 `id/label/name/email/status/disabled/unavailable/priority/source`，不返回路径、token 或完整凭证。宿主列表失败时明确 `available:false`；最近观察不是完整目录。宿主目录加载成功后，已删除的 OAuth 文件账号会从目录与缓存中自动清理，活跃的外部 `codex:apikey:*` 仍可正常选择，并在后续同模型调度不再出现时自动清理；UI 仍保留并高亮已选的失效旧绑定（批量移除模式下也可直接勾选清理），不自动清空造成解限。无目录也可手填 AuthID，换行/逗号/分号分隔，保留 ID 内部空格。

**诊断**：目录 API 仅返回已观测的 `scheduler_pick_count` 和可选的 UTC `last_scheduler_pick_at`；管理 UI 用浏览器本地时区显示时间，支持手动刷新。不再展示无法探测的宿主状态，也不重复打印启动警告；调用次数不等于绑定有效性证明。现有额度/RPM/免费模型逻辑和 `usage.handle` 计费不变；插件卸载/熔断、宿主绕过仍可能回落原生调度。

旧 version-1 state 缺新字段即不限制，保持 version 1 加法兼容。降级前备份 state：旧版保存时可能丢弃新字段。

### 原子批量配置 Codex 绑定

选择 Key 后点击**绑定 Codex**。弹窗先从服务端取得每个稳定 Key ID 的账号/分组/回落改前改后预览，点击**确认应用**才提交；修改表单会使旧预览失效。不提供按账号的反向视图。

`POST /v0/management/plugins/cpa-key-quota/keys/codex-binding/batch` 使用 CPA 管理鉴权：

```json
{"ids":["k-a","k-b"],"accounts_mode":"add","codex_auth_ids":["codex-b.json"],"dry_run":true}
```

预览响应（不改内存或磁盘）：

```json
{"dry_run":true,"updated":0,"changes":[{"id":"k-a","before":{"codex_auth_ids":["codex-a.json"],"codex_group":"","codex_fallback":false},"after":{"codex_auth_ids":["codex-a.json","codex-b.json"],"codex_group":"","codex_fallback":false}},{"id":"k-b","before":{"codex_auth_ids":[],"codex_group":"","codex_fallback":false},"after":{"codex_auth_ids":["codex-b.json"],"codex_group":"","codex_fallback":false}}]}
```

提交时沿用同一操作，改为 `dry_run:false`，并把每行预览的旧值组成 `expected:[{"id":...,"before":...}]`。成功响应保留相同 `changes` 结构，`updated` 为所选数量。直接调用 API 可省略 `expected`；UI 始终携带它。

| 请求字段 | 语义 |
|---|---|
| `ids` | 非空、精确的策略 ID；重复、空 ID 或未知策略导致整批失败 |
| `accounts_mode` | 默认 `keep`；或 `set` 覆盖、`add` 并集追加、`remove` 差集移除 |
| `codex_auth_ids` | set/add/remove 必填；set `[]` 只清账号；add/remove 须有非空白 ID；规范化与单个 PATCH 一致 |
| `codex_group` | 省略保留各自分组；`""` 清分组；否则 trim/小写 |
| `codex_fallback` | 省略保留各自开关；显式 `true`/`false` 设置 |
| `clear:true` | 清账号、分组和回落；不可与其他绑定操作字段同时提供 |
| `dry_run:true` | 整批校验及预览，不写状态 |
| `expected` | 可选，须覆盖全部所选 ID 的旧绑定；预览过期返回 409 |

请求无效/未知字段返回 400，未知策略 404，旧绑定不匹配 409，保存失败 500；任一失败均不改变绑定和原状态文件。成功时先一次原子保存暂存状态，再整体发布绑定，不改名称、hash、启用状态、额度/RPM 限额或用量。新请求立即使用新分配，在途请求与凭证重试继续沿用签名快照。

纯非 Codex 路由在验签前返回 `Handled:false`，已绑定的 Key 也交还宿主原生选号；包含 Codex 的混合路由保持已有严格 Codex 绑定语义。OAuth 模型别名和 payload 规则仍由宿主原生处理。


## 滚动窗口

日/周 USD 都是**滚动窗口**，不是自然日/自然周：

- 日：该 Key 本窗口第一笔计费起 24 小时，到期整窗清零
- 周：第一笔计费起 7×24 小时，到期整窗清零

卡片上显示下次重置时间。尚未计费显示「首次计费后起算」。列表按最后一次请求排序，最近用过的在最前。

## 客户端错误

HTTP **429**，OpenAI 形状的 `error`：

| 门控 | `error.type` / `error.code` | 说明 |
|---|---|---|
| 日或周 USD | `insufficient_quota` | message 里区分 daily / weekly |
| RPM | `rate_limit_exceeded` | `Retry-After: 60` |

未绑定、已停用的 Key 不会被本插件 429。

## 免费模型

不计费的模型不受日/周 USD 限额限制：免费请求不会消耗预算，所以到达上限也不应拦它。

满足以下任一条件即视为免费：价表里有该模型且匹配到的规则**所有费率都为 `0`**（输入、输出、缓存读、缓存写、每次请求）；或者价表里**完全没有该模型**（未收录的模型本就不计费）。注意：输入免费但输出收费的规则**不算**免费。

RPM 仍然生效：它限制请求速率，不是花费。空价表不会让所有模型变免费 —— 没有任何规则时运维尚未表达意图，门控保持原行为。

计价使用与计费完全相同的匹配器（`MatchPlusPrice`），所以门控与实际账单永远不会对「这次请求是否花钱」产生分歧。

## 请求路径

```
客户端 Key
  → Plus api-keys 鉴权
  → request.intercept_before
       ├ 未绑定 / 策略停用 → 零动作
       └ 已绑定且启用
            ├ 超 RPM / 日 / 周 USD → Terminate 429
            └ 否则放行；usage.handle 按 Plus 价表记账
```

## 隐私

- **每把 Key 落盘：** 密钥的 `sha256:`、截断 preview、`caller_scope`、限额、用量。没有明文。
- **管理界面会话：** CPA management key 只放在内存（刷新页面需重新登录）。若在官方面板 iframe 里且勾了「记住密码」，可能复用面板已有的 `localStorage`；本插件自己不会写入该 key。
- **Plus 同步/价表：** `plus_management_key` 能列出明文 `api-keys`，按宿主密钥保管。插件在内存里哈希，不把这些字符串写入状态文件。`plus_base_url` 建议用 HTTPS 或 Docker 内网（compose 里常见 `http://` 回环）。公网明文 URL 会把 admin key 和全部 api-keys 打到网上。
- **状态文件：** CPA 进程能写到的路径（由运营配置），权限 600，不要提交 git。
- **管理 API：** `/v0/management/plugins/cpa-key-quota/*` 的鉴权在 **CPA 宿主**，插件自己不再验一次。没有 secret-key 不要把这些路径暴露出去。
- **界面嵌入：** 资源页带 `Content-Security-Policy: frame-ancestors 'self'`；只有父页面同源时才会复用面板「记住密码」的 key。
- **价表失败：** Plus 拉取失败时保留上一次成功的价表，避免 USD 限额被打掉。还没有任何价表时 USD 门关闭，RPM 仍有效。

已知且接受的边界：Plus 自己的 `GET /v0/management/api-keys` 会返回明文。本插件改不了这个接口。

## 测试

```bash
make test-all                  # Go 测试 + 前端测试（npm ci && npm test）
go test -race ./...            # CI 里的 Go 测试
cd web && npm run typecheck    # tsc --noEmit
```

Docker：`make e2e-docker`（Home 价表）、`make e2e-plus`（CPA-Manager-Plus）。说明见 [e2e/README.md](e2e/README.md)。
