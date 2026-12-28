---
title: 站点请求验签接入指南
description: 在 Go、Node.js 或 Cloudflare Worker 中验证 HeyBlog 请求签名，校验请求地址并防止重放。
create_time: 2026-12-27
editors: []
---

## 快速开始

如果站点的防爬规则会拦截 HeyBlog 的可用性检测或订阅抓取，可以在站点服务端验证请求头 `X-HeyBlog-Proof`。只有签名有效、请求符合本站规则且首次使用时，才为指定的公开页面放行。其他请求继续走原有访问流程。

1. 打开[请求签名验证页](/request-signing)，在「站点公钥集（Proof JWKS）」下点击「复制地址」。把完整 HTTPS 地址保存到站点配置中，路径应为 `/.well-known/heyblog-proof-jwks.json`。不要使用来访请求或令牌提供的公钥地址。
2. 从部署方或 [HeyBlog 仓库](https://github.com/heyblog/web)获取与当前部署版本对应的源码。下文命令默认从源码根目录运行，工具版本见 `mise.toml`。选用 Go 或 TypeScript 示例，将 `https://api.example.com/.well-known/heyblog-proof-jwks.json` 换成刚才复制的地址。
3. 先用示例主机名 `example.test` 在本机测试。接入自己的站点时，换成实际的公开主机名，并让可信的 HTTPS 代理保留原始路径、查询串、主机名和签名头。

两个本机示例都只为签名中平台为 Cloudflare（`CF`）的首页检测（`monitor`）提供例外。示例用 `monitor` 表示通过，用 `ordinary` 表示交回原有访问规则。生产环境仍应保留登录、权限检查和敏感路径限制。

## 验签规则

每个可信的公钥集地址只创建一个验证器，供同一进程内的请求复用。调用方从**实际请求和本站配置**取得以下预期值，由验证器逐项核对。

| 检查项 | 要求 |
| --- | --- |
| 令牌和公钥 | 紧凑 JWT 最长 8192 字节。头部为 `typ=JWT`、`alg=ES256`，按 UUID 格式的 `kid` 选择 `EC/P-256`、`use=sig` 的 ES256 公钥验签。 |
| 有效期 | 时间戳为 Unix 秒，须满足 `iat ≤ 当前时间 < exp`，签名有效期为 60 至 300 秒。 |
| 方法和地址 | `GET` 或 `HEAD` 必须与请求一致。用配置的公开源和原始请求目标构造绝对 URL，保留参数顺序、重复参数和转义。 |
| 平台和用途 | 按站点策略指定 `CF` 或 `EO`。验证器识别 `monitor`、`rss`、`verification` 和 `probe`，示例中间件仅为指定的 `monitor` 或 `rss` 提供例外。 |
| 请求编号和挑战 | `jti` 是 UUID。若站点事先发出挑战，还须核对与会话和请求绑定的 `nonce`。普通巡检无需设置预期挑战。 |

## Go 接入

### 运行 net/http 示例

```bash
(cd packages/go/edgerequest && GOWORK=off go mod download)
go run ./packages/go/edgerequest/proof/examples/http \
  -jwks https://api.example.com/.well-known/heyblog-proof-jwks.json \
  -host example.test
```

在另一个终端执行 `curl -H 'Host: example.test' http://127.0.0.1:8080/`。未带签名，应看到 `ordinary`。

### 接到自己的路由

保留完整的 `packages/go/edgerequest` 模块。在站点的 Go 模块目录中执行以下命令，用本地源码的绝对路径替换示例路径。

```bash
go mod edit -require=heyblog.local/edgerequest@v0.0.0
go mod edit -replace=heyblog.local/edgerequest=/path/to/heyblog/packages/go/edgerequest
```

把以下函数放入站点程序，添加导入后运行 `go mod tidy`。启动时调用一次，传入公钥集地址、公开主机名、原处理程序和受限的检测处理程序。检查返回的错误，再把返回的路由交给 HTTP 服务。

```go
import (
    "net/http"

    "heyblog.local/edgerequest/proof"
    "heyblog.local/edgerequest/proof/examples"
)

func routes(jwksURL, host string, normal, monitor http.Handler) (http.Handler, error) {
    v, err := proof.NewVerifier(jwksURL, examples.Memory(4096))
    if err != nil {
        return nil, err
    }
    mux := http.NewServeMux()
    mux.Handle("GET /{$}", examples.Middleware(v, host, "monitor", proof.Cloudflare, normal, monitor))
    mux.Handle("/", normal)
    return mux, nil
}
```

中间件检查主机名和签名头，用 `"https://" + host + r.URL.RequestURI()` 构造地址。自行调用 `v.Verify` 时，在 `proof.Request` 中填写 `Purpose`、`Platform`、`Method` 和 `URL`。仅在返回的错误为 `nil` 时使用验证结果。

## TypeScript 接入

### 运行 Node.js 示例

```bash
pnpm install --frozen-lockfile
node --experimental-strip-types apps/edge/examples/server.ts \
  https://api.example.com/.well-known/heyblog-proof-jwks.json example.test
```

在另一个终端执行 `curl -H 'Host: example.test' http://127.0.0.1:8081/`，也应看到 `ordinary`。完整的 Node.js 示例展示了如何检查主机名、限制路径和方法，并把请求转换成 Fetch 的 `Request`。

### 在服务端复用验证器

独立项目需要支持 Fetch 和 Web Crypto。按 `apps/edge/package.json` 的版本范围安装 `zod`，例如 `pnpm add 'zod@^4.6.7'`。从 `apps/edge/` 复制以下文件并保留相对路径。

- `src/` 下的 `proof.ts`、`jwt.ts`、`jwks.ts`、`base64url.ts`、`api-request.ts`、`deadline.ts`、`response.ts` 和 `protocol.ts`
- `examples/site.ts`

以下代码放在 `examples/` 下。启动时调用一次 `siteHandler`。传入的 `request.url` 应是站点对外的完整地址。

```ts
import { createProofVerifier } from '../src/proof.ts'
import { intercept, memory } from './site.ts'

type Handler = (request: Request) => Promise<Response>

export function siteHandler(jwksURL: string, normal: Handler, monitor: Handler) {
  const verify = createProofVerifier(jwksURL, memory(4096))
  const check = intercept(
    verify,
    { origin: 'https://example.test', platform: 'CF', purpose: 'monitor' },
    normal,
    monitor,
  )
  return (request: Request) =>
    new URL(request.url).pathname === '/' ? check(request) : normal(request)
}
```

自行调用 `verify(token, { purpose, platform, method, url })` 时，只有 `result.ok` 为真才可使用 `result.claims`。为订阅抓取提供例外时，同时把路径限定到本站的订阅地址，用途改为 `rss`。

## Cloudflare Worker

使用 `apps/edge/examples/worker.ts` 作为站点 Worker 入口。将示例中的 `https://example.test` 换成站点公开源，设置 `PROOF_JWKS_URL` 为本部署的 Proof JWKS 地址，再配置三个服务绑定。

| 绑定 | 接入的站点服务 |
| --- | --- |
| `NORMAL` | 原有请求处理程序，负责普通访问控制。 |
| `MONITOR` | 仅处理通过验签和首次核销的首页检测请求。 |
| `REPLAY` | 站点私有的共享核销服务，所有 Worker 实例使用同一份记录。 |

入口把非首页请求交给 `NORMAL`。首页请求通过验签和请求匹配后，回调才会向 `REPLAY` 的 `/command` 发送 POST，正文为 JSON 命令数组。服务只应接受下文约定的写入格式及本站键前缀，禁止开放任意命令执行。首次写入以 JSON 字符串 `"OK"` 响应，重复时返回 JSON `null`。示例为调用设置了 1 秒超时。调用失败、超时或结果不符时，继续走 `NORMAL`。

## 防止重放

核销指在有效期内把请求编号登记为已使用。仅验证签名无法区分首次请求和复制的请求。省略核销回调仅适合分析日志。

- **单进程**可以使用上述 `examples.Memory(4096)` 或 `memory(4096)`。同一进程共享一份记录，容量耗尽时停止特殊放行，重启会丢失记录。
- **多实例**应使用同一个 Redis 数据库和站点标识。把内存回调换成 Go 的 `examples.Redis(command, "blog", "")` 或 TypeScript 的 `redis(args => client.sendCommand(args), "blog")`。后者从 `examples/site.ts` 导入 `redis`。将 `blog` 换成本站固定标识。

验证器在验签和请求匹配后把 `jti`、`exp` 和可选的 `nonce` 交给回调。下面的单条命令用 `NX` 保证只有第一次写入成功，用 `EXAT` 把记录保留到令牌过期。不要拆成先查后写。

```text
SET heyblog:proof:{blog}:<jti> 1 NX EXAT <exp>
```

Go 的 `func(ctx context.Context, args ...any) (any, error)` 适配器应将空回复映射为 `(nil, nil)`，其余错误原样返回。TypeScript 适配器返回 Redis 结果，故障时抛出错误。存储不可用时不要切换到各节点独立的内存记录。

如果使用预先约定的挑战，把预期值带过期时间存入 `heyblog:proof:{blog}:challenge:<challengeID>`。由站点按照会话和请求选取 `challengeID`，作为 Redis 回调构造函数的第三个参数。示例用同一段 Lua 脚本核对挑战、写入编号并删除挑战。

## 公钥缓存与轮换

首次验签时拉取公钥集，缓存 300 秒。缓存过期或找不到 `kid` 时，验证器尝试刷新，使用上次的 ETag 发送条件请求。收到 304 后继续用原公钥集。并发刷新会合并，TypeScript 验证器还会在连续缺失密钥或刷新失败时抑制重复刷新 1 秒。

刷新失败时，已知公钥最多可用至上次成功刷新后的第 6 分钟。成功取得新公钥集后，移除的密钥立即失效，空集合清空旧缓存。缓存可能延迟反映撤销。不要跟随重定向，也不要改用请求中携带的公钥。

## 放行策略与自测

| 结果 | 站点处理 |
| --- | --- |
| 签名、请求、时间和用途均匹配，核销首次成功 | 仅为本次请求执行指定公开路由的受限处理。 |
| 未签名、签名无效、过期、请求不符或编号重复 | 使用原有访问规则。 |
| 没有可信公钥可用、核销超时或服务故障 | 使用原有访问规则，记录错误类别，避免记录完整签名。 |

在源码根目录运行以下测试。两个验证器共用 `packages/go/edgerequest/proof/testdata/site.json`，可用来核对有效、无效、过期和重放等结果。

```bash
go test ./packages/go/edgerequest/proof/...
mise run //apps/edge:test
```

## 常见问题

**可以直接在浏览器验签并告诉服务端放行吗？** 浏览器提交的结果可以被修改。放行决定必须由站点服务端作出。[在线验签](/request-signing)适合排查日志，不会查询本站的核销记录。

**代理后为什么出现地址不匹配？** 检查代理是否改写了协议、主机名、路径、查询参数顺序或转义。使用可信配置还原公开地址，不要直接信任客户端发送的转发头。

**刚收到的签名为什么无效或已过期？** 同步站点、代理和 Redis 的时钟，确认时间戳以秒为单位。检查排队和代理转发是否耗尽了有效期。

**轮换后要更换公钥地址吗？** 地址保持不变。遇到未知 `kid` 时检查公钥地址是否可直连、代理是否正确处理条件请求，以及刷新后是否包含该编号。已撤销的密钥只能用于历史排查，不能据此为当前请求放行。
