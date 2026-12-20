# 潮生工作台联调

`web/src/app.ts` 保留本机常驻对话和命令处理，`shell.ts` 负责导航、分屏、右侧设备栏与全局面板。`station.ts` 维护任务流、配对设备及授权，`studio.ts` 负责文件预览。运行 `npm run build` 生成浏览器资源。使用已有启动配置时，可加 `-Node 'lab/pc'` 开启设备网络。默认监听回环地址。

## 已接入

| 界面 | 来源 | 行为 |
| --- | --- | --- |
| 与本机对话、定时、待处理、任务成果 | `/api/state`、`/api/events`、`/api/command` | 常驻时间线保留草稿，待办跳回原消息、审批或异常步骤 |
| 我的子网、用户网络、设备资源 | `/api/flows` 和 `POST /api/station` | 使用配对目录内的身份区分设备。资源档案按授权展示，配对本身不给予读取权限 |
| 节点只读对话、任务流程 | `flow`、本机任务、有效的共享授权 | 按设备和任务联合定位。只显示双方可见的标记、批注、引导，可并排看两个节点对话 |
| [司南计划](sinan-plan.md) | `allowPlan`、`allowProject`、`plan`、`guidePlan`、`stopPlan` 和 `/api/flows` 中的 `plans` | 文本与工程分别授权。发起端可追加要求，查看受影响的下游、目标版本和交付版本。工程计划还可展开各轮沙箱集成结果 |
| 桌面、文件与授权 | `/api/station/frame`、`/api/station/file`、`receive`、`revoke` | 本机预览与对外共享分开。只读画面按需拉取。传输百分比只计浏览器与本机服务之间的字节，发放授权不代表对方已下载。页面保留最近 100 条传输状态 |
| 群体记忆 | 本机历史用量、清理建议、`capabilities` 和 `read` | 挂载资料集并提供 `learning.search` 时可检索本机资料和出处。本机检索结果不会自动共享 |

### 本机附件与成果

- `POST /api/attachments?root=…&name=…` 接受 `application/octet-stream`，单文件上限 64 MiB。上传到当前工作目录下的收件箱，返回相对路径。发送聊天或补充时携带 `attachmentRoot`，切换工作目录后拒绝错投。粘贴图片保留原有图片输入流程。文件与视频按本机路径交给任务。
- `GET /api/outputs/{id}` 只接受状态中 `deliveries` 对应的成果标识。记录文件工具成功写入或编辑的最新版本，最多保留 256 条。下载前核对当前工作目录与内容摘要。文件变化后旧链接失效。命令行生成的其他文件可手动选择预览。
- 文本预览支持 2 MiB 以内的 UTF-8，编辑后下载副本。网页只复制允许的静态元素，忽略脚本、样式与外部资源。媒体播放取决于浏览器支持的格式。传输协议暂未提供可信文件名，收件时根据文件头识别常用媒体。

## 留给协作模块的接口

在 [partners.ts](../web/src/partners.ts) 的 `collaboration()` 中接入适配器，未实现的方法保持缺省。读取方法返回当前已授权的快照。新消息、断线、撤回和到期时更新快照，再用 `subscribe` 通知界面重绘。时间字段使用 Unix 毫秒。

| 能力 | 方法 | 接入约定 |
| --- | --- | --- |
| 私聊和节点交接 | `messages`、`send`、`attachment` | 区分用户私聊和只读节点通道。适配器负责核对用户身份、收件设备与授权，按消息 ID 去重。只允许用户私聊发送。当前附件走独立设备共享 |
| 远端日程 | `schedules` | 未授权返回 `undefined`，已授权且没有日程返回空数组。只给出标题、下次时间、暂停状态和可选任务引用 |
| 群体记忆 | `memory`、`forget` | 只提供允许展示的摘要、来源、采用设备、上次使用和过期时间。移除只针对本机副本 |
| 断点续传 | `resume` | 传输服务保存进度，恢复前核实对端及授权，完成后校验摘要 |

## 离线验收

切换到 [tests 分支](https://github.com/doc66666/Rhyaxon/tree/tests) 并安装仓库依赖及浏览器后在根目录执行。测试使用独立状态目录、本机模拟模型和合成画面，不需要云端密钥。

```powershell
npm.cmd run build
go test ./...
go test -tags=mesh ./cmd/rhyax ./internal/bridge ./internal/mesh/...
node scripts/ui-eval.mjs
go build -tags=mesh -o .local/rhyax-mesh.exe ./cmd/rhyax
node scripts/station-eval.mjs
```

第一组页面检查覆盖桌面与窄屏。第二组运行同一用户的两个节点和另一用户的一个节点，检查跨设备引导、授权隔离、分屏、文件收发、画面停止与撤回。截图路径见脚本输出。
