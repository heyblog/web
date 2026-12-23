# HeyBlog Worker

Worker 是独立的 Go 进程，负责调度站点检测、订阅源更新和 HTTP 站点认证等任务。它通过 [API](../api/README.md) 领取任务和上报结果，通过 [Edge](../edge/README.md) 请求目标站点。数据库读写、请求签名、订阅源解析和认证结论由 API 负责。

## 本地开发

先[准备配置并启动依赖和 API](../api/README.md#本地开发)。若已运行 `mise run //:app:dev`，Worker 已经启动。单独调试时，在仓库根目录执行：

```bash
mise run //apps/worker:dev
```

### 连接配置

开发任务使用根目录的 `.env.development`。将下列变量与[开发环境模板](../../.env.development.example)和 [Worker 配置入口](./internal/config/config.go)对照。

| 变量 | 用途 |
| --- | --- |
| `TASK_WORKER_API_URL` | API 的 HTTP 或 HTTPS 源地址，本地默认为 `http://127.0.0.1:10201` |
| `API_TASK_WORKER_TOKEN` | 与 API 共用的独立令牌，至少 32 字节且不含空白字符 |
| `API_EDGE_CF_URL`、`API_EDGE_CF_TOKEN` | Cloudflare 执行器的完整 HTTPS 地址和服务令牌 |
| `API_EDGE_EO_URL`、`API_EDGE_EO_TOKEN` | EdgeOne 执行器的完整 HTTPS 地址和服务令牌 |

只验证注册和心跳时，可留空两组 Edge 配置。实际执行网络任务时，按[平台配置说明](../edge/README.md#连接配置)为所用平台成对填写地址和令牌。请求签名主密钥只保留在 API 端。

### 检查运行状态

```bash
curl -i http://127.0.0.1:10202/health/live
curl -i http://127.0.0.1:10202/health/ready
```

`/health/live` 返回 `204` 表示进程可响应。`/health/ready` 在 Worker 完成注册并保持就绪时返回 `204`，未就绪时返回 `503`。如果持续未就绪，先检查 API 是否启动、两端令牌是否一致以及任务协议版本是否匹配。就绪检查不验证 Edge 平台的连通性。

## 目录结构

```text
apps/worker/
├── main.go             # 启动和退出
└── internal/
    ├── config/         # 环境变量与校验
    └── worker/
        ├── worker.go   # 注册、心跳与调度
        ├── client.go   # 内部 API 客户端
        ├── execute.go  # 执行任务与续租
        ├── request.go  # 单次授权与结果上报
        └── health.go   # 健康检查
```

## 一次任务如何执行

Worker 注册后定期发送心跳，检查到期计划并领取目标。下图展示一次正常执行，省略并行的心跳和续租。

```mermaid
sequenceDiagram
    participant W as Worker
    participant A as API
    participant E as Edge
    W->>A: 领取目标
    A-->>W: 任务与租约
    loop 每一跳
        W->>A: 申请授权
        A-->>W: 许可与请求头
        W->>A: 确认即将发送
        W->>E: 执行单次请求
        E-->>W: 响应或错误
        W->>A: 上报本次结果
        A-->>W: 评估与进度
    end
    W->>A: 结束执行
```

- **租约**：[执行循环](./internal/worker/execute.go)在任务期间续租。后续写入携带实例和租约标识，避免旧执行结果覆盖新任务。
- **重定向**：[请求库](../../packages/go/edgerequest/README.md)校验下一跳，[请求会话](./internal/worker/request.go)重新申请授权。无法确认许可或租约时停止发送，结果未知的请求不会自动重放。
- **退出**：收到 SIGINT 或 SIGTERM 后停止调度和领取新任务，最多等待 25 秒让在途任务完成，然后取消剩余工作。

## 测试与构建

从仓库根目录运行：

```bash
mise run //apps/worker:test
mise run //apps/worker:verify
```

`:test` 使用隔离的 HTTP 服务验证执行流程并检测竞态。`:verify` 还会检查格式、lint 和构建，生成 `apps/worker/dist/heyblog-worker`。修改内部消息时，同时检查[任务协议](../../packages/go/taskprotocol/README.md)和 API。
