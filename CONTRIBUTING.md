# 贡献指南

[参与方式](#参与方式) · [开发环境](#开发环境) · [本地开发](#本地开发) · [开发规范](#开发规范) · [检查与测试](#检查与测试) · [提交与 Pull Request](#提交与-pull-request)

## 参与方式

- **报告问题或提建议**：先搜索[已有 Issue](https://github.com/heyblog/web/issues)。报告问题时附上环境、复现步骤、预期和实际结果。功能建议请说明使用场景。
- **修改代码或文档**：从 `main` 创建分支，完成相关检查后提交 Pull Request。
- **提交博客**：通过[网站提交入口](https://www.heyblog.net/site/submissions/new)申请收录。更新已收录的资料请使用站点详情页中的维护入口。
- **反馈隐私或安全问题**：请发邮件至 [contact@mail.heyblog.net](mailto:contact@mail.heyblog.net)，避免在公开 Issue 中披露细节。

## 开发环境

### 前置依赖

安装 [mise](https://mise.jdx.dev/)、Git 和带 Compose 的 Docker。mise 最低版本见 [mise.toml](./mise.toml) 的 `min_version`。先启动 Docker，再准备本地服务。

### 获取代码

没有仓库写入权限时，先 Fork 仓库，将下面的克隆地址换成自己 Fork 的地址。分支名按改动内容取名。

```bash
git clone https://github.com/heyblog/web.git
cd web
git switch -c docs/local-development
```

### 安装依赖

下文命令默认在仓库根目录执行。

```bash
mise install --locked
mise run setup
```

mise 按 [mise.lock](./mise.lock) 安装 Go、Node.js、pnpm 和检查工具。`setup` 安装项目依赖和 Git 钩子。后续只需更新依赖时，运行 `mise run install`。

### 环境配置

> [!IMPORTANT]
> 已有 `.env.development` 时请对照模板补齐缺少的变量，避免覆盖本地设置。模板默认值仅供本机开发。请勿提交实际配置、令牌或用户数据。

开发启动脚本按应用分发配置，只有 API 会收到签名主密钥。进程变量优先，缺少 `.env.development` 时使用[开发环境模板](./.env.development.example)。如需自定义设置，先复制模板。

```bash
cp .env.development.example .env.development
```

使用默认端口时可以直接[启动应用](#本地开发)。自定义环境时，按下表同步调整。

| 连接 | 配置 |
| --- | --- |
| API → PostgreSQL | `API_MIGRATION_DATABASE_URL` 使用迁移角色，`API_DATABASE_URL` 使用运行时角色 |
| API → Redis、Mailpit | `API_REDIS_URL` 和 `API_MAIL_SMTP_URL` 分别指向对应服务 |
| 主站 → API | `WEB_API_BASE_URL=http://127.0.0.1:10106`，两端共用 `API_WEB_TOKEN` |
| 认证站 → API | `AUTH_API_BASE_URL=http://127.0.0.1:10006`，两端共用 `API_AUTH_WEB_TOKEN`，必须与主站密钥不同 |
| Worker → API | `TASK_WORKER_API_URL=http://127.0.0.1:10206`，两端共用 `API_TASK_WORKER_TOKEN` |
| API 健康检查 | 单独设置 `API_HEALTHCHECK_TOKEN` |

如需自定义 API 监听端口或邮件传输方式，将 [API 配置示例](./apps/api/config/conf.development.example.yaml)复制为同目录下的 `conf.yaml` 并修改。省略该文件时使用开发模式和默认配置。

## 本地开发

### 启动与停止

联调 Edge 时需要支持 `req -addext` 的 OpenSSL。以下命令检查应用与网关的监听端口，启动并等待 PostgreSQL、Redis 和 Mailpit 就绪，然后启动本地 HTTPS 网关、两个执行器、API、Worker 和 Web。

```bash
mise run //:app:dev:full
```

默认只请求[演示站点](#演示数据)。首次启动后，按 [Edge 本地配对说明](./apps/edge/README.md#本地配对)分别启用两个平台。启动脚本保留已有连接。切换模式前按 Ctrl+C 停止整组应用。确认所有已启用计划都可以从本机访问公网后，才运行 `mise run //:app:dev:full:live`。保持端口和数据库不变即可复用配对。

只启动三个核心应用时，按下列步骤操作。数据库依赖 Apache AGE 扩展。使用[开发 Compose 配置](./infra/docker/docker-compose.env.yaml)启动包含该扩展的 PostgreSQL、Redis 和 Mailpit，等它们就绪后再启动三个应用。

```bash
docker compose -f infra/docker/docker-compose.env.yaml up -d --wait
mise run //:app:dev
```

按 Ctrl+C 停止前台应用。结束开发后，执行以下命令关闭依赖服务并保留数据卷。

```bash
docker compose -f infra/docker/docker-compose.env.yaml down
```

> [!TIP]
> Docker 需要提权时，只给 Docker 命令加上 `sudo --`，以普通用户运行 mise。遇到端口冲突时，检查 Compose 端口映射和对应服务的连接地址。

### 服务地址

只调试部分应用时，可以用下表中的命令替代 `mise run //:app:dev`。先启动开发依赖，再为每个应用打开独立终端。

| 服务 | 默认入口 | 单独启动 |
| --- | --- | --- |
| [API](./apps/api/README.md) | [Swagger UI](http://127.0.0.1:10206/swagger/) | `mise run //apps/api:dev` |
| [Web](./apps/web/README.md) | [主站](http://127.0.0.1:10101) 和[认证站](http://127.0.0.1:10001) | `mise run //apps/web:dev` |
| [Worker](./apps/worker/README.md) | [就绪检查](http://127.0.0.1:10301/health/ready) | `mise run //apps/worker:dev` |
| [API HTTPS](./apps/edge/README.md#本地配对) | `https://127.0.0.1:8443` | `mise run //apps/edge:dev` 同时启动下列两个执行器 |
| Cloudflare | `https://127.0.0.1:10401/v1/execute` | 随 API HTTPS 启动 |
| EdgeOne | `https://127.0.0.1:10406/v1/execute` | 随 API HTTPS 启动 |

API 进程还在 `127.0.0.1:10201` 提供对外接口和站点签名公钥。巡检、Edge 和 Worker 使用 `127.0.0.1:10206`。

分开启动时，先启动 Edge，看到三个 HTTPS 地址后再启动 API 和 Worker。重启 Edge 会更换开发证书，需要同时重启 API 和 Worker。

### 演示数据

第一次启动时，博客列表可能为空。等 API 完成数据库迁移，再从另一个终端导入虚构博客。

```bash
mise run //apps/api:seed:demo
```

打开[博客列表](http://127.0.0.1:10101/site)或[友链图谱](http://127.0.0.1:10101/graph)查看结果。重复导入不会重置已有编辑，详见[演示数据说明](./apps/api/testdata/demo/README.md)。

### 邮件与第三方登录

注册、找回密码等流程的邮件可在 [Mailpit](http://127.0.0.1:8025) 中查看。本地邮件测试无需配置云服务凭据。

测试第三方登录时，在 `.env.development` 中成对填写客户端 ID 和密钥，并在对应平台登记下表中的回调地址。修改配置后重启应用。

| 平台 | 环境变量 | Web 回调地址 |
| --- | --- | --- |
| GitHub | `API_GITHUB_CLIENT_ID`、`API_GITHUB_CLIENT_SECRET` | `http://127.0.0.1:10001/auth/github/callback` |
| BlogsClub | `API_BLOGSCLUB_CLIENT_ID`、`API_BLOGSCLUB_CLIENT_SECRET` | `http://127.0.0.1:10001/auth/blogsclub/callback` |

回调先到达认证站，由服务端交给认证 API 完成授权。生产环境将 `auth.web_base_url` 设为 `https://auth.heyblog.net`，并在第三方平台登记该域名下的对应回调地址。

## 开发规范

### 模块与依赖

先从[目录结构](./README.md#目录结构)找到对应模块，阅读模块 README 和适用的 [AGENTS.md](./AGENTS.md)。修改接口时，同步检查调用方、类型定义、文档和测试。

- **Node.js**：使用 pnpm 管理工作区依赖。模块专用依赖在该模块声明，多个模块共用的检查规则放入 [@heyblog/configs](./packages/node/configs/README.md)。
- **Go**：各模块分别维护 `go.mod`，由 [go.work](./go.work) 关联。根 `go.mod` 用于仓库工具。依赖和生成代码通过对应工具更新。
- **项目版本**：统一读取 `mise.toml` 的 `vars.project_version`。用 `mise run version:show` 查看版本，工作区内的 `package.json` 省略版本号。

### 依赖更新与安全修复

[Renovate](./renovate.json) 负责常规更新、锁文件维护和跨文件工具链版本同步。每周一北京时间 00:00 至 05:59 批量更新非主版本依赖，Go 工具链补丁可随时优先更新。常规主版本升级需先在「依赖更新控制台」审批。容器镜像固定摘要，外部 GitHub Actions 固定完整提交 SHA。

[Dependabot](./.github/dependabot.yaml) 只提交安全修复。维护者需在 GitHub 仓库设置中保留 Dependabot alerts 并启用 Dependabot security updates。配置中的周一调度不限制安全修复时间。npm、Go 和 GitHub Actions 各自合并兼容的补丁与次版本修复，主版本修复单独审核。两个机器人都不自动合并。

- 优先审核安全 PR。合并后等 Renovate 基于最新的 `main` 重新计算，再逐项核对重叠 PR。仅手动关闭已完全覆盖的 PR，保留批量 PR 中的其他更新。
- 间接依赖受上游版本约束时，保留告警并沿依赖链评估上游升级。npm 暂时无法升级时，可在 [pnpm 工作区配置](./pnpm-workspace.yaml) 中限定受影响范围并设置 `overrides`。用 pnpm 更新锁文件，验证兼容性并重跑扫描。上游修复后移除临时覆盖。
- npm 默认等待新版本发布满 7 天。紧急补丁需人工核对公告、来源和修复版本，审批后才能将精确的 `包名@版本` 加入 `minimumReleaseAgeExclude`。保留信任降级保护、安装脚本白名单和锁文件完整性检查。

### 配置管理

在各应用的配置入口读取并校验环境变量，向业务代码传入校验后的配置。新增变量时同步更新示例文件，服务令牌和内部地址只在服务端使用。YAML 文件统一使用 `.yaml` 后缀。

### 数据库开发

数据库源码位于 [API 数据库目录](./apps/api/internal/infrastructure/database/)。迁移使用 `migrator`，应用查询使用 `api_runtime`。开发服务无需数据库管理员连接。

1. 变更表结构时，在 `migrations/sql/` 新增按序编号的 Goose 迁移，提供 Up 和 Down 操作。补齐约束、索引、字段行内注释及 `COMMENT ON COLUMN`。
2. 查询写在 `queries/` 中。按需修改迁移或查询后，运行下列命令生成并检查 Go 代码。将源文件和对应的 `gen/` 变更一起提交。
3. 用集成测试覆盖实际读写、约束和回滚行为。测试通过 Docker 创建隔离环境。

```bash
mise run //apps/api:sqlc:generate
mise run //apps/api:sqlc:vet
mise run //apps/api:sqlc:diff
mise run //apps/api:test:integration
```

### 网站内容与成员资料

按 [Astro 内容定义](./apps/web/src/content.config.ts)填写 Markdown 或 MDX 文件开头的元数据。

| 目录 | 用途 | 必填字段 |
| --- | --- | --- |
| [contents/blogs](./contents/blogs/) | 项目博客 | `title`、`create_time`、`editors`、`category` |
| [contents/docs](./contents/docs/) | 项目文档 | `title`、`description`、`create_time`、`editors` |
| [contents/pages](./contents/pages/) | 独立页面 | `title` |

项目博客可选填 `description`。省略或留空时，首页、列表和文章页都不显示摘要。

保留文档首页 `contents/docs/index.md`。`editors` 中填写成员表里对应的 GitHub 用户名，大小写与成员 ID 一致。未跟踪的正文也会出现在本地预览中，提交前请确认新增文件已纳入 Git。

<details>
<summary>维护者：同步成员快照</summary>

在组织仓库的 [contents/members.json](https://github.com/heyblog/.github/blob/main/contents/members.json) 中维护成员资料。日常开发使用本仓库已提交的快照，无需手动同步。

成员资料变更合并后，维护者先更新本地组织仓库的 `main` 分支，再从本仓库根目录执行以下命令。将 `org_repo` 改为本地组织仓库的路径。

```bash
(
  set -e
  org_repo=/path/to/heyblog/.github
  commit=$(git -C "$org_repo" rev-parse --verify 'main^{commit}')
  blob=$(git -C "$org_repo" rev-parse --verify "$commit:contents/members.json")
  git -C "$org_repo" cat-file blob "$blob" > contents/members.json
  digest=$(sha256sum contents/members.json)
  printf 'commit=%s\nsha256=%s\n' "$commit" "${digest%% *}" > contents/members.ref
  mise run //apps/web:check
)
```

核对差异后，一起提交 `contents/members.json` 和 `contents/members.ref`，重启正在运行的 Web 开发服务器。若摘要校验失败，从同一次提交恢复这两个文件或重新导出，避免手动编辑快照。

</details>

## 检查与测试

用 `mise tasks ls --all` 查看任务。以 Web 为例，仓库根目录的 `mise run //apps/web:verify` 在 `apps/web` 内可简写为 `mise run :verify`。

| 改动范围 | 建议顺序 |
| --- | --- |
| 仅修改文档 | 检查链接、命令与渲染效果，运行 `git diff --check`。Edge 文档还需运行 `pnpm --dir apps/edge run format:check` |
| 单个模块 | 先运行相关测试，再执行该模块的 `:verify` |
| 共享配置、跨模块接口或多个应用 | 验证受影响模块，执行 `mise run verify` |
| 数据库、Redis、认证或并发 | 按影响范围补充 `mise run test:integration` 和 `mise run test:race` |
| Compose 或容器配置 | 运行 `mise run compose:check`，必要时运行 `mise run container:verify` |
| 依赖和安全 | 联网运行 `mise run security`、`mise run security:dev` 和 `mise run security:osv` |

提交代码前运行仓库检查，依次执行静态检查、常规测试和构建。

```bash
mise run verify
```

> [!NOTE]
> 需要竞态检测、集成测试、安全扫描和容器验证时，准备好 Docker 和网络连接，再运行 `mise run verify:full`。扩展检查包含 Edge 测试和构建。单独运行 `mise run container:verify` 可校验 Compose、构建并扫描三个镜像，同时检查 API 和 Worker 运行文件及 Web 的两个入口。

### 处理安全扫描结果

生产依赖扫描失败会阻断 Renovate 和 Dependabot 的 PR、推送到 `main` 的 CI 以及定时或手动扫描。人工 PR 的该项检查和所有开发依赖扫描仅告警。PR 仍需通过独立的依赖审查。

`mise run security:osv` 通过 Docker 联网扫描根目录的 `pnpm-lock.yaml` 和全部五个 `go.mod`。它独立于生产扫描，不加入离线验证或提交钩子。CI 和每周或手动触发的安全工作流将结果写入 GitHub Actions 运行摘要，仅告警，不创建 Issue 或 PR。

- 发现漏洞时，查看扫描日志中的公告和依赖路径，核对 Dependabot 告警与已有修复 PR。
- 未找到可扫描的依赖时，核对清单路径、格式和内容。扫描未完成时，检查 Docker、网络和失败步骤日志后重试。

OSV 只检查当前提交中的依赖。关闭 Renovate 的 OSV 检查后，此扫描无法在创建 PR 前过滤恶意版本。

## 提交与 Pull Request

每次提交聚焦一个目的。用 `git diff --cached` 核对暂存内容。提交钩子会格式化支持的暂存文件、检查依赖变更并校验提交标题。

标题遵循 Conventional Commits，最多 72 个字符。例如：

```text
feat(api): add site search filters
fix(web): preserve the selected category
docs: explain local demo data
```

向 `main` 提交 Pull Request 时，请说明：

1. 哪个场景存在什么问题，修改后会发生什么变化。
2. 涉及哪些模块。界面改动可在 PR 描述中附上截图。
3. 运行了哪些检查，结果如何。未能运行的检查请说明原因。

> [!IMPORTANT]
> 严禁将仅用于说明本次 PR 的文档、截图、录屏等辅助材料提交到代码仓库。请将相关附件直接上传到 PR 的描述框中。

提交后查看 `CI gate`、CodeQL 和 `dependency-review`。如果检查失败，先查看对应任务的日志，修复后重跑受影响的检查。

## 按影响范围发布

`main` 推送通过 CI 后，[Release](./.github/workflows/release.yaml) 分别比较容器、Cloudflare Workers 和 EdgeOne Makers 上次成功发布的源码与本次 CI 的提交。运行摘要列出每个目标的基线、发布或跳过原因和结果。仅验证、跳过发布或线上检查失败都不会更新对应基线。容器使用源码 SHA 标签，只有当前 `main` 可以更新 `latest` 或部署 Edge。

手动验证或重试时，在 Actions 中选择 **Release** 和 `main`，填写成功的 `main` CI Run ID。`auto` 按变更选择目标，`all` 选择全部，`container` 构建三个镜像，`edge` 选择两个执行器，`cf` 或 `eo` 只选择一个平台。默认仅验证。确认需要发布时再勾选发布选项。

Cloudflare 使用 Secrets `CLOUDFLARE_ACCOUNT_ID`、`CLOUDFLARE_API_TOKEN` 和变量 `CLOUDFLARE_WORKER_NAME`。Makers 使用 Secret `MAKERS_API_TOKEN` 和变量 `MAKERS_PROJECT_ID`、`MAKERS_PROJECT_NAME`，自动部署只更新已有项目。两个平台共用变量 `EDGE_JWKS_URL`。可用 `CLOUDFLARE_SMOKE_URL` 和 `MAKERS_SMOKE_URL` 覆盖[工作流](./.github/workflows/edge.yaml)中的默认检查地址，填写以 `/v1/execute` 结尾的完整 HTTPS URL。发布后最多检查四次，重试检查不会重复上传。
