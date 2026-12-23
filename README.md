<p align="center">
  <img src="./apps/web/public/favicon.svg" width="80" height="80" alt="">
</p>

<h1 align="center">HeyBlog</h1>

<p align="center">HeyBlog 是一个独立博客目录。你可以按主题浏览，也可以顺着友链发现更多博主。</p>

<p align="center">
  <a href="https://github.com/heyblog/web/actions/workflows/ci.yaml"><img src="https://github.com/heyblog/web/actions/workflows/ci.yaml/badge.svg?branch=main" alt="main 分支 CI 状态"></a>
  <a href="https://github.com/heyblog/web"><img src="https://img.shields.io/github/stars/heyblog/web?style=flat" alt="GitHub Stars"></a>
  <a href="./LICENSE"><img src="https://img.shields.io/github/license/heyblog/web?style=flat" alt="代码许可证 AGPL-3.0"></a>
</p>

<p align="center">
  <a href="https://www.heyblog.net/">访问官网</a> ·
  <a href="https://www.heyblog.net/site">博客列表</a> ·
  <a href="https://www.heyblog.net/graph">友链图谱</a><br>
  <a href="https://www.heyblog.net/site/submissions/new">提交博客</a> ·
  <a href="https://github.com/heyblog/web/issues">问题反馈</a>
</p>

## 项目介绍

HeyBlog 收录独立博客，整理站点资料、订阅源和友链关系。博主可以提交自己的博客，也可以认领已收录的站点并更新资料。

这个仓库包含 HeyBlog 网站、后端服务、后台任务和共享工具。你可以在本地运行网站，用演示数据浏览博客列表和友链图谱。

## 快速开始

安装 [mise](https://mise.jdx.dev/) 和带 Compose 的 Docker。启动 Docker，进入刚克隆的仓库根目录，执行以下命令：

```bash
mise install --locked
mise run setup
cp .env.development.example .env.development
docker compose -f infra/docker/docker-compose.env.yaml up -d --wait
mise run //:app:dev
```

打开 [HeyBlog 本地首页](http://127.0.0.1:10101)。首次启动时，API 会自动创建数据库表。

**可选：导入演示数据。** 等 API 启动完成后，在另一个终端执行：

```bash
mise run //apps/api:seed:demo
```

刷新[博客列表](http://127.0.0.1:10101/site)或[友链图谱](http://127.0.0.1:10101/graph)即可查看示例。单独启动模块、修改配置和停止服务的方法见[本地开发指南](./CONTRIBUTING.md#本地开发)。

## 项目架构

浏览器通过 Web 访问 API。Worker 从 API 领取任务，经 Edge 访问外部博客，再把结果交回 API。

```mermaid
flowchart TD
    Browser["浏览器"] --> Web["Web"]
    Web --> API["API"]
    Worker["Worker"] -->|领取任务、上报结果| API
    Worker -->|发起请求| Edge["Edge"]
    Edge --> Blog["外部博客"]
    API --> DB[("PostgreSQL + AGE")]
    API --> Cache[("Redis")]
```

| 模块 | 技术栈 | 职责 |
| --- | --- | --- |
| Web | Astro、Svelte | 页面渲染与交互 |
| API | Go、Gin、Huma | 业务逻辑、权限与数据读写 |
| Worker | Go | 调度与执行后台任务 |
| Edge | TypeScript、Hono | 在 Cloudflare 或 EdgeOne 上执行单次请求 |

## 目录结构

```text
.
├── apps/
│   ├── web/               # 网站前端
│   ├── api/               # 后端服务
│   ├── worker/            # 后台任务
│   └── edge/              # 边缘请求
├── packages/
│   ├── go/
│   │   ├── edgerequest/   # 请求库
│   │   └── taskprotocol/  # 任务协议
│   └── node/
│       └── configs/       # 工具配置
├── contents/              # 网站内容
├── infra/                 # 基础设施
├── mise/                  # 开发任务
└── scripts/               # 仓库脚本
```

**应用** · [Web](./apps/web/README.md) · [API](./apps/api/README.md) · [Worker](./apps/worker/README.md) · [Edge](./apps/edge/README.md)

**共享包** · [edgerequest](./packages/go/edgerequest/README.md) · [taskprotocol](./packages/go/taskprotocol/README.md) · [@heyblog/configs](./packages/node/configs/README.md)

## 参与贡献

欢迎在 [Issues](https://github.com/heyblog/web/issues) 报告问题或提出建议。提交代码或文档前，请阅读[贡献指南](./CONTRIBUTING.md)。

## 开源许可

源代码采用 [GNU AGPL v3.0](./LICENSE)。网站内容的许可见[版权声明](https://www.heyblog.net/copyright)，第三方资源遵循各自的许可。
