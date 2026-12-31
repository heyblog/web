# HeyBlog Web

HeyBlog 的网站前端。Astro 负责路由、服务端渲染和静态内容，Svelte 负责筛选列表、浏览图谱等交互。业务数据来自 [Go API](../api/README.md)。

## 本地开发

先按[开发环境指南](../../CONTRIBUTING.md#开发环境)安装依赖并准备 `.env.development`。调试登录、博客列表或站点申请时，先[启动依赖和 API](../api/README.md#本地开发)，再从仓库根目录单独启动 Web。

```bash
mise run //apps/web:dev
```

一个 Node 进程同时启动[网站](http://127.0.0.1:10101)和[登录页](http://127.0.0.1:10001/login)。开发、预览和生产构建共用这两个端口。如果需要带有分类和友链的站点，可导入[演示数据](../api/testdata/demo/README.md)。

### 服务端配置

[配置入口](./src/config.server.ts)在开发、预览和生产服务启动时检查以下变量。构建无需运行时凭据。

| 环境变量 | 用途 |
| --- | --- |
| `WEB_API_BASE_URL` | 网站 API 源地址，本地为 `http://127.0.0.1:10106` |
| `AUTH_API_BASE_URL` | 认证 API 源地址，本地为 `http://127.0.0.1:10006` |
| `API_AUTH_WEB_TOKEN` | 登录站的服务令牌，须与认证 API 配置一致，且与网站令牌不同 |
| `API_WEB_TOKEN` | Web 访问 API 的服务令牌，两端须一致 |
| `GITHUB_TOKEN` | 可选，供服务端请求 GitHub 接口 |

### 登录和会话

生产环境将 `auth.heyblog.net` 转发到 10001，将 `www.heyblog.net` 转发到 10101，代理应保留对应的 Host。两个端口都提供 `/healthz`。登录、注册、邮箱验证、找回和重置密码由登录站处理。原网站的这些页面会跳转到登录站。资料确认、账号安全、第三方绑定、换绑邮箱和站点认领仍在网站完成。

两个站点各自持有仅限本机名的会话 Cookie。访问登录页时，已有的网站会话可以恢复登录站会话。登录成功后，网站用一次性授权码和服务端保存于 HttpOnly Cookie 的校验值建立自己的会话。退出会撤销关联会话。授权码、回调查询参数和 Cookie 都不应写入日志。

GitHub 和 BlogsClub 的回调均配置为 `https://auth.heyblog.net/auth/{provider}/callback`。登录在登录站完成，绑定、换绑邮箱和认领回调由登录站转回网站同一路径，原页面和弹窗通过同源通道确认结果。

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

本机运行独立构建时，使用 `http://127.0.0.1:10101` 访问后台。请保持地址栏中的主机名和端口与监听入口一致。
