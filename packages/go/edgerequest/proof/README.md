# 站点请求证明验证规范

站点服务端使用 [Go 验证器](./verifier.go) 或 [TypeScript 验证器](../../../../apps/edge/src/proof.ts) 验证 `X-HeyBlog-Proof`。只信任配置的 HTTPS 源和固定路径 `/.well-known/heyblog-proof-jwks.json`。站点根据结果和本地策略决定是否放行。浏览器提交的验证结果不能授权 API 或 Edge 请求。

## 从源码运行

从 HeyBlog 的 `/request-signing` 页面复制站点公钥集地址，替换下方的示例地址。站点只需要能访问公开的 Proof JWKS，无需部署 HeyBlog API 或连接其业务数据库。

在仓库根目录使用 [项目工具版本](../../../../mise.toml)运行以下任一示例。两个服务都假设前端代理已处理 HTTPS，且只在本站首页为 Cloudflare 的 `monitor` 请求提供特殊处理。

**Go** 的 [net/http 示例](./examples/http/main.go)监听 `127.0.0.1:8080`。

```bash
(cd packages/go/edgerequest && GOWORK=off go mod download)
go run ./packages/go/edgerequest/proof/examples/http -jwks https://api.example.com/.well-known/heyblog-proof-jwks.json -host example.test
```

在自己的 Go 项目中保留整个 [edgerequest 模块](../go.mod)。在站点的模块目录运行以下命令，将路径换成本地源码目录。添加下文的导入后再运行 `go mod tidy`。

```bash
go mod edit -require=heyblog.local/edgerequest@v0.0.0
go mod edit -replace=heyblog.local/edgerequest=/path/to/heyblog/packages/go/edgerequest
```

**TypeScript** 的 [Node 服务端示例](../../../../apps/edge/examples/server.ts)监听 `127.0.0.1:8081`。

```bash
pnpm install --frozen-lockfile
node --experimental-strip-types apps/edge/examples/server.ts https://api.example.com/.well-known/heyblog-proof-jwks.json example.test
```

独立项目需要支持 Web Crypto 和 Fetch 的服务端环境。按 [Edge 清单](../../../../apps/edge/package.json)安装 `zod`，从 `apps/edge/` 复制以下文件并保留相对路径。

- `src/` 下的 `proof.ts`、`jwt.ts`、`jwks.ts`、`base64url.ts`、`api-request.ts`、`deadline.ts`、`response.ts` 和 `protocol.ts`
- `examples/site.ts`

在另一个终端运行 `curl -H 'Host: example.test' http://127.0.0.1:8080/`，Node 示例改用端口 `8081`。未签名时应返回 `ordinary`。只有通过验签和首次核销的匹配请求才返回 `monitor`。两种实现共用[测试用例](./testdata/site.json)，可在仓库根目录运行 `go test ./packages/go/edgerequest/proof/...` 和 `mise run //apps/edge:test` 验证。

## 选择防重放方式

| 用途 | Go 的核销回调 | TypeScript 的核销回调 | 保证 |
| --- | --- | --- | --- |
| 日志分析、身份识别 | `nil` | 省略 | 验证签名、请求绑定和有效期，允许重复验证 |
| 单进程站点 | `examples.Memory(4096)` | `memory(4096)` | 进程内单次使用，重启会丢失记录 |
| 多实例站点或代理 | `examples.Redis(command, "blog", "")` | `redis(command, "blog")` | 同一站点所有实例共享 Redis 核销记录 |

[Go 中间件](./examples/site.go)和 [TypeScript 拦截器](../../../../apps/edge/examples/site.ts)只对指定的 `monitor` 或 `rss` 用途授予例外。将它们挂在允许该用途的公开路由上。未签名、请求不匹配、过期、重放或核销失败时，继续执行站点原有访问规则。每个进程复用同一份内存存储。示例在核销时清理过期记录，容量用尽时拒绝特殊放行。

### 共享 Redis

所有实例使用相同的站点标识和 Redis 数据库。仅在验签、请求绑定和时间检查通过后，验证器才将可信的 `jti` 和 Unix 秒数 `exp` 传给核销回调。以站点 `blog` 为例，以下命令原子写入记录并设置绝对过期时间。

```text
SET heyblog:proof:{blog}:<jti> 1 NX EXAT <exp>
```

只有返回 `OK` 才放行。Go 可参考[使用 go-redis 的测试](../../../../apps/api/internal/integration/proof_replay_test.go)将 `redis.Nil` 转换成 `(nil, nil)`，其他错误原样返回。TypeScript 将命令数组交给已连接的 Redis 客户端，例如 `redis(args => client.sendCommand(args), "blog")`。连接中断或超时后回到普通访问规则，避免退回单进程核销。

如站点事先发出了挑战，在 `heyblog:proof:{blog}:challenge:<challengeID>` 下保存带过期时间的预期值。由服务端根据会话和请求选择 `challengeID`，作为 Redis 回调构造函数的第三个参数。示例用同一段 Lua 脚本比对挑战、登记新 `jti` 并删除挑战。普通巡检无需保存预期挑战。

[Cloudflare Worker 示例](../../../../apps/edge/examples/worker.ts)使用 `PROOF_JWKS_URL` 和三个服务绑定。将 `NORMAL` 接到原处理程序，`MONITOR` 接到受限的检测处理程序，`REPLAY` 接到站点私有的共享核销服务。该服务接收 JSON 命令数组并以 JSON 返回 Redis 结果，须限制可用命令和键前缀。多个 Worker 实例不能依靠各自的内存阻止跨实例重放。

## 验证实际请求

从 `heyblog.local/edgerequest/proof` 导入 Go 包。每个可信源创建一个验证器，所有请求复用。启动时检查构造错误。

```go
verifier, err := proof.NewVerifier("https://api.example.com"+proof.JWKSPath, consume)
if err != nil {
    return err
}
```

传入站点实际收到的请求和预期用途、平台。使用可信站点配置构造绝对地址。按[地址规范化规则](../url.go)处理默认端口、空路径和查询串，保留参数顺序与转义。避免从令牌或未经校验的转发头推导预期值。

```go
claims, err := verifier.Verify(r.Context(), r.Header.Get("X-HeyBlog-Proof"), proof.Request{
    Purpose: "monitor", Platform: proof.Cloudflare,
    Method: r.Method, URL: absoluteURL, Nonce: expectedNonce,
})
```

Go 的 `consume(ctx, jti, exp, nonce)` 和 [TypeScript 的回调](../../../../apps/edge/README.md#站点本地验签)需要在所有站点节点共享的存储中，原子核销令牌 ID 和可选挑战。绑定挑战到当前站点、会话和请求。将记录保留至 `exp`，单位为 Unix 秒。重复或无效时返回 false，存储失败时返回错误。普通巡检的证明带有 API 随机生成的 nonce，站点可省略预期值 `Nonce`，核销回调仍会收到令牌中的 nonce。只有双方事先约定挑战时才传入可信的预期值。省略回调只能验证请求和有效期，无法保证单次使用。

## 验证条件

- 紧凑格式的令牌最多 8192 字节。头部为 `typ=JWT`、`alg=ES256` 和 UUID `kid`。只使用匹配的 `EC/P-256`、`use=sig`、`alg=ES256` 公钥验证 ES256 签名。
- `purpose` 为 monitor、rss、verification 或 probe。`method` 为 GET 或 HEAD。`platform` 为 CF 或 EO。上述值、规范化后的 `url` 以及预期挑战必须匹配。
- `iat ≤ 当前时间 < exp`，有效期 60 到 300 秒，`jti` 为 UUID。
- 首次验证拉取 JWKS，缓存 5 分钟，遇到未知 `kid` 时重新查询。TypeScript 在连续查不到密钥或刷新失败后抑制重复刷新 1 秒。使用 ETag 和 304 重新验证。刷新失败时已知密钥最多使用至上次成功刷新后第 6 分钟。缓存可能延迟反映撤销。成功刷新后，已移除的公钥不能再用于放行，空密钥集会清除全部旧密钥。禁止重定向。

## 错误分类

Go 使用 `errors.Is` 判断错误。TypeScript 成功时返回 `{ok: true, claims}`，失败时返回 `{ok: false, error}`。

| Go | TypeScript | 含义 |
| --- | --- | --- |
| ErrMissing | missing | 缺少证明 |
| ErrInvalid | invalid | 令牌格式、签名或签发时间无效 |
| ErrExpired | expired | 证明已过期 |
| ErrUnknownKey | unknown_kid | 公钥集中无匹配密钥 |
| ErrUnavailable | unavailable | 无可用公钥缓存、请求取消或存储不可用 |
| ErrMismatch | mismatch | 请求或挑战不匹配 |
| ErrReplay | replay | 单次核销被拒绝 |
