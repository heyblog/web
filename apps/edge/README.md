# HeyBlog Edge

Edge 为 [Worker](../worker/README.md) 提供 Cloudflare 和 EdgeOne 两种请求执行器。每次调用最多向目标博客发送一次 GET 或 HEAD 请求。收到重定向时，执行器返回状态码和地址，由 [Go 请求库](../../packages/go/edgerequest/README.md)校验下一跳并申请新的授权。

## 本地开发

按[贡献指南](../../CONTRIBUTING.md#开发环境)安装工具和依赖，然后在仓库根目录运行以下命令。本地测试和构建无需平台凭据。

```bash
mise run //apps/edge:test
mise run //apps/edge:build
```

### 连接配置

每个平台通过加密的运行时变量 `EDGE_SERVICE_TOKEN` 提供服务令牌。令牌至少 32 个字符，不含空白字符。两个平台使用不同的令牌。

API 和 Worker 按启用的平台填写对应的地址和令牌。地址使用完整的 HTTPS 接口地址，路径为 `/v1/execute`。

| 平台       | 地址              | 令牌                |
| ---------- | ----------------- | ------------------- |
| Cloudflare | `API_EDGE_CF_URL` | `API_EDGE_CF_TOKEN` |
| EdgeOne    | `API_EDGE_EO_URL` | `API_EDGE_EO_TOKEN` |

## 目录结构

```text
apps/edge/
├── src/
│   ├── app.ts             # Hono 路由与认证
│   ├── protocol.ts        # 请求与响应结构
│   ├── target.ts          # 地址和请求头校验
│   ├── execute.ts         # 单次请求与正文读取
│   ├── cloudflare.ts      # Cloudflare 入口
│   ├── edgeone.ts         # EdgeOne 入口
│   └── edgeone-fetch.ts   # EdgeOne 请求适配
├── scripts/               # 构建脚本
└── tests/                 # 协议和平台测试
```

## 请求与响应

[执行接口](./src/app.ts)接收 `POST /v1/execute`。调用方使用 `Authorization: Bearer <服务令牌>` 认证。目标站点只接收校验过的请求头，不会收到服务令牌。

以下示例取自[本地测试](./tests/app.test.ts)，使用模拟请求展示 JSON 结构。实际请求中的 `resolvedIP` 应来自对目标域名的解析和校验。

```json
{
  "url": "https://example.com/",
  "method": "GET",
  "platform": "CF",
  "headers": { "User-Agent": "Configured-UA" },
  "resolvedIP": "1.1.1.1",
  "maxBytes": 512,
  "timeoutMs": 1000
}
```

[协议](./src/protocol.ts)允许的最大超时为 60 秒。`maxBytes` 限制目标响应在 Base64 编码前的正文大小，上限为 4 MiB。Go 客户端使用 `headerEncoding: "latin1"` 保留请求头的原始字节。

先检查执行器的 HTTP 状态，再读取 JSON。

| HTTP 状态     | 含义                                                             |
| ------------- | ---------------------------------------------------------------- |
| `200`         | 返回[执行结果](./src/execute.ts)。检查 `error` 和目标的 `status` |
| `400` / `401` | 请求格式或字段无效 / 认证失败                                    |
| `413`         | 调用方的请求体超过 256 KiB                                       |
| `500`         | 执行器内部异常，JSON 中只有 `error` 字段                         |

目标站点有响应时，`status` 是目标 HTTP 状态码，`headers` 包含选定的响应头，`body` 是 Base64 正文。目标返回 `304` 且正文为空是有效结果。请求执行失败时，`status` 为 `0`，`error` 说明原因。平台错误本身无法说明目标站点是否可用。

## 测试与构建

在仓库根目录运行 `mise run //apps/edge:verify`，执行格式、类型和 lint 检查，再测试并构建。两个产物由[构建脚本](./scripts/build.mjs)生成，路径相对于本模块。

| 平台               | 产物                  | 请求行为                                                          |
| ------------------ | --------------------- | ----------------------------------------------------------------- |
| Cloudflare Workers | `dist/cloudflare.mjs` | 禁用缓存，依赖平台的公网访问限制，记录节点 `colo`                 |
| 腾讯云 EdgeOne     | `dist/edgeone.js`     | 用 `resolveOverride` 指定地址，拒绝入口同主机请求，返回空节点信息 |

### 平台差异与验收

Cloudflare 无法保证实际连接地址与 Go 侧解析结果完全相同。EdgeOne 调用方的地理位置也不能代表执行节点位置。对接已配置的平台时，分别使用受控测试源检查以下行为。

1. 检查重定向只返回一跳，下一跳经过新的校验和授权。确认非公网目标在发出请求前被拒绝，EdgeOne 同主机请求返回 `unsafe_target`。
2. 比对上限内的二进制内容，确认超出限制时返回 `response_limit`。使用慢响应验证超时也覆盖正文读取阶段。
3. 重复读取可变内容，对照源站记录检查缓存和请求次数。核对平台给出的节点信息、实际耗时和资源用量，尤其是最大响应下的 CPU 开销。

修改协议时，同步检查 [Go 端的传输实现](../../packages/go/edgerequest/dispatch.go)，并按[跨模块验证要求](../../CONTRIBUTING.md#检查与测试)运行检查。
