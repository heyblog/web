# HeyBlog Edge

[Worker](../worker/README.md) 和本地站点维护工具通过 Cloudflare Workers 或 EdgeOne Makers 访问博客。调用方从 API 获取首跳许可，每条线路只提交一次请求。Edge 验签、核销、解析目标域名并访问站点。遇到允许的重定向时，Edge 向 API 换取下一跳签名，最后返回整条路径。

## 本地开发

按[贡献指南](../../CONTRIBUTING.md#开发环境)安装工具和依赖，然后在仓库根目录运行以下命令。本地测试和构建无需平台凭据。

```bash
mise run //apps/edge:test
mise run //apps/edge:build
```

### 本地配对

安装 OpenSSL 后运行 `mise run //:app:dev:full`。已有开发依赖时也可以先运行 `mise run //apps/edge:dev`，等三个 HTTPS 地址出现后，再在另一终端运行 `mise run //:app:dev`。本地 HTTPS 网关将站点签名公钥请求转发到 `127.0.0.1:10201`，将 Edge 公钥和授权请求转发到 `127.0.0.1:10206`。开发脚本将本次联调的 `API_PUBLIC_ORIGIN` 指向本地网关。三个 HTTPS 端口可在开发配置中通过 `EDGE_DEV_API_PORT`、`EDGE_DEV_CF_PORT`、`EDGE_DEV_EO_PORT` 调整。

1. 系统管理员打开 [Edge 节点](http://127.0.0.1:10101/tasks/edge)，检查签名状态，分别生成平台服务密钥。已有连接时，先确认是否需要更换，首次联调可使用独立开发数据库。
2. 为 CF 填写 `https://127.0.0.1:10401/v1/execute`，为 EO 填写 `https://127.0.0.1:10406/v1/execute`。每个平台都要点击「验证连接并刷新 JWKS」，等待 5 秒，再启用新密钥。
3. 检查 [Worker 就绪状态](http://127.0.0.1:10301/health/ready)是否返回 204。在任务工作区确认两个平台已配对并有双路 Worker，然后在[试请求](http://127.0.0.1:10101/tasks/probes)中选择演示站点。

网关只转发 `https://127.0.0.1:8443/.well-known/heyblog-edge-jwks.json`、`https://127.0.0.1:8443/.well-known/heyblog-proof-jwks.json` 和三个 POST 接口 `/api/edge/challenge`、`/api/edge/consume`、`/api/edge/advance`。两个执行器独立缓存公钥，照常校验 JWT 并通过 Redis 核销。证书仅供本次开发进程使用，有效期 7 天，私钥只保存在内存中。浏览器可能提示证书不受信任，请用管理页检查 JWKS。无需修改系统信任设置。遇到证书过期或连接失败时，核对端口并重启整组应用。

### 演示站点与公网模式

按[演示数据说明](../../CONTRIBUTING.md#演示数据)导入站点。模拟模式只响应 `blog-01.heyblog.test` 到 `blog-36.heyblog.test`。其余目标显示跳过原因，不参与失败采样或计划自动暂停计数。

| 站点编号或路径            | 模拟结果                                                                                         |
| ------------------------- | ------------------------------------------------------------------------------------------------ |
| 01、09、11、21            | 首页分别为双路成功、仅 EO 成功、仅 CF 成功、双路失败                                             |
| 06、07                    | 首页重定向、超时                                                                                 |
| 12、13、14、15            | 首页依次返回 403、404、429、500                                                                  |
| `/feed.xml`、`/feed.json` | 奇数站点返回 RSS，偶数站点返回 Atom，JSON 路径返回 JSON Feed。再次携带匹配的缓存验证头时返回 304 |

测试 HTTP 认领时，在站点认领页申请 FILE 或 META，将本次签发的验证值单独写入 `apps/edge/.dev/<完整域名>.txt`，例如 `blog-02.heyblog.test.txt`，然后提交验证。执行器用该值生成验证文件和首页 Meta 标签。删除文件可测试验证失败。过期后需重新申请并更新文件。不要提交或分享验证值，测试结束后删除文件。

停止应用后，用 `mise run //:app:dev:full:live` 启动公网模式。分开启动时先运行 `mise run //apps/edge:dev:live`，再启动三个核心应用。**所有已启用计划都可能访问公网**，请先核对任务范围。两个本地执行器共用本机出口，无法验证真实地域可达性。演示站点继续使用模拟响应。恢复模拟模式只需停止整组应用并用原模拟命令启动，地址不变时无需重新配对。

## 云端部署

### 首次部署前

1. 按 [API 部署说明](../api/README.md)配置签名主密钥、公开 HTTPS 源和共享 Redis。核对 [Nginx 配置](../../infra/nginx/heyblog.conf)是否将站点签名公钥转发到 `127.0.0.1:10201`，将 Edge 请求转发到 `127.0.0.1:10206`。验证两套 JWKS 的 GET 请求和下文的挑战、核销及换签接口，保留 API 返回的 ETag。
2. 将仓库根目录的 [`.env.edge.example`](../../.env.edge.example) 复制为 `.env.edge`，仅允许部署用户读写。也可以从部署环境注入同名变量，已设置的进程变量优先。填写共用的 `EDGE_JWKS_URL` 和本次部署的平台配置。不要把 API 签名主密钥或 Worker 令牌填入此文件。
3. 将 `EDGE_JWKS_URL` 中的 `api.example.com` 换成 API 的公开 HTTPS 域名。保留完整路径 `/.well-known/heyblog-edge-jwks.json`，去掉凭据、查询参数和片段。站点验签使用另一套 Proof JWKS。

| 平台           | 部署配置                                                                                                                                                                               |
| -------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Cloudflare     | 填写账户 ID、可写入目标 Worker 脚本的 API 令牌和 Worker 名称。使用独立的 Worker，同名部署会更新已有脚本。                                                                              |
| EdgeOne Makers | 在腾讯云中国站开通 Makers，填写可创建项目、管理项目变量和发布制品的 `MAKERS_API_TOKEN` 与项目名称 `MAKERS_PROJECT_NAME`。首次新建留空 `MAKERS_PROJECT_ID`，更新已有项目时填入项目 ID。 |

Makers 使用中国大陆加速的直接上传项目。由原来的独立边缘函数迁移时，在部署环境中用上述 Makers 配置替换腾讯云密钥、站点 ID 和函数 ID。旧函数 ID 不能作为项目 ID。部署凭据只供本机脚本使用。

在仓库根目录运行离线验证，再对准备部署的平台执行检查。检查命令会构建产物、核对实际上传文件与源码的构建结果，并匿名获取 Edge JWKS。检查不调用云平台管理接口，无法确认令牌权限、资源归属和域名路由。首次配对前，`{"keys":[]}` 是有效响应。

检查和正式发布共用同一套预检。读取公钥集每次最多等待 10 秒。遇到网络异常、超时或 HTTP 408、500、502、503、504 时，首次重试前等待 1 秒，第二次重试前等待 2 秒，总共最多请求 3 次。重定向和无效公钥会立即中止预检。此重试机制仅用于读取公钥集，不会重复提交发布请求。

```bash
mise run //apps/edge:verify
mise run //apps/edge:deploy:check:cf
mise run //apps/edge:deploy:check:eo
```

### 发布与域名绑定

以下命令会更改云端资源。确认账户和资源 ID 后，按平台执行，部署期间保持任务计划关闭。两个命令都会重新验证并执行同一套部署前检查。

- 在 **Cloudflare** 部署时，运行 `mise run //apps/edge:deploy:cf` 上传模块 Worker 和加密变量 `EDGE_JWKS_URL`。在目标 Worker 的域名与路由设置中添加自定义域名，如 `cf.example.com`，等待 DNS 和 HTTPS 证书生效。保留 [公开网络限制](./cloudflare.json)，不要添加内网绑定。
- 在 **EdgeOne Makers** 部署时，运行 `mise run //apps/edge:deploy:eo`。首次部署按名称新建项目，在 Production 中设置 `EDGE_JWKS_URL`，上传 [Edge Functions](https://pages.edgeone.ai/zh/document/edge-functions) 路由及不含配置的静态首页，等待发布成功。保存命令输出的 `MAKERS_PROJECT_ID` 到部署环境，脚本不会改写本地文件。创建后上传失败也要用这个 ID 重试。同名时先核对项目归属，脚本不会按名称接管已有项目。
- 后续发布使用相同命令。脚本核对 ID、名称、加速区域和上传类型，仅更新 Production 的 `EDGE_JWKS_URL`。若该变量与其他环境共用，先在控制台拆分作用域。更新变量后若发布失败，请核对当前版本和变量。
- 在 Makers 控制台为 Production 绑定已备案的[自定义域名](https://pages.edgeone.ai/zh/document/domain-overview)，按提示完成所有权验证、DNS 和 HTTPS 配置。后台使用正式域名，避免预览链接过期。文件路由覆盖 `/v1/` 下的接口，无需设置独立边缘函数触发规则。

两个域名均需保留 POST 方法、路径、正文和 Authorization 头。关闭这些路径的缓存、重定向和交互式挑战。发布命令不会修改 DNS、证书、后台连接或计划。

### 发布后检查

将下列示例换成正式执行器地址。平台发布成功后，先检查公网路由和执行器到 API 的连接。

```bash
mise run //apps/edge:deploy:smoke -- CF https://cf.example.com/v1/execute
mise run //apps/edge:deploy:smoke -- EO https://eo.example.com/v1/execute
```

浏览器访问执行地址使用 GET，预期返回 404。检查命令还要求未授权的 POST `/v1/execute` 和 `/v1/pair/verify` 返回 401，POST `/v1/pair/challenge` 返回 200、正确平台及有效格式的临时挑战。命令不会请求博客或核销令牌。

两个平台的检查命令都会在挑战请求中附带 `X-HeyBlog-Smoke: 1`。获取挑战成功后，执行节点会执行四项自检。普通后台配对不触发自检。命令用 `CF` 或 `EO` 标明平台，只打印检查状态和公钥数量，不打印挑战值、令牌或公钥内容。

| 输出                      | 判断与处理                                                                                                                                                                                                    |
| ------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `P-256 public key import` | 用配对时的方式导入固定测试公钥。导入失败时，下一项显示 `skipped`，仍会检查线上 JWKS。                                                                                                                         |
| `ES256 fixed vector`      | 正确签名应通过，改动消息后应被拒绝。`invalid_signature` 表示正确签名未通过，`verify_failed` 表示无法完成验签，`invalid_accepted` 表示改动消息后仍通过。遇到任一情况先暂停配对，检查部署版本与运行时验签行为。 |
| `live JWKS`               | 从当前执行器绑定的地址重新获取并导入公钥，独立于授权缓存。`unavailable` 时检查 API 连接和响应格式。`empty` 时先在后台生成配对密钥，再重新检查。                                                               |

第四项使用执行节点的解析器查询固定域名 `example.com` 的 A 和 AAAA 记录，要求两项查询完成且至少有一个可用的公网地址。失败阶段包括请求（`request`）、HTTP 响应（`http`）、流读取（`read`）、报文格式（`format`）和结果不一致（`answer`）。

四项均为 `ok` 才通过自检。若提示缺少诊断结果，确认正式域名已指向新版本，且代理保留了自检请求头。自检使用公开测试向量，不参与授权。仍需在后台验证实际配对令牌、对应公钥和核销流程。

Cloudflare 和 EdgeOne 的部署前检查、自检、配对和执行共用 `@noble/curves` 校验 P-256 公钥。两端都按 ES256 验证 API 签发的 64 字节签名，验签失败后直接拒绝请求。站点本地 Proof 验签继续使用 Web Crypto。

### 后台配对

系统管理员打开 Web 后台的「Edge 节点」（`/tasks/edge`），对两个平台分别执行以下操作。

1. 选择「生成密钥」，填写对应的完整执行器地址，如 `https://cf.example.com/v1/execute` 或 `https://eo.example.com/v1/execute`。
2. 选择「验证连接并刷新 JWKS」，核对平台和最近刷新结果。成功后等待 5 秒，在验证有效期内选择「启用新密钥」。若验证已过期，重新验证即可。
3. 在任务工作区确认 Worker 在线、双路执行可用且签名正常。先用受控站点按[平台验收步骤](#平台差异与验收)试运行，再决定是否启用计划。

Worker 在每次授权时从 API 获取地址和短期令牌。更换部署版本时，如执行器地址、API 源和配对密钥保持不变，无需重新配对。先更新两个执行器，再升级 API 和 Worker。用原地址重新验证连接并检查最近的 JWKS 刷新结果。仅轮换密钥无需重新部署。

### 故障排查

| 现象                   | 检查与恢复                                                                                                                                      |
| ---------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------- |
| 部署前检查失败         | 核对提示中的变量名和目标平台。若产物过期，重新构建。确认部署机能在 3 秒内直接 GET Edge JWKS，收到 HTTP 200 和有效的公钥集，且没有跳转到登录页。 |
| 云端拒绝更新或结果未知 | 在平台控制台核对授权范围、资源 ID 和当前版本。Makers 等待超时后，先检查 Production 部署记录，确认是否仍在发布。                                 |
| 配对超时或被拒绝       | 检查域名证书、三条触发路径、系统时钟，以及执行器到 API 的 JWKS、挑战和核销请求。核对运行时变量与后台展示的 Edge JWKS 地址，确认代理保留 ETag。  |
| 连接已启用但任务受阻   | 在任务工作区查看 Worker 注册、签名状态和平台退避时间。核销服务异常时检查共享 Redis，避免重发旧令牌。                                            |

按同一次后台验证的时间查看 API 访问日志。正常顺序为挑战 `/api/edge/challenge` 返回 200，Edge JWKS 返回 200 或 304，核销 `/api/edge/consume` 返回 204，最后后台验证返回 200。若 JWKS 返回 200 后未见核销请求，优先检查执行器读取公钥和验签的结果。排查时请区分执行器自检和后台配对，两者都会请求挑战和 JWKS。

执行器的 `edge_auth_failure` 日志用 `operation` 标识配置、挑战、公钥、配对验签或核销步骤。根据 `reason` 排查故障。

| 原因                             | 检查项                                                                     |
| -------------------------------- | -------------------------------------------------------------------------- |
| `invalid_url`                    | 核对运行时绑定的 Edge JWKS 地址。                                          |
| `redirect`                       | 检查 API 网关跳转规则。认证请求拒绝跳转。                                  |
| `network`、`timeout`             | 检查执行器到 API 的网络连接和耗时。                                        |
| `http_error`、`invalid_response` | 核对 API 状态码、响应格式和公钥集结构。                                    |
| `invalid_key`                    | 检查 P-256 的 `x`、`y` 是否各为 32 字节，采用无填充的 Base64URL 编码。     |
| `key_import_failed`              | 检查公钥点是否在 P-256 曲线上。核对执行器绑定的 Edge JWKS 地址。           |
| `unknown_kid`                    | 检查 Edge JWKS 是否已发布当前配对密钥，并核对网关缓存。                    |
| `verify_failed`                  | 验签未能完成。检查部署版本，可运行 `deploy:smoke` 单独验证固定消息的签名。 |
| `invalid_signature`              | 验签返回不匹配。核对配对密钥与发布的公钥，检查代理是否改写了授权头。       |
| `expired`                        | 验签结束时配对令牌已过期。核对 API 和执行器的时钟以及请求耗时。            |

### 密钥与令牌

每个执行器实例独立缓存两个平台的生效、待配对和过渡公钥（共最多 6 把），仅读取 `EC/P-256/ES256`、`use=sig` 且带 UUID `kid` 的密钥。首次验证时获取 JWKS，之后每 5 分钟或遇到未知 `kid` 时使用 ETag 重新验证。刷新失败时，已缓存公钥最多可用至上次刷新成功后的第 6 分钟。并发请求共享一次刷新。普通请求遇到连续未知密钥或拉取失败时，等待 1 秒再刷新。配对可以立即强制刷新。空密钥集会清除缓存。

执行请求使用 `typ=edge+jwt` 的短时 ES256 JWT。JWT 的 `aud` 是执行器完整 HTTPS 地址加 `/v1/execute`，`platform` 必须匹配当前平台，`purpose` 为 `execute`，有效期不超过 60 秒。`binding` 是 `method`、原始 URL 和 `X-HeyBlog-Proof` 值以换行连接后计算 SHA-256 的 Base64URL 值。执行器在解析正文前先验证 JWT，再验证绑定值。

配对流程使用 `POST /v1/pair/challenge` 获取 32 字节随机 Base64URL challenge。API 使用 `purpose=pair` 的短时 JWT 回传 challenge 后调用 `POST /v1/pair/verify`。配对时必须实时刷新 Edge JWKS，失败时拒绝配对。成功响应包含平台、challenge、公钥 `kid` 和 `jwks`，其中 `refreshed_at` 为本次刷新时间，`etag` 为版本标识，`cache` 区分获取新内容（`refreshed`）和收到 304（`revalidated`）。配对接口不访问目标站点。

首次配对或轮换新密钥时，验证成功后须等待 5 秒，再由系统管理员确认启用。这段时间覆盖已发出的公钥请求和未知密钥的刷新间隔，无法保证网络故障时所有实例都能获取新公钥。同一地址正常轮换时，API 在确认启用前继续使用原密钥签发，启用后改用新密钥。原公钥保留 65 秒，仅供切换前已签发且仍有效的执行令牌核销。过渡期间无法再次普通轮换。停用或确认更换地址会清除过渡授权。紧急撤销清空平台密钥，之后即使缓存仍有旧公钥，API 也会拒绝核销。已经核销并开始的执行无法追回。

配对总预算为浏览器 20 秒、Web 代理 15 秒、API 12 秒。Edge 获取公钥、申请挑战和核销各限 3 秒，API 核销限 2 秒。任务执行时，验签和核销计入本次请求预算。授权耗尽预算时跳过目标请求。实例按分钟汇总 `jwks_cache` 日志，分别统计命中、刷新、304 和失败次数。

### 跨节点防重放

部署前先在 API 网关放行三个 POST 接口。执行器仅向 `EDGE_JWKS_URL` 所在的 HTTPS 源提交鉴权请求，拒绝鉴权接口的重定向。配对挑战由 `/api/edge/challenge` 根据平台和执行器地址签发。配对验证和任务执行均先校验签名及请求绑定，再将服务令牌提交给 `/api/edge/consume`。API 使用所有节点共享的存储核销 `jti`，配对时同时核销挑战。

只有收到 204 才能继续。重复提交、超时或共享存储不可用时，执行器拒绝请求，不会自动重试或访问目标站点。即使 JWKS 缓存有效，执行器仍需连通核销接口。

### 站点本地验签

[运行说明与 Redis 示例](../../packages/go/edgerequest/proof/README.md)包括 [Node 服务端拦截](./examples/server.ts)、[Cloudflare Worker](./examples/worker.ts) 和[带容量限制的内存核销](./examples/site.ts)。多实例严格模式须使用共享原子存储。

站点服务端可复用 [TypeScript 验证器](./src/proof.ts)，将 `createProofVerifier` 的第一个参数设为 `https://api.example.com/.well-known/heyblog-proof-jwks.json`。每个实例创建一次，使用同样的缓存策略。调用返回的函数时传入 `X-HeyBlog-Proof` 和站点观察到的请求信息。

```ts
const verify = createProofVerifier(proofURL, consume);
const result = await verify(token, { method, url, purpose, platform, nonce });
```

普通巡检由 API 随机生成 nonce，调用验证器时可省略预期的 `nonce`。如事先约定了挑战，应从服务端会话读取预期值。回调 `consume(jti, exp, nonce)` 应在所有节点共享的存储中原子核销挑战和令牌 ID，保留记录至 `exp`（Unix 秒）。已用或无效时返回 `false`，存储不可用时抛出异常。省略该回调时无法保证单次使用。站点根据 `result.ok` 和自己的规则决定是否放行，浏览器上报的结果不具备授权效力。

## 目录结构

```text
apps/edge/
├── src/
│   ├── app.ts             # Hono 路由与认证
│   ├── api-request.ts     # API 请求与失败分类
│   ├── deadline.ts        # 请求和响应读取期限
│   ├── auth.ts            # 共享挑战和防重放
│   ├── base64url.ts       # 公钥坐标和令牌的 Base64URL 编解码
│   ├── edge-keys.ts       # 执行器公钥校验与 ES256 验签
│   ├── diagnostics.ts     # 执行器验签和 JWKS 自检
│   ├── jwks.ts            # 公钥获取和缓存
│   ├── jwt.ts             # Edge 服务令牌验证
│   ├── proof.ts           # 站点本地验签
│   ├── protocol.ts        # 请求与响应结构
│   ├── target.ts          # 地址和请求头校验
│   ├── execute.ts         # 单次请求与正文读取
│   ├── challenge.ts       # 识别安全验证页
│   ├── cloudflare.ts      # Cloudflare 入口
│   ├── edgeone.ts         # Makers onRequest 入口
│   └── edgeone-fetch.ts   # EdgeOne 请求适配
├── scripts/               # 构建、部署前检查与发布
└── tests/                 # 协议和平台测试
```

## 请求与响应

[执行接口](./src/app.ts)接收 `POST /v1/execute`。调用方使用 API 签发的短时 ES256 JWT 认证。目标站点只接收校验过的请求头，不会收到 JWT 或其他调用凭据。

以下为请求结构示例。调用方使用 API 返回的请求头和临时令牌。站点检测最多跟随 10 次跳转，后台任务和试请求最多跟随 3 次。启用 `sameOrigin` 后，协议、主机或端口变化都会终止执行。

Edge 使用 DNS over HTTPS 并发查询 A 和 AAAA。CF 使用 `cloudflare-dns.com`，EO 使用 `doh.pub`。任一答复含非公网地址时拒绝访问。`dns_not_found` 表示未找到地址，`dns_nonpublic` 表示地址受限，`dns_timeout` 和 `resolver` 表示解析超时或异常。`resolver` 可附带 `dnsStage` 标明失败阶段。调用方无需解析博客域名。旧版单跳请求可带 `resolvedIP`，该值不参与连接。

核销成功后，API 在 `X-HeyBlog-Continuation` 中返回一次性换签凭证。遇到 301、302、303、307 或 308 时，Edge 向 `POST /api/edge/advance` 提交凭证、当前地址、状态码、Location 和耗时，验证新许可后再次核销。换签凭证有效期为 65 秒。响应中的 `hops`、`finalUrl` 和 `attempt` 分别用于还原路径、确定最终地址和关联末跳记录。`attempt` 为空时沿用首跳记录。禁止记录或转发换签凭证。

```json
{
  "url": "https://example.com/",
  "method": "GET",
  "platform": "CF",
  "headers": { "User-Agent": "Configured-UA" },
  "maxRedirects": 3,
  "sameOrigin": false,
  "maxBytes": 512,
  "timeoutMs": 1000
}
```

[协议](./src/protocol.ts)允许的最大超时为 60 秒。`maxBytes` 限制目标响应在 Base64 编码前的正文大小，上限为 4 MiB。Go 客户端使用 `headerEncoding: "latin1"` 保留请求头的原始字节。

站点检测和后台试请求使用 `statusOnly: true`。Edge 优先检查响应头中的安全验证标记。GET 请求缺少明确标记时，还会检查 HTML 开头最多 16 KiB，最多等待 1 秒且不超过本次剩余时间。采样失败仍保留已收到的状态码。执行器不运行页面脚本，不保存或返回样本。HEAD 不读取正文。RSS 和 HTTP 认证继续读取受限正文。

检测到安全验证时，执行器保留目标状态码并停止跳转。`mitigation.provider` 标识识别出的服务商或 `generic`。`mitigation.confidence` 为 `confirmed` 时表示收到明确的挑战响应头，`suspected` 表示根据页面、脚本或跳转特征推断。自定义页面可能漏检，普通页面也可能包含相似特征。验证页无法证明源站是否正常。

每跳的 `stage` 记录执行到了哪一步，`authMs`、`dnsMs`、`fetchMs` 分别记录授权、解析、访问耗时。每跳 DNS 等待上限为 3 秒。所有跳转、授权、解析和采样共享 `timeoutMs`。换签时也会提交这三项耗时，升级时先让 API 接受这些可选字段。

先检查执行器的 HTTP 状态，再读取 JSON。

| HTTP 状态     | 含义                                                             |
| ------------- | ---------------------------------------------------------------- |
| `200`         | 返回[执行结果](./src/execute.ts)。检查 `error` 和目标的 `status` |
| `400` / `401` | 请求格式或字段无效 / 认证失败                                    |
| `413`         | 调用方的请求体超过 256 KiB                                       |
| `429`         | API 核销限流                                                     |
| `503`         | 无法获取公钥、完成核销或在预算内完成授权                         |
| `500`         | 执行器内部异常，JSON 中只有 `error` 字段                         |

目标站点有响应时，`status` 是目标 HTTP 状态码，`headers` 包含选定的响应头，`body` 是 Base64 正文。目标返回 `304` 且正文为空是有效结果。请求执行失败时，`status` 为 `0`，`error` 说明原因。平台错误本身无法说明目标站点是否可用。

执行器返回 `503` 且带有 `X-HeyBlog-Execution: preflight` 时，目标请求尚未执行。缺少标记的网关错误无法确认送达。执行器返回 `200` 且结果中 `status` 为 `503` 时，目标访问收到了 HTTP 响应，响应可能来自 CDN 或安全网关。

## 测试与构建

在仓库根目录运行 `mise run //apps/edge:verify`，执行格式、类型和 lint 检查，再测试并构建。两个产物由[构建脚本](./scripts/build.mjs)生成，路径相对于本模块。

| 平台                  | 产物                                            | 请求行为                                                          |
| --------------------- | ----------------------------------------------- | ----------------------------------------------------------------- |
| Cloudflare Workers    | `dist/cloudflare.mjs`                           | 禁用缓存，依赖平台的公网访问限制，记录节点 `colo`                 |
| 腾讯云 EdgeOne Makers | `dist/edgeone/edge-functions/v1/[[default]].js` | 用 `resolveOverride` 指定地址，拒绝入口同主机请求，返回空节点信息 |

### 平台差异与验收

Cloudflare 无法保证实际连接地址与 Edge 的 DNS 预检结果完全相同。EdgeOne 调用方的地理位置也不能代表执行节点位置。对接已配置的平台时，分别使用受控测试源检查以下行为。

1. 检查一次调用返回整条路径，且每一跳都经过独立校验和授权。确认非公网目标在发出请求前被拒绝，EdgeOne 同主机请求返回 `unsafe_target`。
2. 比对上限内的二进制内容，确认超出限制时返回 `response_limit`。使用慢响应验证超时也覆盖正文读取阶段。
3. 重复读取可变内容，对照源站记录检查缓存和请求次数。核对节点信息、实际耗时和资源用量。在 Cloudflare 上检查验签和完整任务的 CPU 耗时及资源超限错误。在 Makers 上重点检查 4 MiB 响应的 Base64 编码是否超出单次 CPU 限制。
4. 分别试运行普通检测、RSS 抓取和 HTTP 认证。迁移时保留原服务，确认新地址配对、双路检测和上述试请求均正常后，再决定是否下线旧服务。

修改协议时，同步检查 [Go 端的传输实现](../../packages/go/edgerequest/dispatch.go)，并按[跨模块验证要求](../../CONTRIBUTING.md#检查与测试)运行检查。
