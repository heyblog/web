# HeyBlog Web

HeyBlog 的网站前端。Astro 负责路由、服务端渲染和静态内容，Svelte 负责筛选列表、浏览图谱等交互。业务数据来自 [Go API](../api/README.md)。

## 本地开发

先按[开发环境指南](../../CONTRIBUTING.md#开发环境)安装依赖并准备 `.env.development`。调试登录、博客列表或站点申请时，先[启动依赖和 API](../api/README.md#本地开发)，再从仓库根目录单独启动 Web。

```bash
mise run //apps/web:dev
```

打开 [本地首页](http://127.0.0.1:10101)。如果需要带有分类和友链的站点，可导入[演示数据](../api/testdata/demo/README.md)。

### 服务端配置

[配置入口](./src/config.server.ts)在开发和预览启动时检查以下变量。构建无需运行时凭据。

| 环境变量 | 用途 |
| --- | --- |
| `WEB_API_BASE_URL` | API 源地址，默认 `http://127.0.0.1:10201`，不带接口路径 |
| `API_WEB_TOKEN` | Web 访问 API 的服务令牌，两端须一致 |
| `GITHUB_TOKEN` | 可选，供服务端请求 GitHub 接口 |

## 目录结构

```text
apps/web/
├── src/
│   ├── pages/          # 页面与同源接口
│   ├── layouts/        # 页面布局
│   ├── components/     # Astro 与 Svelte 组件
│   ├── application/    # 页面流程与交互状态
│   ├── api/            # HTTP 客户端与数据类型
│   ├── integrations/   # 外部数据与构建信息
│   ├── assets/         # 构建时处理的资源
│   └── styles/         # 全局样式
├── public/             # 可直接访问的静态资源
└── tests/              # Node.js 测试
```

## 页面如何获取数据

以[博客列表](./src/pages/site/index.astro)为例。首次访问时，Astro 在服务端获取列表和筛选选项，返回可直接浏览的 HTML。用户调整筛选条件时，Svelte 通过 Web 的同源接口更新列表。

```mermaid
flowchart TD
    Browser["浏览器"] -->|首次访问| Astro["Astro 页面"]
    Browser -->|交互筛选| Route["Web 同源接口"]
    Astro -->|列表和选项| API["Go API"]
    Route -->|列表| API
```

- **首屏数据**：从[服务端查询](./src/api/sites/site-directory.server.ts)查看列表与筛选选项的请求。
- **交互请求**：[浏览器客户端](./src/api/sites/site-directory.browser.ts)访问 `/api/web/public/site-directory`。[同源路由](./src/pages/api/web/public/site-directory.ts)只转发允许的参数到 API 的 `/api/web/public/sites`。
- **运行环境**：用 `.server.ts` 和 `.browser.ts` 区分两端代码。服务地址和令牌只在服务端使用。

### 网站内容与资源

导航、页脚和公开地址由[站点配置](./src/site.config.ts)管理。编辑项目博客或文档时，参阅[内容与成员资料](../../CONTRIBUTING.md#网站内容与成员资料)。调整站点分享图时，参阅[字体与渲染说明](./src/assets/site-og/README.md)。

## 测试与构建

在仓库根目录运行 `mise run //apps/web:verify`，依次执行 [Node.js 测试](./tests/)、静态检查和构建。只运行测试用 `mise run //apps/web:test`，只检查格式、lint 和类型用 `mise run //apps/web:check`。

预览构建结果时，先构建，再启动预览服务。

```bash
mise run //apps/web:build
mise run //apps/web:preview
```

在本机直接运行 Node 独立构建时，通过 `http://localhost:<实际端口>` 访问后台。使用 `127.0.0.1` 打开页面时，服务端会将请求来源识别为 `localhost`，提交表单可能因同源校验失败而返回 403。
