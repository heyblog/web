# edgerequest

`heyblog.local/edgerequest` 是 [Worker](../../../apps/worker/README.md) 调用 [Edge](../../../apps/edge/README.md) 的 Go 客户端。它校验目标地址，申请首跳授权，向执行器发送一次请求，再核验返回的完整路径。

## 接入

按[开发环境指南](../../../CONTRIBUTING.md#开发环境)安装依赖后，通过 [go.work](../../../go.work) 引用本地模块。创建客户端前准备两项配置：

- `Config.Endpoints`：按平台配置执行器的完整地址和服务令牌。
- `Config.Authorizer`：实现 `Authorize`，为当前目标和方法申请许可。可参考 [Worker 的请求会话](../../../apps/worker/internal/worker/request.go)。

## 使用示例

下面的函数通过 Cloudflare 发送 HEAD 请求，最多允许三次同源重定向。所有跳转共用五秒网络时间。

```go
package example

import (
	"context"
	"net/http"
	"time"

	"heyblog.local/edgerequest"
)

func checkSite(ctx context.Context, cfg edgerequest.Config, address string) (edgerequest.Result, error) {
	client := edgerequest.New(cfg)
	return client.Execute(ctx, edgerequest.Request{
		URL:          address,
		Method:       http.MethodHead,
		Platform:     edgerequest.Cloudflare,
		MaxBytes:     64 << 10,
		Timeout:      5 * time.Second,
		MaxRedirects: 3,
		SameOrigin:   true,
	})
}
```

## 请求流程

```mermaid
flowchart TD
    Target["校验 URL 和请求头"] --> Auth["向 API 申请首跳授权"]
    Auth --> Send["直接请求 Edge"]
    Send --> Visit["Edge 验签、核销、解析并访问"]
    Visit --> Check{"允许跟随跳转？"}
    Check -->|是| Sign["Edge 向 API 换签"]
    Sign --> Visit
    Check -->|否| Result["Go 核验路径并返回结果"]
```

[客户端](./client.go)只支持 GET 和 HEAD。[Edge](../../../apps/edge/src/chain.ts) 在每一跳重新解析域名，拒绝非公网地址。可用 `BeforeDispatch` 在发送前确认许可，用 `Record` 按顺序读取每一跳。中间跳已由 API 记账，Worker 只上报末跳结果。

| 参数 | 约束 |
| --- | --- |
| `MaxBytes` | 设置响应正文的大小上限，可填 1 字节到 4 MiB |
| `Timeout` | 1 毫秒到 60 秒，默认累计计算 DNS 查询和传输耗时。配置正数 `TransportAllowance` 后，`Timeout` 限制 Edge 执行时间，调用端另加最多 30 秒传输时间，仍受父上下文与 90 秒总时限约束 |
| `MaxRedirects` | 0 到 10，调用方按业务设置上限，超过上限返回错误 |
| `SameOrigin` | 启用后，重定向须与初始 URL 同源 |

首跳授权等待不消耗网络时间，后续换签计入同一网络时限。完整操作仍受调用方上下文和客户端 90 秒总时限约束。

## 处理结果

先检查 `Execute` 返回的错误。可以用 `errors.As` 提取 `*edgerequest.Error`，通过 `Kind` 区分目标、平台、授权、地址校验和取消等情况。平台异常本身无法说明目标站点是否可用。

执行成功时，从 `Result.Status` 读取目标 HTTP 状态码。目标返回 `404` 也可能表示传输正常。`FinalURL`、`Redirects` 和 `Requests` 可用于还原请求路径。字段定义见 [types.go](./types.go)。

`PlatformStatus` 表示执行器接口的响应码。`Diagnostics.TransportStage` 和 `TransportMS` 记录调用方到 Edge 的传输进度及总耗时。`wrote_request` 仅说明客户端已写出请求。`Stage` 表示 Edge 报告的执行阶段，`AuthMS`、`DNSMS` 和 `FetchMS` 是对应跳的耗时，已包含在总传输耗时中。旧执行器可能缺少阶段信息。

`StatusOnly` 检测到安全验证时，查看 `Diagnostics.Challenge` 和 `Confidence`，保留原始目标状态码。即使目标返回 302，检测也会停止跳转。收到执行器明确标记的授权阶段 503 时，`Observation.Reason` 为 `platform_unavailable`。其他平台 5xx、传输超时或换签结果不明时，无法确认目标是否收到请求，不应自动重放。

## 验证

在仓库根目录运行以下命令。测试使用隔离的 HTTP 服务，覆盖重定向、逐跳授权、响应限制、超时和请求头字节传输。

```bash
mise run //packages/go/edgerequest:verify
```

更改传输格式时，请同时验证 [Edge 协议](../../../apps/edge/src/protocol.ts)和 [Go 传输实现](./dispatch.go)。真实平台行为需按[平台验收说明](../../../apps/edge/README.md#平台差异与验收)另行确认。
