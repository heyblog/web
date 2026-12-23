# @heyblog/configs

HeyBlog 的内部 Node.js 配置包，为仓库根目录、Web 和 Edge 提供通用 ESLint 和 Prettier 规则。各模块自行配置框架插件和解析器。

## 接入

按[开发环境指南](../../../CONTRIBUTING.md#开发环境)安装依赖。工作区模块通过 `workspace:*` 引用本包，示例见 [Web 的依赖声明](../../../apps/web/package.json)。

[package.json](./package.json) 提供两个导入路径：

| 入口 | 导出 |
| --- | --- |
| `@heyblog/configs/shared/eslint` | `createModuleEslintConfig` 函数，返回 ESLint 配置数组 |
| `@heyblog/configs/shared/prettier` | 默认导出通用 Prettier 配置对象 |

## 使用示例

### ESLint

在模块的 `eslint.config.ts` 中调用[配置工厂](./shared/eslint.ts)。`import.meta.dirname` 指向该配置文件所在目录。

```ts
import { createModuleEslintConfig } from '@heyblog/configs/shared/eslint';

export default createModuleEslintConfig({
  moduleDir: import.meta.dirname,
  runtime: 'web',
  typeAware: true,
});
```

### Prettier

在模块的 `prettier.config.ts` 中扩展[基础配置](./shared/prettier.ts)。以下示例适用于已安装 Astro 和 Svelte 格式化插件的 [Web](../../../apps/web/prettier.config.ts)。

```ts
import sharedPrettierConfig from '@heyblog/configs/shared/prettier';

export default {
  ...sharedPrettierConfig,
  plugins: ['prettier-plugin-astro', 'prettier-plugin-svelte'],
};
```

## 配置选项

| ESLint 选项 | 用途 |
| --- | --- |
| `moduleDir` | 指定模块根目录，供 TypeScript 解析器使用 |
| `runtime` | 选择 `node`、`web` 或 `worker` 的全局变量，默认 `node` |
| `typeAware` | 启用需要类型信息的规则 |
| `testPatterns` | 自定义测试文件匹配方式 |
| `additionalExtensions` | 添加不带点号的扩展名 |
| `additionalConfigs` | 组合框架插件、解析器等额外配置 |

处理 Astro 或 Svelte 文件时，除扩展名外还须接入相应解析器。可对照 [Web](../../../apps/web/eslint.config.ts) 和 [Edge](../../../apps/edge/eslint.config.ts) 的配置。共享规则直接导入的依赖在仓库根目录声明，模块专用插件由使用方声明。

## 验证

在仓库根目录执行格式、lint 和 TypeScript 类型检查。

```bash
mise run //packages/node/configs:verify
```

修改共享规则或导出时，同步检查使用方，并按[贡献指南](../../../CONTRIBUTING.md#检查与测试)运行 `mise run verify`。
