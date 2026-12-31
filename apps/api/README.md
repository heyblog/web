# HeyBlog API

API 用 Go 实现，负责身份认证、权限、博客目录、友链图谱和任务管理。[Web](../web/README.md) 和 [Worker](../worker/README.md) 通过 HTTP 访问 API，由 API 统一读写 PostgreSQL、Apache AGE 与 Redis。

## 本地开发

按[贡献指南](../../CONTRIBUTING.md#开发环境)配置开发环境，启动 PostgreSQL、Redis 和 Mailpit。只调试 API 时，在仓库根目录执行：

```bash
docker compose -f infra/docker/docker-compose.env.yaml up -d --wait
mise run //apps/api:dev
```

API 在启动时执行 Goose 迁移，随后建立业务连接。打开 [Swagger UI](http://127.0.0.1:10206/swagger/) 查看接口。需要调试博客列表或图谱时，可在迁移完成后导入[演示数据](./testdata/demo/README.md)。

### 配置来源

| 来源 | 用途 |
| --- | --- |
| [config/default.yaml](./config/default.yaml) | 端口、连接池、超时等默认值 |
| `config/conf.yaml` | 可选覆盖项，填写 `mode`，参考[开发示例](./config/conf.development.example.yaml) |
| [开发环境模板](../../.env.development.example) | 数据库、Redis、邮件连接和服务令牌 |

API 优先查找可执行文件旁的 `config/default.yaml`，找不到时使用工作目录下的配置目录。省略 `conf.yaml` 时使用开发模式。

### 监听入口与部署

Go 进程同时监听四个端口，共用业务服务和连接池。开发和生产使用相同的端口。

| 端口 | 注册方式 | 业务 |
| --- | --- | --- |
| `10006` | `RegisterAuth` | 授权中心登录、注册、验证、找回密码、第三方授权、会话与单点登录 |
| `10106` | `RegisterWeb` | 主站数据、账户资料、安全设置、绑定管理和后台 |
| `10201` | `RegisterExternal` | 对外 API 和站长验签用的 `/.well-known/heyblog-proof-jwks.json` |
| `10206` | `RegisterInternal` | check 工作台、Edge 协议和 `/.well-known/heyblog-edge-jwks.json` |
| `10206` 直连 | `RegisterPrivate` | Worker 和健康检查，仅限内网 |

生产环境中，[Compose](../../infra/docker/docker-compose.production.yaml) 只将两个机器接口端口映射到宿主机回环地址。[Nginx](../../infra/nginx/heyblog.conf) 在 `api.heyblog.net:443` 将巡检、Edge 和 Edge JWKS 转发到 `10206`，其余请求默认转发到 `10201`。新增同一业务下的接口时，在 Go 中选择注册方式并声明鉴权、限流、超时，更新路由测试即可。新增内网专用操作使用 `RegisterPrivate`，禁止把 Worker 或健康检查代理到外网。

### 登录与升级

主站和授权中心分别使用 `API_WEB_TOKEN` 和 `API_AUTH_WEB_TOKEN`，两者必须不同。两站通过 `10006` 查询、刷新和注销各自的会话。浏览器只访问对应的 Web 站点。两站 Cookie 仅对当前主机有效，跨站登录通过一次性授权码完成。授权码有效期为 60 秒，绑定来源会话、目标站点、state 和 S256 校验值。任一端注销都会使关联会话失效。升级前的主站会话仍可使用。

上线前备份数据库，配置授权中心的 DNS、证书和 `auth.web_base_url`，并将 GitHub 和 BlogsClub 回调分别更新为 `https://auth.heyblog.net/auth/github/callback` 和 `https://auth.heyblog.net/auth/blogsclub/callback`。清理旧配置中的 `server.port`、`server.public_port` 和 `auth.cookie_domain`。同步更新 API、Web、Worker 和代理配置。先执行 `nginx -t`，再重载代理并验证登录、两个 JWKS 地址和内网健康检查。

迁移 48 移除旧的机器导入授权。仅持有该权限的客户端会停用，其他客户端保留原有的其余权限。管理后台仍可导入和恢复数据库，恢复旧备份时也会清理旧授权。若要回退到旧导入服务，需恢复升级前的数据库备份。

## 目录结构

```text
apps/api/
├── main.go                 # 进程入口
├── config/                 # 配置与示例
├── internal/
│   ├── bootstrap/          # 组装服务、注册路由
│   ├── features/           # 按业务组织的功能
│   ├── domain/             # 领域规则
│   ├── infrastructure/     # 数据库与外部资源
│   ├── platform/           # 配置、HTTP 中间件
│   └── integration/        # 集成测试
├── scripts/                # 开发脚本
└── testdata/               # 测试与演示数据
```

## 接口与权限

Gin 负责路由和中间件，Huma 根据接口定义生成 OpenAPI 文档。开发模式提供以下入口：

| 路径 | 用途 |
| --- | --- |
| [`/swagger/`](http://127.0.0.1:10206/swagger/) | 浏览接口及其参数 |
| [`/openapi.json`](http://127.0.0.1:10206/openapi.json) · [`/openapi.yaml`](http://127.0.0.1:10206/openapi.yaml) | 获取机器可读的接口定义 |
| `GET /health/live` | 进程可响应时返回 `204` |
| `GET /health/ready` | 依赖就绪时返回 `204`，未就绪返回 `503` |

两个健康检查都需要下面的请求头。若返回 `401`，先确认已用本地配置值替换占位符。

```http
Authorization: Bearer <API_HEALTHCHECK_TOKEN>
```

Web 使用 `API_WEB_TOKEN`，Worker 使用 `API_TASK_WORKER_TOKEN`。需要用户身份的操作还会校验会话和权限。

新增接口时，在 [features](./internal/features/) 中实现业务逻辑和请求校验，检查 [bootstrap](./internal/bootstrap/) 中的路由注册。修改 SQL 后按[数据库开发流程](../../CONTRIBUTING.md#数据库开发)重新生成代码，变更任务消息时同步更新[任务协议](../../packages/go/taskprotocol/README.md)和 Worker。

### 请求签名与升级

`API_REQUEST_SIGNING_MASTER_KEY` 仅供 API 加密私钥，使用 32 字节随机数据的标准 Base64 编码。生产环境必须显式配置并安全备份。启动时若已有请求签名私钥或平台私钥无法解密，API 会暂停签发和密钥生成，管理页会提示恢复原主密钥。新环境可用 `openssl rand -base64 32` 生成。

开发模式在数据库迁移后优先使用显式配置，再读取 `apps/api/.dev/signing-master.key`。两者都不存在且没有待解密私钥时，API 自动生成主密钥，写入 Git 忽略的文件，权限为 `0600`。后续启动会复用它。备份数据库时请另行保管主密钥。若后台提示恢复，先检查显式配置是否遮盖了原文件，再恢复原密钥及文件权限并重启 API。重新生成主密钥无法解密已有私钥。

首次初始化时，API 自动生成两平台共用的请求签名密钥并发布公钥，默认每 90 天轮换。系统管理员可以手动预发布、启用或撤销。CF、EO 服务密钥各自独立，需[分别生成和配对](../edge/README.md#本地配对)。

升级已有的动态 JWKS 部署时，先发布支持 6 把公钥的两个 Edge 执行器，再升级数据库和 API，最后更新 Web 和 Worker。核对 [Nginx 配置](../../infra/nginx/heyblog.conf)，确保所有 API 实例共享同一 Redis。管理页使用 `API_PUBLIC_ORIGIN` 构造公开地址并执行在线检查。默认值为 `https://api.heyblog.net`，自建环境应改为自己的 HTTPS 源，不含路径、凭据、查询参数或片段。

| 公开接口 | 用途 |
| --- | --- |
| `GET /.well-known/heyblog-proof-jwks.json` | [站点验签](../../packages/go/edgerequest/proof/README.md)，轮换后保留旧公钥 5 分钟，撤销后源站立即移除 |
| `GET /.well-known/heyblog-edge-jwks.json` | [Edge 执行器](../edge/README.md#连接配置)获取当前、待配对和过渡公钥 |
| `POST /api/edge/challenge` | 为平台和执行器地址签发一次性配对挑战 |
| `POST /api/edge/consume` | 复核服务令牌并原子核销令牌 ID 和配对挑战，成功返回 204 |
| `POST /api/edge/advance` | 使用核销返回的一次性凭证为下一跳换签，并为后台任务记录中间跳 |

本机巡检工具首次启动 `go run . serve` 后，在「设置 → API 连接」中填写地址和密钥。工作台和命令行共用用户配置目录下的 `heyblog/check/config.json`（权限 0600）。`SITE_CHECK_DIR` 可指定其他目录。环境变量 `SITE_CHECK_API_ORIGIN` 和 `SITE_CHECK_API_KEY` 优先于本机连接，切换服务时必须提供相应密钥。

巡检使用本机默认值，不读取任务中心的请求配置。可单独调整下一批参数，或暂停后调整本批后续请求。每次检测结果关联当时的配置版本。`authorize` 接受可选的 `headers` 对象，跳转时沿用经过校验的请求头。请勿在自定义请求头中填写凭据。两路跳转一致或仅一路成功跳转且另一路访问失败时，工具自动获取合并预览。确认「按规则批量回写」后才提交符合条件的记录。安全拦截、循环、超限和落点不一致仍需人工处理。

站点维护工具通过 `GET /api/internal/v1/site-checks/sites?scope=blog` 分页读取已确认博客。`scope=all` 或省略范围时返回全部可维护站点，排除待删除、已移除和已重定向站点。`authorize` 签发首跳许可。站点检测最多跟随 10 次跳转。原址为 HTTPS 时可申请同地址 HTTP 回退。原址为 HTTP 时，可将首跳许可中的 `attempt` 作为 `parent`，并设置 `httpsUpgrade=true`，对该节点最近获准访问的 HTTP 地址试探一次 HTTPS。按规则回写允许 HTTP 站点保留 HTTP，协议降级和资料冲突需人工处理。检测明细留在本地，`preview` 获取合并预览，`apply` 校验版本后写入已确认的变更。

#### 巡检权限与站点编辑

以下路径均相对于 `/api/internal/v1/site-checks`，仅接受 INTERNAL 客户端的密钥。

| 操作 | 所需权限 |
| --- | --- |
| 读取站点列表、`GET sites/{id}` 详情、`GET options` 选项、回执和检测信息，以及 `POST preview` | `site_check.read` |
| `POST apply` 提交跳转、失效标记、博客分类校准或资源校准 | `site_check.write` |
| `POST apply` 手动编辑站点资料 | 同时拥有 `site_check.write` 和 `site_check.edit` |

预览和提交共用 `action`。原有 `redirect`、`invalid` 保持原请求格式。`calibrate_classification` 携带原批次的 `key`，用于校正历史跳转后的博客状态。`calibrate_resources` 携带原决定 `original`，用于修复历史跳转后仍指向旧地址的订阅和资源。两种校准提交时均需附上预览返回的 `revision`。

手动编辑使用 `edit`，提交站点 `id`、详情中的 `version` 和 `friendVersion`，以及仅包含改动字段的 `patch`。可修改同域网址、名称、简介、博客状态、AI 标记、分类、标签、技术组件、订阅、资源和出站友链。跨域迁移单独走 `redirect`。分类、标签和组件从现有目录选择。数组按整组替换，保留已有订阅的 ID，省略字段表示保留，清空集合用空数组。移除出站友链会将其停用。博客转为其他状态会归档友链。

核对预览差异和影响后，使用同一请求加上 `mode=manual`、原因 `reason`、预览版本 `revision` 和新的 UUID `key` 确认提交。收到 409 时重新读取详情并预览。网络中断时先按原 key 查询 `GET history`，重试时使用原请求。

升级时暂停维护工具回写，按顺序应用数据库迁移至 `00047`，同步更新 API、Worker、Web、两个 Edge、网关和 check。四个旧校准地址已移除，保留本机历史批次和服务端回执。现有密钥不会自动获得编辑权限。仅为需要手动编辑的客户端在管理页勾选编辑权限。回退迁移前先撤销该权限。

两个 JWKS 地址均可匿名读取，支持 ETag 和 5 分钟公开缓存。首次部署时，将完整 Edge JWKS 地址填入两个执行器的 `EDGE_JWKS_URL`。Web 通过 `GET /api/web/public/request-signing/config` 获取站点 Proof 公钥和验证参数。站长只需复制公开验签页的 Proof JWKS 地址。

系统管理员先检查两个公开地址及核销接口，再分别验证 CF、EO 连接。新密钥验证成功 5 秒后才可手动启用，验证在 5 分钟后过期。管理接口返回 UTC 时间 `activation_not_before`，提前启用会收到 409（`edge_activation_pending`）。执行小批次检测和正常轮换后，再恢复批量任务。公开地址检查分别限制在 3 秒内。连接验证会触发实际命中的 Edge 实例刷新，管理页保留该实例上次成功结果和最近检查状态。

同一平台、同一地址轮换时，旧公钥保留 65 秒。紧急撤销使用 `POST /api/web/management/tasks/edge/{platform}/revoke`，提交当前 `revision`。撤销立即禁止后续核销，已开始的请求仍可完成。迁移 `00039` 延续 Edge 部署数据隔离，恢复后需重新配对。

核销日志 `edge_consume` 按窗口汇总请求量、成功率、重放、限流、依赖错误和 P50、P95、P99。数据库连接等待、查询与 Redis 核销累计时间以微秒计。Redis 或核销接口不可用时，执行器拒绝请求。

在仓库根目录安装工作区依赖并启动 Docker 后，可单独运行以下隔离测试。测试使用本地 API、PostgreSQL、Redis、Worker 进程和 Hono 模拟执行器，目标响应和 DNS 均在本机生成。包括单平台和双平台各一万个站点、五分钟以上批次、轮换、依赖故障与中断恢复。实际云平台的网络、出口和运行时限制仍需部署后核验。

```bash
mise exec -- go test -timeout=90m -count=1 -v -tags=integration,scale ./apps/api/internal/integration -run '^TestEdgeScale'
```

从任务协议 v4 之前的版本升级时，请先备份数据库，并同步升级 API 和 Worker。首次执行迁移 `00036` 时，API 会清空原有任务、请求记录、Worker 状态和签名记录，重建默认请求配置和计划。站点、监测样本、订阅内容和认证申请会保留。升级后请检查[请求签名和任务计划](../worker/README.md#请求签名)，按需启用常规定时任务。

### 站点管理与审核

- 具有 `site.manage` 权限的管理员可直接编辑、下架或恢复站点。写入时提交当前修订号和操作原因。若站点已有待审申请，应先完成审核；若站点已认证，应由站长提交变更，或由审核员核实并撤销认证。标注台也遵守这两项限制。
- 具有 `site_annotation.manage` 权限的管理员和系统管理员可在博客的友链标注中直接收录新博客。二次确认后立即公开收录，审核来源为 `FRIEND_ANNOTATION`。新增友链需另行保存。仅记录外部友链时不创建站点，目标收录后自动关联。待删除的博客可保留或移除已有友链，禁止新增或恢复。
- 认证成功会自动关闭尚未审核的访客申请并记录原因。站长可在个人区申请下架。下架会撤销认证，恢复不会重新授权。原站长可申请恢复；访客可在新增收录时选择重新收录，审核通过后复用原站点。
- 单站回滚会新增一条变更记录，须具备原操作权限，且站点及关联数据仍与操作结果一致。全局标签治理可以跨站执行，预览会统计受影响的已认证站点和待审站点，写入时按批次记录。
- 迁移 `00030` 引入站点变更记录。当前导出使用文件格式 2、数据结构 16，包含全部系统管理员及其认证资料。请加密保管备份。仍支持导入文件格式 1、数据结构 3 至 16 的备份。迁移和恢复备份时，系统会将网址失效站点的资料、入链和出链归档，并移除现有友链。恢复为博客后，标注员可参考快照逐条恢复友链。恢复旧备份不会补造历史操作。
- 覆盖前请先备份目标库，核对预览中的数据量和冲突，选择由当前登录管理员接替的源管理员，再输入“确认覆盖”。目标库的系统管理员、登录资料和有效会话会保留，迁移历史和异地备份验证状态也会保留。重新导入的账号需重新登录。同一 UUID 以目标账号为准。其他业务数据将被替换，失败或提交前取消会回滚。
- 恢复会保留历史监测样本。站点健康状态和访问范围从新一代样本重新计算。附件只恢复元数据，请核对对象存储配置并另行恢复文件。
- 恢复后需重新配对 CF 和 EO。任务保持停用，签名暂停，原签名密钥已撤销。数据结构早于 16 的任务和签名记录会丢弃。在线 Worker 会自动重新注册，目标环境中人工暂停的 Worker 继续暂停。
- 只有最近一次成功恢复的操作人可选择“初始化任务系统”。单独确认后，系统清除任务历史、Worker 注册和签名记录，重建三份停用的请求配置和三个停用的任务计划。请求超时后可刷新页面查看结果。失败可重试，同一恢复任务只会成功初始化一次。

## 测试与构建

从仓库根目录按需运行：

```bash
mise run //apps/api:test
mise run //apps/api:test:integration
mise run //apps/api:verify
```

`:test` 运行常规测试。`:test:integration` 通过 Docker 启动隔离的数据库、Redis 和 Mailpit。`:verify` 检查 sqlc、格式和 lint，运行竞态测试并构建，持久化改动需另跑集成测试。

只需构建时，运行 `mise run //apps/api:build`，产物为 `apps/api/dist/heyblog-api`。
