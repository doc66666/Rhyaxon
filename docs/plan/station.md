# 节点协作联调手册

P4 维护宿主、运行时与前台接线。P2 维护认证链路、发现、路由、媒体和调度策略。关联 [接口协调 #6](https://github.com/doc66666/Rhyaxon/issues/6)、[P2 首次交付 #7](https://github.com/doc66666/Rhyaxon/pull/7)、[核心评审 #8](https://github.com/doc66666/Rhyaxon/issues/8)、[群体记忆 #9](https://github.com/doc66666/Rhyaxon/issues/9)。

## 两个节点

默认构建保留单机入口和本机任务图。使用 PowerShell 7、项目的 Go 工具链和 npm 依赖。在 P2 的 PR 合入前，下面的脚本通过 Go overlay 使用已固定的 `12c56ca3bedaffab606443fcea5db12ffb6444b7`。已存在 `internal/mesh/node.go` 时直接编译工作区的实现。不会切换分支。运行前请确认已取得对应的提交对象。

```powershell
git fetch origin character2
./scripts/with-mesh.ps1 build
./scripts/with-mesh.ps1 test
./scripts/with-mesh.ps1 vet
node scripts/station-eval.mjs
```

已有本机开发环境时可用 `./dev.ps1 -Node lab/pc -StatePath .local/pc.json`。也可在两个已配置兼容模型环境变量的终端中分别运行以下命令。每个节点使用独立的持久目录和工作空间。只需编译一次。

```powershell
New-Item -ItemType Directory -Force .local/work-pc,.local/work-pad
./.local/rhyax-mesh.exe -node lab/pc -port 47831 -state .local/pc.json -workspace .local/work-pc
./.local/rhyax-mesh.exe -node lab/pad -port 47832 -state .local/pad.json -workspace .local/work-pad
```

1. 打开各自的回环控制台，在右上角的分支图标打开“节点协作”。在“设备与共享”创建邀请，对端核对、粘贴、接受，再把回执粘回发起端完成配对。只经可信渠道交换。默认监听随机回环端口，重启后可重新交换地址。固定端口使用 `-mesh-listen 127.0.0.1:49101`，多个进程勿共用端口。
2. 选择接收节点，在“能力档案与委托候选”中填写标签并明确共享。另一端可以按标签、工具、CPU 线程数和已共享文件的摘要筛选。只会选中在线、有空闲槽且满足全部条件的节点。按空闲槽、逻辑处理器数、节点名排序。选择候选只改变当前接收者，不授予文件、屏幕或任务权限。
3. 从对话发起工作，选择任务共享进度。远端只见获准的步骤、执行者、批注及状态。标记和批注只记入图。额外勾选“允许任务引导”才允许对端把补充交给本机该任务。原有工具审批仍生效。引导经任务收件箱进入当前流程，协作任务内相关成员会看到带步骤标识的补充。
4. 发送文件前核对接收者、大小和 SHA256。对端主动接收后下载为 .bin，另有一份按任务隔离的本地副本。共享窗口必须在来源机器的浏览器中由人选择，可用系统停止按钮或页面“停止共享”结束。界面提供每秒约一帧的只读缩略图，无音频、无键鼠接口。
5. 共享按接收者单独生效，15 分钟后到期，重启即失效。撤回后拒绝新读取。已经交给对端的文件和画面无法追回。节点的 `*.network` 目录含身份私钥、配对记录、文件与收据，不得提交或共享。

## P2 接口

- `mesh.Config.Executor = *bridge.Host`，目录来自本机 owner 视角的 `mesh.peers`。认证主体取自连接和信任表。宿主验证目标、能力、任务、步骤、尝试、版本、收件者和租期。网络层不得转发本机 HTTP。
- 原 v1 `receiver/artifact.import` 仍只接收无参数的引用。P2 可用 `Inbox.StageApproved` 对接已由用户确认的暂存字节。受限发布经 `bridge.External` 完成。按主体、节点、授权视图、目标及操作号隔离，重启后查回执。发布中断时按落盘摘要核实，未知写入不得盲目重放。
- 当前宿主扩展使用 v1 `Request` 和独立的 `host` provider。能力为 `share.list`、`task.snapshot`、`task.events`、`task.annotate`、`artifact.chunk`、`screen.preview`。配对设备只能查询自己获授的共享项。文件由接收端拉取 192 KiB 数据块，当前单文件上限 64 MiB，接收端按连续块落盘，原分享仍有效时可恢复接收进度。屏幕在内存仅保留最近一帧，4 秒未刷新即拒绝读取。两者目前借用 P2 的认证 RPC，不代表独立媒体或文件流已完成。
- `contracts.FlowStore` 扩展 `TaskStore`。快照按 taskId 隔离。After 使用每任务连续 seq，保留最近 128 个事件，遇到 ErrGap 重取快照。批注写入带 expectedRevision、planVersion、stepId、attemptId、operationId。kind 取 mark、note 或 guide，data 为 JSON 字符串。过期视图必须核对后重投。操作号绑定作者和内容。当前保留最近约 72 个任务图，每图最多 128 条标注。本机用 SSE 通知刷新，远端打开面板时约每 1.5 秒拉取获准快照。P2 后续可接独立增量订阅。
- `contracts.Directory.Candidates` 仅供宿主委托筛选。身份、指纹和在线路径由本机按 P2 固定公钥与实际探测填入。CPU 指逻辑处理器。空闲槽按近期调度状态估算。工具按本机 PATH 检测，不保证版本或可用性。文件只取对该接收者有效的共享引用。标签自报，执行节点仍须复核依赖、权限和租期。
- `contracts.BossPolicy` 给 P2 产生计划和交接提议。`bridge.BossPrompt`、`ValidatePlan`、`CheckAssignments`、`SwarmFrozen` 和 `CheckHandoff` 提供角色约束、环路与依赖检查、资源复核和无进展检测。当前没有自动开启跨机调度。计划提交、租约改派、蜂群授权交接与纠偏需后续联调。

### #6 逻辑流与恢复约定

[公共类型](../../internal/contracts/streams.go) 沿用协议 v1，保留现有 Transport、Executor 和整文件 StageApproved。新传输可按流逐项协商。未实现的能力返回 ErrUnsupported，拒绝授权时不得改走其他路径。当前联调使用 RPC，P2 后续负责物理多路复用、帧格式、优先级、ACK、窗口、重传、拥塞控制和 ICE。每次开流、恢复及后续交付都要核验连接身份、接收者、原授权及有效期。StreamOpen.Validate 只检查字段。

| 逻辑流 | P4 宿主和共享类型 | P2 传输约束 |
| --- | --- | --- |
| control | 引导、取消、审批、停止共享沿用已授权的操作与回执，写入必须带原 operationId 和相应 attemptId | 独立排队和流控，大文件不能堵住取消 |
| task_events | 一条流对应一个任务的一份授权视图。EventCursor 的 afterSeq 是最后一个已应用的连续序号 | 传递 Event 和 ErrGap，丢弃旧序号，断档时取快照 |
| artifact | Artifact、ArtifactChunk 和 ArtifactCursor。首版固定 192 KiB，最后一块可短。nextOffset 指向接收端第一个缺失字节 | 同一 streamId 可跨连接，按连续水位续传。丢弃重复帧，乱序先补缺口，禁止按帧号推断提交 |
| media | from 是来源，to 是观看者，direction 固定 receive_only。停止即撤销当前授权 | 帧序号、采集时刻、关键帧和停止原因留在媒体链路。丢弃过时帧，不占任务 seq，无输入控制 |

**身份与状态。** streamId 随逻辑流保持稳定。operationId 绑定一次业务动作，查询和重试沿用原值。viewVersion 是授权视图版本，独立于计划版本和任务 revision。当前每次重新授权都生成新 grantRef，版本从 1 开始。更换授权或视图后需丢弃旧游标，重新读取获准快照。旧客户端可继续拉取快照。

**增量读取。** 向本机 `POST /api/station` 传 `{op:"events", peer, share, afterSeq}`。返回 cursor 加 events，无变化时可省略 events。历史不足、序号断档或旧端不支持时返回 cursor 加 snapshot。安装快照或成功应用事件后再保存游标。拓扑和批注正文仍从 flow 获取。宿主的 TaskStore/FlowStore 持有唯一的任务状态。

**文件发布。** 接收者确认后，宿主调用 [Inbox.StageStream](../../internal/bridge/stream.go)。暂存按认证主体、来源节点、受众、目标和 operationId 定位，再绑定任务、尝试、流及文件清单。check 在开流和完成校验后核对授权，fetch 按接收端水位读取下一块并核对权限。只接受紧邻水位的块。宿主先同步数据，再记录块摘要，恢复时验证前缀，损坏处起重取。空文件也要核验分享。received 仅代表暂存，整文件长度和 SHA-256 匹配才能进入 accepted。经 artifact.import 原子发布后才有 committed。回执丢失用原操作查询，不重复发布。来源进程重启会撤销原分享。

**蜂群接线。** 以根任务起点加已确认的交接构造历史，操作号去重，只有验收器产生的新进展证据重置统计窗口。新交接前调用 CheckHandoff，Boss 离线或第九次交接均停止。跨节点委派启用前还需 P2/P4 联验真实账本写入和恢复。

## P1 检索端口与上下文

`Engine.SetRetriever` 注入本地 `contracts.MemoryRetriever`。Rank 接收脱敏查询、作用域、候选版本元数据和返回数量。只返回 Allowed 中的版本 ID，按相关度降序，默认 1 个，合并最多 4 个。按本机授权范围从近期最多 2048 个版本中筛选已结束的记录。明确指定标签、版本、继续刚才等请求优先遵守引用。普通请求先尝试 Rank。无提供者、忙、错误、超过 250 毫秒、重复或非法 ID 均回退原检索。空成功结果表示无匹配。宿主再次校验版本后才可加载 Git 内容。Rank 在调度锁外运行，不给检索器远程权限。默认没有检索服务、向量库或记忆广播。

工作 Axon 的自动压缩在完整工具边界触发。当前工作线程等待独立的无工具摘要请求，其他工作和前台可以继续。成功后保存摘要版本，原证据可回读。失败走有界摘录，取消不冒充压缩成功。新增用户补充进入最终版本标签。活动面板只用提供者上报的命中与未命中输入量计算比例，旧数据不回填。

排障 Axon 是与定时、偏好维护相同的固定规则组件。每分钟巡查，前台 inspect_runtime 和面板“运行检查”可主动唤醒。检查容量、归档重试、异常暂停、近期失败、摘要降级和孤立执行状态。可触发归档重试、回收队列、清理建议与孤立任务隔离。手动暂停不当作故障，不自动批准、重放写入或替用户恢复任务。

## 验证边界

`scripts/station-eval.mjs` 在两个独立宿主进程间使用 P2 实际 TLS 和配对协议，模型为本机替身，窗口为浏览器合成流。测试授权与撤回、并行任务、重复批注、定向引导、文件下载和只读预览。没有实测真实桌面捕获、Android、跨网、掉线迁移或真实大模型的费用变化。
