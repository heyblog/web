# 站点分享图字体

[HeyBlog Web](../../../README.md) 在服务端生成 Open Graph 分享图，使用这里的字体显示中文和拉丁文字。浏览器渲染网页时无需下载这两份字体。

## 字体与许可

| 文件 | 字重 |
| --- | --- |
| [NotoSansSC-Regular.otf](./NotoSansSC-Regular.otf) | 常规（400） |
| [NotoSansSC-Bold.otf](./NotoSansSC-Bold.otf) | 粗体（700） |

两份文件均来自 [Noto CJK Sans 2.004 的简体中文子集](https://github.com/notofonts/noto-cjk/tree/Sans2.004/Sans/SubsetOTF/SC)，保留上游原文件。许可见 [SIL Open Font License 1.1](../../../public/licenses/noto-sans-sc.txt)。

## 渲染与更新

[资源加载模块](../../application/site-og/site-og.assets.server.ts)通过 `?url&inline` 把字体和 resvg 的 WebAssembly 文件嵌入服务端构建产物。

```text
站点资料 → SVG 模板 → resvg + 字体 → PNG 分享图
```

更换字体时，同步核对文件名、导入路径、[模板](../../application/site-og/site-og.template.ts)的字体设置、上游版本和许可文件。字体或版式变动后，递增[分享图元数据](../../application/site-og/site-og.metadata.server.ts)中的 `templateVersion`，让分享图地址随之更新。

## 验证

从仓库根目录运行：

```bash
mise run //apps/web:test
```

[渲染测试](../../../tests/site-og.renderer.test.ts)使用实际字体生成 1200 × 630 像素的 PNG，检查图片尺寸、不同站点的图像差异和二维码可读性。
