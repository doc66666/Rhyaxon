# 潮生客户端迁移指南 · 0.8.0 → 0.8.1

[上次迁移](client-migration-0.6.2-to-0.8.0.md) · [实测索引](client-0.8.0-index.md) · [联调目录](README.md)

本指南记录 Windows x64 向独立客户端交接的基线。已发布的 Windows、Linux、Android 和独立灯塔见[版本索引](release-0.8.1.md)。**保留现有灯塔、网络凭证、设备身份、工作区、任务日志及交付回执。** 本轮没有灯塔服务变更，也没有重新配对的要求。

## 先按端分工

| 负责端 | 本轮必须同步 | 最容易漏掉的检查 |
| --- | --- | --- |
| Linux 与其他可执行节点 | 资源档案、执行资格、蜂群决策、历史检索、回执容错、交付源状态和本地原件索引 | 旧版接收端可能拒绝新字段。用三台同版进程先验证，再做混合版本观察 |
| Android、iOS、iPadOS | 发布真实平台，保留通信、查看进度和向电脑发起请求。禁止在手机本机接单、执行、当司南或接管 | 即使历史授权仍在、档案里有 100 个空位，也要在接收端拒绝执行。不能只隐藏一个按钮 |
| 共用网页的工作台 | 更新主工作台和实际打包的移动入口，刷新静态资源缓存 | `npm run build` 不生成独立的 `handset.js`，嵌入该页面的端需另跑 `node scripts/bundle-handset.mjs <输出目录>` |
| 自绘界面 | 复用稳定节点和边，拆开文件状态，保留不完整汇总，折叠附件 | 观察刷新前后的对象、帧和断线状态，单张截图无法验收 |

## 获取代码与回退

基线为 `4546e987b51d380d6675ab3dabc6d4acab3430b5`。按顺序查看 `db1a06b`（运行时与交付）、`073441e`（拓扑与回归）、`05ce5be`（Windows 构建版本）。其后的交接提交只含文档。平台分支保留自己的壳、路径、权限声明与版本配置。

在有基线的仓库根目录运行。下面假设增量包放在上一级目录。

```sh
git cat-file -t 4546e987b51d380d6675ab3dabc6d4acab3430b5
git bundle verify ../Rhyaxon-0.8.0-to-0.8.1.bundle
git fetch ../Rhyaxon-0.8.0-to-0.8.1.bundle HEAD:refs/heads/review/windows-081
git log --reverse --oneline 4546e98..review/windows-081
git diff --stat 4546e98 review/windows-081
git worktree add --detach ../Rhyaxon-081-review review/windows-081
```

也可在干净的 0.8.0 基线上先运行 `git apply --check ../Rhyaxon-0.8.0-to-0.8.1.patch`，通过后使用 `git apply --index` 加同一补丁。增量包与补丁二选一。没有对应历史时可对照资料包里的源码快照和变更清单逐项移植。

升级前先让运行中的旧任务落到可恢复状态，备份本端状态目录和工作目录。先用隔离副本验证，保留原件。回退时成套还原对应版本和同一时刻的状态，避免用旧程序重写含新字段的唯一副本。未验证混合版本的全部接管组合。

## 执行、上下文和汇总

1. **设备资格分层。** `internal/contracts/resources.go` 的 `CommunicationOnly()` 使用能力档案 `os`，忽略大小写和首尾空白。移动设备发布 `slots=0`、`queueable=false`、`unlimited=false`、`peerReads=false`。设备名和在线状态都不能代替平台。按 `internal/bridge/{resources,turn}.go`、`cmd/rhyax/{execution_device,desk,own_work,plan_local,project_discovery}.go` 同步发布、匹配、派发、接单、默认司南和备用接管检查。保留通信、消息和拓扑可见性。
2. **候选要能实际接单。** `desk.peers[].executable` 是布尔值，表示当前可核验的计划执行资格。`allowed` 只表示已有授权。旧数据缺字段时不要仅凭在线就列入候选。忙碌但允许排队的电脑仍可具备执行资格。司南自身可以参与分工，当前持有者不能把同一步重复交接给自己。
3. **蜂群复用稀疏目录。** `internal/bridge/swarm.go` 的候选携带 `displayName`、`os`、`role`。`cmd/rhyax/swarm_discovery.go` 在派发前对指定设备复核归属、指纹、授权、读取能力和排队条件。发现一个节点不等于获得执行权，也无需为了补齐候选常驻全连接。`internal/rhyax/step_run.go` 与 `model.go` 将单个蜂群决策调用归入同一套校验和去重，涵盖 `find`、`gather`、`handoff`、`complete` 和 `escalate`。多项混发、目标不符或未知范围不能部分执行。
4. **“本机”始终按用户发起设备解释。** 保留创建者、当前司南和当前持有者三种身份。`cmd/rhyax/plan_profiles.go`、`plan_schedule.go`、`swarm.go` 在换人后仍传递原始关系。`internal/rhyax/plan_recall.go` 将已完成任务的要求和答复按 ID 配对，按相关性和时间选取，长记录保留首尾。不要把失败、待执行或其他用户的任务当成当前指令。同步恢复的对话沿用历史时间，避免重启后旧消息挤到今天。
5. **只读查历史。** `cmd/rhyax/task_desk.go` 的 `list_network_tasks` 允许司南及符合条件的己方蜂群按 `query` 查已完成或受阻的顶层任务，按 `id` 取分项结果。与 `find_nodes` 并存，无外设时仍可用。不要向跨用户委托注入私有设备表、原始聊天或编辑凭据。
6. **汇总错误保留可读结果。** `cmd/rhyax/plan_recover_text.go` 与 `internal/rhyax/step_run.go` 仅对可判定的终态按原规则恢复正文并显示异常提示。例如单字段 `answer` 完整、只缺结尾右花括号时恢复正文。不能确定时展示脱敏原文、可用分项及未通过状态。不能从损坏的内容推断派发、重做、删除或新工具调用，不能把部分结果显示成全部验收通过。

## 文件状态与同步

| 字段或行为 | 来源和作用域 | 消费端处理 |
| --- | --- | --- |
| `plans[].unavailable[step]` | 协调端对当前交付源的缺失标记，值为该步摘要 | 只有非空且与当前 `deliveries[step].digest` 一致时才停止拉取该源，显示源件已移除，保留历史回执及可用副本 |
| `plans[].localMissing[step]` | `/api/flows` 的本机视图，值为布尔 | 只标明本机缺件，隐藏无效路径。不得广播为全网删除或触发反复下载 |
| `stepOrigins[task][digest]` | 本机私有持久化索引，值为生产目录 | 收到同任务同摘要的确认后才核验复用。内容变更、跨任务或目录失效时重新校验副本。禁止把本机路径随网络同步 |
| `OriginTask` | `internal/bridge/turn.go` 从已接受的请求取得，`json:"-"` | 不能由模型填写或作为用户可设置字段传输 |

实现参照 `cmd/rhyax/{delivery_health,desk_copy,desk_delivery,plan_chat,step_delivery}.go` 与 `internal/rhyax/{state,deliveries,step_run}.go`。只在工作根目录可访问且确认文件不存在时标记源缺失。拒绝访问、磁盘未挂载和对端断网均不足以推断已删除。恢复同一摘要后解除标记，新摘要不继承旧标记。下载落盘前复核协调者、任期、修订、更新时间、摘要和授权，丢弃失效的旧响应。

控制台先检查存活文件再去重，外部清理触发视图更新。聊天里单文件直接展示，多文件默认折成一行，可展开、收起、打开及保存。不得把仍有内容可用的历史回复清空。参考 `web/src/{app,station,centers}.ts` 和 `web/station.css`。

## 拓扑频闪修复

旧版每次邻居报告年龄变化都可能替换整张图。头像在可见性回调后才绘制，导致节点仍在线时所有头像同时消失一帧。四个同版本地节点约 30 秒内每端重建 20～21 次。修复后约 30 秒内每端更新 20 次，合计 1,622 次帧采样，整图重建和头像缺失均为 0。此数据来自 Windows 隔离回环环境。

- 入口为 `web/src/shell.ts` 与 `handset.ts`，共用 `ui.ts`、`topology.ts`、`map-update.ts`、`map-canvas.ts`、`tide.ts`。打包时不要漏掉新文件 `map-update.ts`。
- 同一视图按设备键保留位置、头像画布和选中态。本机边按对端键，邻居边按排序后的两端键。最新报告方只改变说明，连线弯曲方向保持稳定。保留缩放、平移和动效对象。
- 更新报告时间、路由、在线状态和资源数据。新增、移除或路径变化时重算必要布局，切换本机、子网、查询或总览时允许重建。不要靠停轮询、延长离线超时或关闭动画掩盖闪烁。

## 验收清单

| 场景 | 通过条件 |
| --- | --- |
| 同版 A、B、C 加一台手机 | 手机在线可通信。即便伪造高空闲数也不出现在派单、默认司南或备用候选内，接收端拒绝执行。电脑仍能自接和排队 |
| A 发起、C 先接、B 接分支 | 在隔离测试目录中让 B、C 各做一份成品，再要求只清理两处远端测试目录。分别查 B、C 的本地执行回执、路径和未指定文件哈希。A 原件不变，每项任务只显示一次最终答复 |
| 汇总损坏 | 缺右括号可恢复正文，有异常提示。截断或混入控制字段时保留可读内容和失败状态，零额外派发 |
| A—B—C 两跳 | 删除单台副本只改本机显示。移除协调端源文件后标记到达 C，已存副本可打开。恢复同摘要及新版本分别验证，不补建 A—C 常驻边 |
| 四端同时看图 | 先等图标绘制完成，再连续观察 30 秒。交换报告方、打乱顺序、更新中继路径，保留头像和位置。选中 D，缩放到 125%，停掉 D 再重启。四端原本全部互连时，其余三端连接数应为 3 → 2 → 3 |
| 旧版互通 | 单列记录新旧双方的版本和平台，核查缺字段、过期授权、离线重连及回执解析。不得把混版结果当作同版验收 |

在仓库根目录运行以下检查。带 `-race` 的测试需要本平台支持竞态检测。工作台检查使用本机构建及 Chrome，浏览器测试中的模拟快照不代表真实物理设备数量。

```sh
go test -race -tags=mesh -count=1 -run 'Test(DeskSourceRemovalChain|OriginalStepCopyReuse|MissingSourceQuiesces|PhoneNeverExecutes|SwarmUnknownScopeNoDispatch|SwarmLocalitySurvivesHandoff|FinalVerdictFallback|RecoverFinalText|PlanRecallRelevance|SwarmDecisionWireShape|MalformedStepReport|VisibleDeliveries)' ./cmd/rhyax ./internal/rhyax
node scripts/topology-route-test.mjs
npm run build:clients -- windows-amd64
node scripts/station-eval.mjs --client --topology
node scripts/station-eval.mjs --client --task-map
```

Linux 自测把上例的构建目标换为实际的 `linux-amd64` 或 `linux-arm64`。每端交接请附构建提交、程序 SHA-256、系统、拓扑、任务 ID、执行者回执、三端状态与文件摘要、断线前后截图和未通过项。仅有汇总回复不足以证明多机协作成功。
