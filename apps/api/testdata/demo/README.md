# 本地演示数据

用 36 个虚构博客调试博客列表、站点详情和友链图谱。导入不会创建账号。所有站点均使用 `.test` 域名，不能用来验证实际抓取或站点所有权。

## 导入

1. 按[开发环境指南](../../../../CONTRIBUTING.md#开发环境)安装依赖并准备本地配置。
2. [启动应用](../../../../CONTRIBUTING.md#本地开发)，等待 API 完成数据库迁移。
3. 在仓库根目录另开终端，执行以下命令。

```bash
mise run //apps/api:seed:demo
```

也可直接执行 `sh apps/api/scripts/seed-demo.sh`。[脚本](../../scripts/seed-demo.sh)通过本机 Docker 的 Unix 套接字调用容器内的 `psql`，本机无需安装 PostgreSQL 客户端。

```text
heyblog-dev-env          # Compose 项目
└── postgres             # 数据库服务
    └── heyblog          # seed.sql 写入的数据库
```

脚本不启动服务，也不接受自定义数据库地址或远程 Docker 端点。数据定义见 [seed.sql](./seed.sql)。

## 查看结果

导入后打开[博客列表](http://127.0.0.1:10101/site)，查找 `blog-01.heyblog.test`（短 ID 为 `Demo00001`），再打开[友链图谱](http://127.0.0.1:10101/graph)查看站点之间的关系。

下表只统计新导入的演示数据。开发库已有的站点也可能出现在页面上。

| 项目 | 数据和可验证的场景 |
| --- | --- |
| 博客 | 共 36 个，32 个公开、2 个隐藏、2 个已移除。可检查长标题、子路径和地区限制的显示效果 |
| 订阅源 | 共 36 个，包含 RSS、Atom 和 JSON Feed。27 个站点有默认订阅源，9 个没有订阅源 |
| 站点资源 | 共 54 个地址，包括 36 个友链页面和 18 个站点地图 |
| 友链 | 共 68 条有向关系，其中 2 条指向未收录的站点 |
| 公开图谱 | 32 个节点、66 条有向边、6 组互链。`Demo00031` 和 `Demo00032` 是孤立节点 |

## 重复导入与冲突

> [!NOTE]
> 再次导入不会重置资料或计数。`LOCAL_DEMO` 来源标识匹配且关联了 36 条记录时，脚本跳过整批导入。

来源标识不匹配或关联数量异常时，保留标记并核对已有记录。首次导入遇到站点标识、域名或其他约束冲突时，整个事务会回滚，包括图谱写入。

## 修改与验证

修改脚本或 SQL 后，从仓库根目录运行以下检查。[集成测试](../../internal/integration/demo_seed_test.go)使用独立的 PostgreSQL 和 Apache AGE 容器环境，检查可见图谱、重复执行、冲突和回滚，不会改动开发数据库。

```bash
mise exec -- shellcheck apps/api/scripts/seed-demo.sh
mise --cd apps/api exec -- go test -count=1 -tags=integration ./internal/integration -run TestDemoSeed -v
```
