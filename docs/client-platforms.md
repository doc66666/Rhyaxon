# 潮生多端客户端 · 第一阶段

[交互原型](prototypes/README.md)里的桌面工作台、手机导航和服务器查询现在共用同一套任务与设备记录。桌面通过本机浏览器打开，服务器可以在终端查询。手机布局已接入工作台，Android 独立应用和手机配对传输仍待接入。

## 构建与启动

在仓库根目录使用 Go 1.25 及以上版本、Node.js 和 npm。构建过程先生成网页，再将注册页、工作台和双灯塔图标打进程序。发布构建启用 `mesh,client`，开发版仍从仓库读取网页，保留原有启动参数和目录习惯。

```sh
npm ci
npm run build:clients
```

只构建单一目标可运行 `npm run build:clients -- linux-arm64`。输出位于 `.local/clients/`。将对应的程序复制到目标设备即可，网页无需另外部署。运行设备仍需 Git 和可用的模型配置，工程任务所需的工具链按任务准备。

| 平台 | 产物 | 本轮验证范围 |
| --- | --- | --- |
| Windows x64 | `windows-amd64/rhyaxon.exe` | 独立目录启动、配对、重启、桌面与手机尺寸浏览器联测 |
| Linux x64 | `linux-amd64/rhyaxon` | Windows 上交叉编译 |
| Linux ARM64 | `linux-arm64/rhyaxon` | Windows 上交叉编译 |
| Android | 手机浏览器布局 | Chromium 模拟触屏。尚无 APK 或真机接入 |

按[开发指南](development.md)设置 `RHYAX_BASE_URL`、`RHYAX_MODEL` 和服务所需的凭据，或使用已有本地模型的 `-llama` 和 `-gguf` 参数。启动云端模型可能产生费用。在 Windows 运行 `.\.local\clients\windows-amd64\rhyaxon.exe`。在 Linux 上为复制后的文件赋予执行权限，运行 `./rhyaxon`。默认从本机浏览器访问 `http://127.0.0.1:47831/`，按界面创建子网或加入已有设备。显式传入 `-node=` 可独立运行。

- 首次运行按当前操作系统用户保存身份、配对和历史。Windows 默认状态文件为 `%APPDATA%\Rhyaxon\state.json`，Linux 为 `$XDG_CONFIG_HOME/Rhyaxon/state.json` 或 `~/.config/Rhyaxon/state.json`。状态文件旁还包括设备身份与版本库，迁移时需要一并保留。
- 默认工作目录为用户主目录下的 `Rhyaxon/Workspace`。已有开发版不会自动迁移。可用 `-state` 指向原状态文件，用 `-workspace` 指向已有目录。多个进程应各用独立状态和端口。
- 工作台 HTTP 仅监听本机回环地址。无图形服务器首次注册可通过 SSH 本地转发访问服务器的回环端口。P2P 监听、地址发现和 Windows 授权按[组网说明](sparse-network.md)分别配置。测试构建不会安装防火墙规则。开发版授权绑定原程序路径。
- 手机调试在同机浏览器设备模拟器中进行。不要将工作台 HTTP 暴露到局域网。后续手机独立接入需要经配对和授权访问工作台能力。

## 服务器查询

在运行节点的同一台机器上另开终端。以下命令使用本机工作台端口，可追加 `-port` 或 `-json`。查询无需模型凭据，不开启另一个节点。

```sh
./rhyaxon status
./rhyaxon tasks -json
./rhyaxon logs -port 47831
```

`status` 显示设备、操作系统、处理器架构、空闲执行位与连接数。已配对数量可以大于保持连接的数量。首次注册前可查到本机入口。

`tasks` 汇总本机任务、授权可见的计划、蜂群与跨子网协作。跨子网父任务已包含的本地子计划只显示一次。`logs` 给出最近 30 条任务最新状态和本机定时结果摘要。它不提供逐事件审计历史。两者都不展示对话、模型输入、文件内容或授权凭证。

## 设备拓扑

桌面选择「网络拓扑」，手机选择「设备」。图上每页保留本机和最多四台已配对设备，切换「我的子网」与「用户网络」可以分别查看。设备按标识排序，状态刷新不改变当前选中的设备。显示的司南是新任务的默认选择，已有任务的归属以任务流程为准。

- 实线表示本机当前持有连接，虚线表示最近观测为可连接。待探测、观测过期和暂不可达的设备保留在图上，不画连接。图中只呈现本机观察到的关系。
- 点选设备后，底部显示逻辑核数、空闲执行位和连接状态。点击设备名称展开已获准查看的工具、标签和外设。未共享的指标显示为「—」。机型图标依据操作系统与设备角色选择。
- 「查看交接」只读。已授权的自有设备会显示「进入设备」。设备页沿用工作台已有的观测与权限，翻页和选中设备不主动请求全网刷新。

## 手机操作

底部依次为设备、对话、任务、通知和更多。选择已授权设备后可进入该设备的工作台，交接视图保持只读。通知中的定时结果可引用到原设备继续执行。切换视图保留当前对话草稿。文件传输、成果、群体记忆和日程从「更多」进入。

## 离线回归

在有 Chrome 的 Windows 开发机运行以下命令。模型使用本机替身，屏幕使用浏览器合成画面。

```sh
npm run test:clients
npm run test:ui
go test -race -tags mesh,client -run '^Test(InstalledClientPaths|ClientConsole|LocalConsole|EnrollmentScope|StationDiscoveryAfterPortChange)' ./cmd/rhyax
```

单独运行六节点拓扑回归时，先构建本机版本，再执行 `node scripts/station-eval.mjs --client --topology`。[拓扑测试](../scripts/topology-eval.mjs)会通过本机回环配对六个进程，在四种窗口尺寸下检查布局、切页、授权撤回和草稿。名称与角色为测试设定。

[独立程序测试](../scripts/client-eval.mjs)使用隔离的用户配置和两个不同的启动目录，验证注册、重启、端口、同源限制、三种手机宽度及切回桌面时的草稿。[多进程联测](../scripts/station-eval.mjs)使用本机多进程和真实 TLS 配对，检查通知来源、引用的执行记录、目标设备及授权。移动端真机、跨物理设备网络和长时间运行需要单独验证。
