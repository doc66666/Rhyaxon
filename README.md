![Rhyaxon · 潮生 — Every device a peer. Every user a network.](./assets/tide.svg)

<p align="center">
  <strong>简体中文</strong>　/　<a href="./README.en.md">English</a>　 · 　<a href="./docs/README.md">文档导航</a>　 · 　<a href="https://github.com/doc66666/Rhyaxon/tree/source">源码</a>　 · 　<a href="https://github.com/doc66666/Rhyaxon/issues">参与讨论</a>
</p>

**Rhyaxon · 潮生** 是面向智能体的双层 P2P 网络。把电脑、服务器和其他设备组成自己的子网，再按需与别人的子网协作。当前工作台支持本机常驻对话和已配对设备间的任务协作。

> 这里是公开文档。运行工作台请先获取 [source 源码](https://github.com/doc66666/Rhyaxon/tree/source)。

## 做到一半，改了需求

播客编辑把字幕的合句间隔从 400 毫秒改成 250 毫秒时，检索节点已经接单。这次计划由发起设备担任**司南**。它让字幕和检索重新执行，保留时间轴、逐词稿和章节。首版交付后，编辑又要加一个复听工具。司南沿原图增加 4 步，保留了原来的 9 个文件。

[看完整的 11 步任务图](https://github.com/doc66666/Rhyaxon/blob/tests/docs/sinan-studio.md)　·　[看节点失联后如何接手](https://github.com/doc66666/Rhyaxon/blob/tests/docs/sinan-reassignment.md)　·　[查联调记录与数据](https://github.com/doc66666/Rhyaxon/blob/tests/docs/README.md)

这些结果来自联调版。多个节点使用独立身份，在同一台 Windows 主机上运行，通过 TLS 回环通信。真实异地网络仍待验证，源码快照与联调版的功能范围见[文档导航](./docs/README.md)。

## 启动工作台

在 Windows x64 上准备 Git、Node.js 和 npm。以 DeepSeek 为例，打开 PowerShell，运行以下命令。使用云端模型会产生 API 费用。

```powershell
git clone --branch source https://github.com/doc66666/Rhyaxon.git
cd Rhyaxon
.\configure-deepseek.ps1
.\dev.ps1 -Setup -DeepSeek
```

打开[本机工作台](http://127.0.0.1:47831/)，试着问「当前工作目录在哪里？」以后用 `.\dev.ps1 -DeepSeek` 启动。使用本地模型、OpenAI 兼容服务或调整权限，请看[开发指南](https://github.com/doc66666/Rhyaxon/blob/source/docs/development.md)。要让多台设备一起做任务，请看[司南操作指南](https://github.com/doc66666/Rhyaxon/blob/source/docs/sinan-plan.md)。

## 两层发现与授权范围

![个人设备组成子网，两个用户通过各自子网交换获准分享的内容](./assets/discovery.svg)

**子网内**　已配对设备可按授权展示能力、接收分工和交接成果。配对本身不授予文件读取权限。联调版支持在局域网内为已配对设备更新地址，组播默认关闭。

**子网间**　目标是让两位用户通过各自的网络发现彼此。比如请同事分析选中的几段日志，其余源码留在自己的工作站。公网发现与中继、手机管理台和远程键鼠仍在规划或验证中。

## 参与开发

[总体架构](./docs/architecture.md)　·　[分支与交接](./CONTRIBUTING.md)　·　[四人计划](./docs/plan/README.md)　·　[项目进度](https://github.com/doc66666/Rhyaxon/issues/1)　·　[接口协调](https://github.com/doc66666/Rhyaxon/issues/6)　·　[品牌标志](./assets/rhyaxon.svg)

---

<p align="center"><em>各自成网，相连成潮。</em></p>
