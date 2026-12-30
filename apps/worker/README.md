# HeyBlog Worker

Worker 是独立的 Go 进程，负责调度站点检测、订阅源更新和 HTTP 站点认证等任务。它通过 [API](../api/README.md) 领取任务和上报结果，通过 [Edge](../edge/README.md) 请求目标站点。数据库读写、请求签名、订阅源解析和认证结论由 API 负责。

## 本地开发

先[准备配置并启动依赖和 API](../api/README.md#本地开发)。若已运行 `mise run //:app:dev`，Worker 已经启动。单独调试时，在仓库根目录执行：

```bash
mise run //apps/worker:dev
```

### 连接配置

开发脚本从根目录的 `.env.development` 或开发模板中选取 Worker 所需配置。将下列变量与[开发环境模板](../../.env.development.example)和 [Worker 配置入口](./internal/config/config.go)对照。

| 变量 | 用途 |
| --- | --- |
| `TASK_WORKER_API_URL` | API 的 HTTP 或 HTTPS 源地址，本地默认为 `http://127.0.0.1:10201` |
| `API_TASK_WORKER_TOKEN` | 与 API 共用的独立令牌，至少 32 字节且不含空白字符 |
| — | Edge 地址和短期令牌由 API 在每次请求授权时提供 |

Worker 从 API 领取任务，使用首跳授权直接调用对应的执行器。[本地联调](../edge/README.md#本地配对)时先启动 Edge，再启动 Worker。Worker 只在本地执行器连接中信任本次启动的开发证书。系统管理员先在 Web 的 Edge 节点页完成地址、公钥和配对配置。请求签名主密钥只保留在 API 端。

### 选择目标和排查请求

站点检测和 RSS 默认只选可见博客。创建计划或手动运行时可以包含隐藏博客，已下架站点不参与。HTTP 文件和元标签认证按申请资格执行，DNS TXT 仍由 API 验证。

后台 **Edge** 页面显示每个平台的在线实例、签名条件和退避时间。仅大陆可访问的博客走 EO，仅境外可访问的博客走 CF。其他范围、健康状态为 DOWN 或选中「强制双节点」时，站点检测需要同一个在线且未排空的 Worker 同时请求两个平台。RSS 和 HTTP 认证按访问范围选路，范围不限时可切换备用平台。

- **试请求**：可选 CF、EO 或双路，支持 GET 和 HEAD。任务管理员可选已收录的可见或隐藏博客，只有系统管理员能填写任意公网 HTTP(S) 地址。每个账号每分钟最多发起 10 次，脱敏结果保留 30 分钟，不写入正式采样。
- **立即检测**：默认计入采样，也可只看本轮结果。首次有效双路检测初始化健康和访问范围；之后健康按最近 10 个有效样本更新，访问范围需要最近 5 个完整双路样本结论一致。单路明确失败计入健康，平台故障记为未知。
- **站点地址自动检测**：提交新博客或修改地址时双路检查候选地址，结果仅供审核。审核通过后对新地址做一次正式双路检测。可暂停这项内置任务或更换请求配置。
- **受阻处理**：API 在没有在线 Worker 时也会检查到期任务。整批缺少必要平台、Worker、签名或请求配置时，按配置重试，连续 3 次受阻后暂停计划。手动执行和目标站点失败不计入。修复后手动启用计划，已结束的运行不会自动补跑。

### 自动重试

在任务中心的「请求配置」中设置站点监测、RSS 抓取和 HTTP 认证的自动重试次数（0–2 次）。高级设置支持固定间隔、指数退避和随机抖动。旧配置按首次等待 1 秒、第二次等待 2 秒处理。修改配置只影响后续新运行。

API 为每条线路分别记录最早重试时间。目标站点的 `Retry-After`、任务请求间隔或平台退避可能延长实际等待。较长等待会在其他线路处理完后交回调度器。恢复任务会沿用原定时间。重定向不占用重试次数，RSS 解析失败和认证内容不匹配沿用各自的业务流程。

### 请求签名

API 与 Worker 使用任务协议 v5，升级时需一起更新。数据库迁移 45 保留旧 Worker 注册记录，只有新版 Worker 可以领取任务。数据库迁移 36 会一次性重置任务、请求记录、配置和旧签名，保留站点、监测样本、订阅内容和认证申请。常规定时计划默认关闭，地址自动检测默认开启。

API 首次启动且主密钥可用时，会生成并发布供两平台共用的 ES256 公钥。系统管理员可在 **任务工作区 → 请求签名（`/tasks/signing`）** 预发布、轮换或撤销密钥。默认每 90 天轮换一次。暂停签名会阻止新请求；撤销活动密钥或恢复备份后，需要管理员明确启用新密钥。旧公钥可用来核验历史请求。

每次请求和重定向都单独签名。`X-HeyBlog-Proof` 和自动生成的 `User-Agent` 携带同一份凭证，例如：

```text
HeyBlogBot/1.0 (purpose=monitor; edge=EO; +https://www.heyblog.net/request-signing) HeyBlog-Proof/<signature>
```

可在 UA 中的链接核验日志，或从同一站点的 `/api/web/public/request-signing/jwks` 获取公钥集。后台历史记录会隐藏凭证。

### 检查运行状态

```bash
curl -i http://127.0.0.1:10301/health/live
curl -i http://127.0.0.1:10301/health/ready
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
    W->>A: 申请首跳授权并确认发送
    W->>E: 提交本次请求
    loop 首跳及允许的跳转
        E->>A: 核销当前许可
        E->>E: 解析域名并访问目标
        opt 需要跳转
            E->>A: 上报中间跳并申请下一跳签名
        end
    end
    E-->>W: 路径及末跳结果
    W->>A: 上报末跳结果
    A-->>W: 评估与进度
    W->>A: 结束执行
```

- **租约**：[执行循环](./internal/worker/execute.go)在任务期间续租。后续写入携带实例和租约标识，避免旧执行结果覆盖新任务。
- **重定向**：[Edge](../edge/src/chain.ts) 逐跳换签并检查公网地址，[请求库](../../packages/go/edgerequest/README.md)核验返回路径。无法确认许可或租约时停止发送，结果未知的请求不会自动重放。
- **退出**：收到 SIGINT 或 SIGTERM 后停止调度和领取新任务，最多等待 25 秒让在途任务完成，然后取消剩余工作。

## 测试与构建

从仓库根目录运行：

```bash
mise run //apps/worker:test
mise run //apps/worker:verify
```

`:test` 使用隔离的 HTTP 服务验证执行流程并检测竞态。`:verify` 还会检查格式、lint 和构建，生成 `apps/worker/dist/heyblog-worker`。修改内部消息时，同时检查[任务协议](../../packages/go/taskprotocol/README.md)和 API。
