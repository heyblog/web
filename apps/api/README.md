# HeyBlog API

API 用 Go 实现，负责身份认证、权限、博客目录、友链图谱和任务管理。[Web](../web/README.md) 和 [Worker](../worker/README.md) 通过 HTTP 访问 API，由 API 统一读写 PostgreSQL、Apache AGE 与 Redis。

## 本地开发

按[贡献指南](../../CONTRIBUTING.md#开发环境)配置开发环境，启动 PostgreSQL、Redis 和 Mailpit。只调试 API 时，在仓库根目录执行：

```bash
docker compose -f infra/docker/docker-compose.env.yaml up -d --wait
mise run //apps/api:dev
```

API 在启动时执行 Goose 迁移，随后建立业务连接。打开 [Swagger UI](http://127.0.0.1:10201/swagger/) 查看接口。需要调试博客列表或图谱时，可在迁移完成后导入[演示数据](./testdata/demo/README.md)。

### 配置来源

| 来源 | 用途 |
| --- | --- |
| [config/default.yaml](./config/default.yaml) | 端口、连接池、超时等默认值 |
| `config/conf.yaml` | 可选覆盖项，填写 `mode`，参考[开发示例](./config/conf.development.example.yaml) |
| [开发环境模板](../../.env.development.example) | 数据库、Redis、邮件连接和服务令牌 |

API 优先查找可执行文件旁的 `config/default.yaml`，找不到时使用工作目录下的配置目录。省略 `conf.yaml` 时使用开发模式。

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
| [`/swagger/`](http://127.0.0.1:10201/swagger/) | 浏览接口及其参数 |
| [`/openapi.json`](http://127.0.0.1:10201/openapi.json) · [`/openapi.yaml`](http://127.0.0.1:10201/openapi.yaml) | 获取机器可读的接口定义 |
| `GET /health/live` | 进程可响应时返回 `204` |
| `GET /health/ready` | 依赖就绪时返回 `204`，未就绪返回 `503` |

两个健康检查都需要下面的请求头。若返回 `401`，先确认已用本地配置值替换占位符。

```http
Authorization: Bearer <API_HEALTHCHECK_TOKEN>
```

Web 使用 `API_WEB_TOKEN`，Worker 使用 `API_TASK_WORKER_TOKEN`。需要用户身份的操作还会校验会话和权限。

新增接口时，在 [features](./internal/features/) 中实现业务逻辑和请求校验，检查 [bootstrap](./internal/bootstrap/) 中的路由注册。修改 SQL 后按[数据库开发流程](../../CONTRIBUTING.md#数据库开发)重新生成代码，变更任务消息时同步更新[任务协议](../../packages/go/taskprotocol/README.md)和 Worker。

### 请求签名与升级

API 用 `API_REQUEST_SIGNING_MASTER_KEY` 加密签名私钥。该变量应为 32 字节随机数据的标准 Base64 编码，仅配置在 API 端。首次配置后，API 自动生成两平台共用的签名密钥并发布公钥。缺少主密钥时，请求任务会受阻，后台显示原因。

升级前请备份数据库，并同步升级 API 和 Worker 至任务协议 v4。API 启动时会执行迁移 `00036`，清空原有任务、请求记录、Worker 状态和签名记录，重建默认请求配置和计划。站点、监测样本、订阅内容和认证申请会保留。升级后请检查[请求签名和任务计划](../worker/README.md#请求签名)，按需启用常规定时任务。

### 站点管理与审核

- 具有 `site.manage` 权限的管理员可直接编辑、下架或恢复站点。写入时提交当前修订号和操作原因。若站点已有待审申请，应先完成审核；若站点已认证，应由站长提交变更，或由审核员核实并撤销认证。标注台也遵守这两项限制。
- 认证成功会自动关闭尚未审核的访客申请并记录原因。站长可在个人区申请下架。下架会撤销认证，恢复不会重新授权。原站长可申请恢复；访客可在新增收录时选择重新收录，审核通过后复用原站点。
- 单站回滚会新增一条变更记录，须具备原操作权限，且站点及关联数据仍与操作结果一致。全局标签治理可以跨站执行，预览会统计受影响的已认证站点和待审站点，写入时按批次记录。
- 迁移 `00030` 引入站点变更记录。当前导出版本为 16，支持恢复版本 3 至 15 的旧备份。恢复时会把旧版标为网址失效的站点归入“网址失效”分类，并保留站点资料和友链。恢复旧备份不会补造历史操作。

## 测试与构建

从仓库根目录按需运行：

```bash
mise run //apps/api:test
mise run //apps/api:test:integration
mise run //apps/api:verify
```

`:test` 运行常规测试。`:test:integration` 通过 Docker 启动隔离的数据库、Redis 和 Mailpit。`:verify` 检查 sqlc、格式和 lint，运行竞态测试并构建，持久化改动需另跑集成测试。

只需构建时，运行 `mise run //apps/api:build`，产物为 `apps/api/dist/heyblog-api`。
