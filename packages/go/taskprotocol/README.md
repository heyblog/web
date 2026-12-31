# taskprotocol

`heyblog.local/taskprotocol` 定义 [API](../../../apps/api/README.md) 和 [Worker](../../../apps/worker/README.md) 之间的任务消息、运行状态和调度规则。API 维护协议，Worker 发起 HTTP 请求，API 校验权限并保存结果。

## 接入

完成[开发环境准备](../../../CONTRIBUTING.md#开发环境)后，在 [Go 工作区](../../../go.work)内直接导入 `heyblog.local/taskprotocol`。计算下次调度时间无需启动 API 或数据库。

## 使用示例

用 `Configuration.Next` 计算每天上海时间 09:00 触发的下一次执行时间。

```go
package main

import (
	"fmt"
	"time"

	"heyblog.local/taskprotocol"
)

func main() {
	plan := taskprotocol.Configuration{
		Mode:     "cron",
		Cron:     "0 9 * * *",
		Timezone: "Asia/Shanghai",
	}
	now := time.Date(2026, 10, 22, 0, 30, 0, 0, time.UTC)
	next, err := plan.Next(now)
	if err != nil {
		panic(err)
	}
	fmt.Println(next.UTC().Format(time.RFC3339))
}
```

此时上海时间为 08:30，输出为 `2026-10-22T01:00:00Z`。示例只计算下一次执行时间，创建实际任务还需要 API 校验任务范围和请求配置。

- `cron` 使用五字段表达式，返回严格晚于传入时间的下一次执行时间。
- `interval` 从传入时间起算，`IntervalSeconds` 取值为 60 到 2,678,400 秒。
- 两种模式都要指定 IANA 时区。用 `errors.Is(err, taskprotocol.ErrSchedule)` 识别无效配置。详细规则见 [schedule.go](./schedule.go)。

## 任务消息

| 环节 | 主要类型 | 作用 |
| --- | --- | --- |
| 注册与心跳 | `Instance`、`WorkerInput` | 标识进程、协议版本及已配置的 Edge 平台 |
| 计划调度 | `Due`、`Dispatch` | 传递到期计划、服务端时间和下次执行时间 |
| 领取与续租 | `Work`、`Fence` | 传递目标和执行进度，用实例及租约标识约束后续写入 |
| 逐跳执行 | `Authorization`、`Permit`、`Report` | 申请单次许可并上报结果 |
| 结束执行 | `Finish`、`ExecutionResult` | 提交完成原因，返回执行结果 |

API 和 Worker 必须同时使用协议版本 6。Edge 在跳转时直接向 API 换签，Worker 使用返回的末跳标识上报结果。Worker 在注册和心跳中报告可用平台。双路检测中，如果某一路在收到响应前中断，Worker 会在 `Finish.failures` 中按平台分别上报原因。API 为每一跳生成带签名的 `User-Agent`，请求配置不再接受自定义 UA 或签名参数。

Worker 根据 HTTP 409 响应中的 `code` 区分两种情况。收到 `worker_registration_lost` 后，Worker 暂停领取任务，在心跳确认注册失效后用同一实例 ID 重新注册。重试间隔从 1 秒起逐次翻倍，最长 30 秒。重新注册保留本地管理员设置的暂停状态，恢复前的租约仍然无效。收到 `worker_protocol_mismatch` 时，需要检查两端的协议版本。

`Report.status` 表示目标 HTTP 状态，`platform_status` 表示 Edge 接口状态；目标未响应时前者为 0。后台试请求使用[独立消息](./probes.go)，不持有正式任务的租约。

`PathResult.ignored_redirects` 使用从 0 开始的下标，指向 `redirects` 中仅增减末尾斜杠的跳转。最终成功时摘要可隐藏这些跳转，诊断记录和跳转上限仍按实际请求计算。

收到 `Permit.reason=cooldown_deferred` 时，API 已将该线路移至下一轮。Worker 结束该线路，等待同一租约下的其他线路完成，再提交 `Finish`。复核按线路继承 `prior_attempts`，使用 `retry_limit` 限制本轮可用重试次数，缺省时沿用任务配置。

消息字段见 [worker.go](./worker.go)。Worker 在领取目标时收到租约令牌，后续操作通过 `Fence` 携带实例、协议版本和令牌，供 API 校验。

## 运行状态

下图展示一次运行从排队、暂停到恢复并成功结束的路径。状态描述整次运行，每个目标有各自的执行进度。

```mermaid
stateDiagram-v2
    [*] --> queued
    queued --> running : 领取目标
    running --> pausing : 请求暂停
    pausing --> paused : 执行中的目标已结束
    paused --> running : 恢复
    running --> succeeded : 全部成功
    succeeded --> [*]
```

- 排队时也可以请求暂停。`Elapsed` 计算运行时长时扣除已暂停的时间，`pausing` 阶段仍计时。
- 未结束的运行可进入 `cancelling`，待在途目标结束后转为 `cancelled`。
- 除 `succeeded` 和 `cancelled` 外，终态还有 `partial_failed`、`failed` 和 `timed_out`。

[lifecycle.go](./lifecycle.go) 中的 `RunState.Terminal` 判断运行是否结束，`RunState.Actions` 按状态和归档标记列出可选操作。实际状态变更由 [API](../../../apps/api/internal/features/taskcenter/repository_control.go) 执行。

## 协议变更与验证

修改字段或状态时，同时核对 [API 任务路由](../../../apps/api/internal/features/taskcenter/routes_worker.go)和 [Worker 客户端](../../../apps/worker/internal/worker/client.go)。发生不兼容变更时递增 `ProtocolVersion`。版本不匹配会阻止 Worker 正常注册和领取任务。

在仓库根目录运行包级检查、竞态测试和构建。涉及调用方时，再按[跨模块检查要求](../../../CONTRIBUTING.md#检查与测试)验证 API 与 Worker。

```bash
mise run //packages/go/taskprotocol:verify
```
