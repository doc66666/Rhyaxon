![Rhyaxon · 潮生 — Every device a peer. Every user a network.](./assets/tide.svg)

<p align="center">
  <a href="https://github.com/MF33006"><img src="https://avatars.githubusercontent.com/u/199740062?v=4&amp;s=96" width="44" height="44" alt="@MF33006" title="@MF33006"></a>
  <a href="https://github.com/GroocyX"><img src="https://avatars.githubusercontent.com/u/219960574?v=4&amp;s=96" width="44" height="44" alt="@GroocyX" title="@GroocyX"></a>
  <a href="https://github.com/BlueSkyCrane"><img src="https://avatars.githubusercontent.com/u/331922003?v=4&amp;s=96" width="44" height="44" alt="@BlueSkyCrane" title="@BlueSkyCrane"></a>
  <a href="https://github.com/doc66666"><img src="https://avatars.githubusercontent.com/u/183045643?v=4&amp;s=96" width="44" height="44" alt="@doc66666" title="@doc66666"></a>
</p>

<p align="center">
  <strong>简体中文</strong>　/　<a href="./README.en.md">English</a>　 · 　<a href="./docs/README.md">文档导航</a>　 · 　<a href="https://github.com/doc66666/Rhyaxon/tree/main">源码</a>　 · 　<a href="https://github.com/doc66666/Rhyaxon/issues">参与讨论</a>
</p>

**Rhyaxon · 潮生** 是面向智能体的双层 P2P 网络。把电脑、服务器和其他设备组成自己的子网，再按需与别人的子网协作。当前工作台支持本机常驻对话和已配对设备间的任务协作。

**[下载 Windows x64 安装包](https://github.com/doc66666/Rhyaxon/releases/latest/download/Rhyaxon-Setup-x64.exe)**　·　[版本说明与校验文件](https://github.com/doc66666/Rhyaxon/releases/latest)　·　[首次入网与设备协作](./docs/client-access.md)

[多端工作台交互原型](./docs/prototypes/)可离线体验桌面端、Android 管理台和 Linux Server 终端。三个视图共用演示数据。

[12 月 26–27 日实机联测与复盘](./docs/field-1226/README.md)记录了红米与 Windows 接续、群体记忆对照、校园网及双热点直连、四机工程的三次接续与独立验收。附可复算的脱敏数据。

## 做到一半，改了需求

播客编辑把字幕的合句间隔从 400 毫秒改成 250 毫秒时，检索节点已经接单。这次计划由发起设备担任**司南**。它让字幕和检索重新执行，保留时间轴、逐词稿和章节。首版交付后，编辑又要加一个复听工具。司南沿原图增加 4 步，保留了原来的 9 个文件。

[看完整的 11 步任务图](./docs/sinan-studio.md)　·　[看节点失联后如何接手](./docs/sinan-reassignment.md)　·　[查联调记录与数据](./docs/README.md)

这项播客实验使用一台 Windows 主机上的多个独立身份和 TLS 回环连接。异网实机结果见[现场记录](./docs/field-1226/README.md)。

## 启动工作台

双击安装包后从桌面打开潮生。已有设备可继续使用原档案，模型服务在「模型与 API」设置。源码运行参见[开发指南](./docs/development.md)。

## 两层发现与授权范围

![个人设备组成子网，两个用户通过各自子网交换获准分享的内容](./assets/discovery.svg)

**子网内**　同一用户配对后的设备自动参与分工，可连续执行文本、工程与蜂群任务。

**子网间**　其他用户在聊天里按任务接收邀请，同意后参与该任务。公网会合与中继、手机浏览器管理台已可联调。手机不提供远程键鼠。

## 参与开发

[总体架构](./docs/architecture.md)　·　[分支与交接](./CONTRIBUTING.md)　·　[四人计划](./docs/plan/README.md)　·　[项目进度](https://github.com/doc66666/Rhyaxon/issues/1)　·　[接口协调](https://github.com/doc66666/Rhyaxon/issues/6)　·　[品牌标志](./assets/rhyaxon.svg)

---

<p align="center"><em>各自成网，相连成潮。</em></p>
