![Rhyaxon · 潮生 — Every device a peer. Every user a network.](./assets/tide.svg)

<p align="center">
  <strong>简体中文</strong>　/　<a href="./README.en.md">English</a>　 · 　<a href="./docs/README.md">文档导航</a>　 · 　<a href="https://github.com/doc66666/Rhyaxon/tree/main">源码</a>　 · 　<a href="https://github.com/doc66666/Rhyaxon/issues">参与讨论</a>
</p>

**Rhyaxon · 潮生** 是面向智能体的双层 P2P 网络。把电脑、服务器和其他设备组成自己的子网，再按需与别人的子网协作。当前工作台支持本机常驻对话和已配对设备间的任务协作。

**[下载潮生 0.8.1](https://github.com/doc66666/Rhyaxon/releases/tag/v0.8.1)**　·　[Windows x64](https://github.com/doc66666/Rhyaxon/releases/download/v0.8.1/Rhyaxon-Setup-x64.exe)　·　[Linux](https://github.com/doc66666/Rhyaxon/blob/b5552bf301129f6c3838d8245f444aa930983fcf/docs/linux.md)　·　[Android](./docs/android.md)　·　[独立灯塔](./deploy/lighthouse/README.md)　·　[版本说明与已知问题](./docs/release-0.8.1.md)

[多端工作台交互原型](./docs/prototypes/)可离线体验桌面端、Android 管理台和 Linux Server 终端。三个视图共用演示数据。

[12 月 26–27 日实机联测与复盘](./docs/field-1226/README.md)记录了红米与 Windows 接续、群体记忆对照、校园网及双热点直连、四机工程的三次接续与独立验收。附可复算的脱敏数据。

## 做到一半，改了需求

播客编辑把字幕的合句间隔从 400 毫秒改成 250 毫秒时，检索节点已经接单。这次计划由发起设备担任**司南**。它让字幕和检索重新执行，保留时间轴、逐词稿和章节。首版交付后，编辑又要加一个复听工具。司南沿原图增加 4 步，保留了原来的 9 个文件。

[看完整的 11 步任务图](./docs/sinan-studio.md)　·　[看节点失联后如何接手](./docs/sinan-reassignment.md)　·　[查联调记录与数据](./docs/README.md)

这项播客实验使用一台 Windows 主机上的多个独立身份和 TLS 回环连接。异网实机结果见[现场记录](./docs/field-1226/README.md)。

## 启动工作台

Windows 首次启动时，输入灯塔公网 IP 和灯塔邀请码，配置模型 API。创建并命名子网，或用同一灯塔的子网邀请码加入。为设备命名后，检查 AI 生成的能力档案即可进入工作台。两种邀请码均可在 24 小时内供多台设备重复使用，登记成功后自动重连。详见[独立 Linux 灯塔与客户端入网指南](./deploy/lighthouse/README.md)。源码运行参见[开发指南](./docs/development.md)。

## 两层发现与授权范围

![个人设备组成子网，两个用户通过各自子网交换获准分享的内容](./assets/discovery.svg)

**子网内**　同一用户的可执行设备配对后可参与文本、工程与蜂群任务。Android 端可通信和查看任务，不参与执行。

**子网间**　在「用户网络」用联系码、二维码或同灯塔公开名片添加联系人，可通过私聊发起委托。部分环境存在单向发现和联系码失败，跨子网自动切换入口、在线状态及对方能力汇总仍在完善。[查看已知问题与跟进记录](./docs/release-0.8.1.md)。

## 参与开发

[总体架构](./docs/architecture.md)　·　[分支与交接](./CONTRIBUTING.md)　·　[四人计划](./docs/plan/README.md)　·　[项目进度](https://github.com/doc66666/Rhyaxon/issues/1)　·　[接口协调](https://github.com/doc66666/Rhyaxon/issues/6)　·　[品牌标志](./assets/rhyaxon.svg)

---

<p align="center"><em>各自成网，相连成潮。</em></p>
