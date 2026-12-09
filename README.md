# HeyBlog

HeyBlog 是一个收集、整理并链接个人博客站点的工作区。后端由 Go API 负责业务、数据库与权限，前端由 Astro 和 Svelte 提供服务端渲染页面与交互界面。

## 工作区

- `apps/api`：Gin API、PostgreSQL/AGE 数据库迁移、sqlc 查询和 Redis 接入。
- `apps/web`：Astro SSR 前端和 Svelte 交互组件。
- `apps/worker`：通过内部 HTTP 调度和执行任务，不连接数据库。
- `apps/edge`：Cloudflare 和 EdgeOne 单跳请求执行器。
- `packages/go`：共享请求库与 API 拥有的任务协议。
- `packages/node/configs`：共享 Node.js 工具配置。
- `infra`：开发依赖和部署基础设施。

## 快速开始

准备好 [mise](https://mise.jdx.dev/) 和 Docker Compose 后执行：

```bash
mise install --locked go golangci-lint node pnpm
mise run setup
cp .env.development.example .env.development
cp apps/api/config/conf.development.example.yaml apps/api/config/conf.yaml
docker compose -f infra/docker/docker-compose.env.yaml up -d --wait
```

分别启动 API、Web 和 worker：

```bash
mise run //apps/api:dev
mise run //apps/web:dev
mise run //apps/worker:dev
```

开发依赖的启停由开发者直接使用 Docker Compose 管理；如果本机 Docker 需要提权，在上述
Docker 命令前使用 `sudo --`，不要以 root 身份运行 mise。

Web 默认访问 `http://127.0.0.1:10101`。浏览器数据请求通过 Web 同源 `/api/*` 端点转发，
不直接访问 Go API。API 就绪检查为
`http://127.0.0.1:10201/health/ready`，请求必须携带
`Authorization: Bearer <API_HEALTHCHECK_TOKEN>`。
开发邮件由 Mailpit 捕获，可在 `http://127.0.0.1:8025` 查看验证码和密码重置链接。
OAuth 公开回调统一使用 `/auth/{provider}/callback`。本地应用后台应配置为：

- GitHub：`http://127.0.0.1:10101/auth/github/callback`
- BlogsClub：`http://127.0.0.1:10101/auth/blogsclub/callback`

升级后需同步更新已有 GitHub OAuth App 的 callback URL。Web 收到回调后转发给私有 API 的
`/api/web/auth/{provider}/callback`。

## 管理中心

拥有对应模块权限的管理员可从个人工作区进入管理中心。站点管理支持按名称、域名、站点 ID
与收录状态检索全部站点，并从现有申请审核流程发起更新、移除或恢复，保留完整的审核记录。
生命周期操作不会直接改写数据库；“移除”采用可恢复的归档语义，不会物理删除站点。

系统管理员还可在管理首页查看部署状态，包括 Web/API/Worker commit、Worker 心跳、PostgreSQL
连接状态与最近一次已验证的异地备份时间、API 启动时间及应用级健康状态。数据库备份时间由运维人员
在异地备份完成下载、校验并确认可读后记录；应用内导出不会自动把文件生成时间当作已验证备份。
该状态来自服务探针、Redis 检查和 Worker 心跳，不向 Web/API 暴露 Docker socket。

开发环境准备、数据库变更和提交要求参见 [贡献指南](./CONTRIBUTING.md)。
任务配置、升级步骤和平台验收参见 [worker 操作说明](./apps/worker/README.md)及
[Edge 操作说明](./apps/edge/README.md)。

## 数据库备份与恢复

系统管理员可在“数据备份”页面导出备份。导入时，浏览器将文件分块上传到私有 COS，API 下载并校验后再检查文件；恢复需要管理员确认。Web/API 只转发操作请求，不转发备份文件上传数据。COS 未配置时仍可导出。
