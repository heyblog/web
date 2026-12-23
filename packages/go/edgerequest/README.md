# edgerequest

`heyblog.local/edgerequest` 是 [Worker](../../../apps/worker/README.md) 调用 [Edge](../../../apps/edge/README.md) 的 Go 客户端。它校验目标地址，向调用方申请每一跳的授权，并在统一的超时限制内处理重定向。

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
    Target["校验 URL 和 DNS 结果"] --> Auth["校验请求头、申请授权"]
    Auth --> Send["通过 Edge 发送一跳"]
    Send --> Check{"收到重定向？"}
    Check -->|允许继续| Target
    Check -->|否| Result["返回结果"]
```

[客户端](./client.go)只支持 GET 和 HEAD。每次跳转都会重新[校验地址](./target.go)，解析结果中存在非公网地址时拒绝请求。可用 `BeforeDispatch` 在发送前确认许可，用 `Record` 记录单次请求的结果。

| 参数 | 约束 |
| --- | --- |
| `MaxBytes` | 设置响应正文的大小上限，可填 1 字节到 4 MiB |
| `Timeout` | 1 毫秒到 60 秒，累计计算 DNS 查询和传输耗时 |
| `MaxRedirects` | 0 到 10，超过上限返回错误 |
| `SameOrigin` | 启用后，重定向须与初始 URL 同源 |

等待授权不消耗网络时间。完整操作仍受调用方上下文和客户端 90 秒总时限约束。

## 处理结果

先检查 `Execute` 返回的错误。可以用 `errors.As` 提取 `*edgerequest.Error`，通过 `Kind` 区分目标、平台、授权、地址校验和取消等情况。平台异常本身无法说明目标站点是否可用。

执行成功时，从 `Result.Status` 读取目标 HTTP 状态码。目标返回 `404` 也可能表示传输正常。`FinalURL`、`Redirects` 和 `Requests` 可用于还原请求路径。字段定义见 [types.go](./types.go)。

## 验证

在仓库根目录运行以下命令。测试使用隔离的 HTTP 服务，覆盖重定向、逐跳授权、响应限制、超时和请求头字节传输。

```bash
mise run //packages/go/edgerequest:verify
```

更改传输格式时，请同时验证 [Edge 协议](../../../apps/edge/src/protocol.ts)和 [Go 传输实现](./dispatch.go)。真实平台行为需按[平台验收说明](../../../apps/edge/README.md#平台差异与验收)另行确认。
