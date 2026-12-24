# 角色 2 · internal/mesh 首个可独立验收切片

对应 [角色 2 任务文档](../../docs/plan/mesh.md) 的 **N1 · 本机双进程** 与 [公共接口 v1](../../docs/plan/contracts.md)。本目录只依赖 Go 标准库与 `internal/contracts`，不修改 `internal/rhyax`、`internal/workspace`、`internal/sandbox`、`internal/pool` 或本机 HTTP 入口。

## 已实现的真实能力

| 能力 | 实现 | 性质 |
|---|---|---|
| 设备身份 | Ed25519 长期密钥；首次启动写入 `identity.json`（0600），重启复用 | 真实密码学 |
| 邀请配对 | 带版本、一次性随机数、签发/过期时间、地址提示的 Ed25519 签名邀请；接受时返回绑定邀请摘要的签名 acceptance；邀请最长 24 小时 | 真实实现 |
| 信任固定 | `peers.json` 把 Node/Subject/Audience 固定到设备公钥；同名换钥、同钥换名返回 `ErrConflict`；只允许更新同身份地址提示 | 真实持久化 |
| 对端认证 | TLS 1.3，双向证书；临时自签证书公钥就是长期 Ed25519 身份公钥。握手后必须与本地固定公钥逐字节一致，否则 `ErrDenied`。临时证书有效期 24 小时，进入最后 6 小时、已过期或时钟回退到有效期前时，在新握手前加锁续期一次；长期身份与 `peers.json` 固定关系不变 | 真实 TLS，不用 PKI/系统 CA |
| RPC 帧 | 4 字节长度前缀 + 严格 JSON；限制单帧 1 MiB；拒绝未知字段、未知版本和错误 RPC ID；错误只回稳定代码 | 真实实现 |
| 类型化错误 | `contracts.ErrInvalid/Unsupported/Denied/Offline/Conflict/Gap/NotFound/Disabled` 一对一编码，不回传原始错误文本或堆栈 | 真实实现 |
| 重投 | `Send/Query/Offer` 失败时按配置次数（默认 2）在**新认证连接**上重发同一 Request/操作号；`Attempts=1` 可用于显式测试丢回执路径 | 真实实现 |
| `Send/Query` | 认证来源由连接决定，忽略请求正文中伪造的 `from`；调用注入的 `Executor.Accept/Lookup`，不自行写状态 | 真实实现，回执状态由 Executor 给出 |
| `mesh.peers` Provider | 仅本机 owner 主体可列出唯一能力 `mesh.peers` v1；返回固定的 `VisiblePeer[]`，用认证 `ping` 探测对端，只会给出 `direct` 或 `offline` | 真实实现，仅本机回环 |
| 认证多路复用与流控 | `Node.DialMux`/`Config.MuxHandler` 建立 ALPN `rhyaxon-mesh-mux/v1` 的持久 TLS 会话；一个 `Session` 承载多条 `contracts.StreamOpen` 逻辑流，按 `control > task_events > artifact > media` 调度；每流窗口/ACK 背压、`Reset` 丢弃排队数据、`SendResume`/`ArtifactChunk` 按 `nextOffset` 续传 | 真实实现；已用 `contracts.StreamOpen`、`EventCursor`、`ArtifactChunk/ArtifactCursor` 与 `bridge.Inbox.StageStream` 离线联验；宿主接线待 P4 |
| 签名地址更新 | `Node.AddressRecord(ttl)` 用长期 Ed25519 私钥签名，携带 Node、公钥、单调 `Seq`、有效期和候选地址；`ApplyAddressRecord` 只更新已固定且未撤销的对端地址，保留 Subject/Audience/PublicKey；`address-seq.json` 与 `peers.json` 持久化水位 | 真实密码学与持久化；记录过期、未来、篡改、陌生设备、回退序号均拒绝 |
| 局域网发现信标 | 可选 IPv4 UDP 组播（`Config.DiscoveryAddr`），周期发送签名 `AddressRecord`；只刷新本地已配对设备地址，陌生身份直接忽略；默认关闭，不创建 UDP socket | 真实 UDP 组播，已在本机回环两独立身份/两连接测试；不是 mDNS，不宣称跨网或真实双机验证 |
| 可撤销配对 | `Node.RevokePeer(node)` 移除本地信任、写入撤销墓碑并关闭相关活跃 mux 会话；陈旧邀请/acceptance/地址记录不能静默重新入网；`ClearRevocation` 仅清墓碑，仍需全新配对 | 真实本地撤销与持久化；撤销不召回已交付数据，不自动通知其他设备 |
| 断线重连首片 | 已配对设备重启换监听端口后，从持久化 `address-seq` 递增签发地址记录，经组播或宿主转交更新对端缓存；对端用固定公钥在新地址重新完成认证 `DialMux` | 真实回环 TLS 重连与地址切换；不含跨网寻址/NAT/中继/多路径自动切换 |
| 会话生命周期与状态通知 | `Node.Snapshot` 本地只读快照（不拨号）；`Node.Subscribe` 通知换址/配对/撤销/会话开关；`Session.State`、`Session.Reserve`、`Session.CloseIfIdle` 在同一会话锁下判断并关闭空闲会话，保护在途流与刚开始的调用 | 真实实现，供 P4 连接池接入；事件为 best-effort，满缓冲丢弃时以 `Snapshot` 为准；未强制修改宿主策略 |

## 明确仍是模拟、后续或未实现

- **模拟/受控环境**：双进程在 `127.0.0.1` 回环上完成配对、TLS、发送、丢回执、查询；`ReplyFault` 在假 Executor 成功后故意不写回复，模拟“写完丢回执”。接收端使用 `contracttest.Executor` 内存假执行器；没有真实文件落盘或真实 Rhyax 运行时接入。
- **没有实现**：mDNS 兼容广播与 libp2p、跨网发现、Lighthouse/中继、AutoNAT、DCUtR/打洞、QUIC、可信设备介绍、多路径自动切换、持久发件箱、跨进程断点持久化、Android/Flutter、WebRTC/ICE 真实媒体、Boss 计划图、蜂群、宿主多路流接线。
- **没有第二份任务账本**：本包不保存任务状态、Grant、审批或回执。`Executor` 的所有者（角色 4 宿主）负责授权、操作意图、去重、持久化和结果核对。`Send` 网络失败只表示**结果未知**，调用方必须按原操作 `Query` 或重试原请求，不能推断失败。
- **地址来源**：N1 只使用邀请/接受记录里签名携带的候选地址；不宣称自动发现。地址失效需要后续真实的发现/预约机制。
- **路由**：`mesh.peers` 只实际探测直连；没有中继时不虚标 `relay`。
- **邀请待完成状态**在内存保存；进程崩溃会丢失尚未完成的邀请（已完成配对已持久化）。重新发起邀请即可。

## 文件结构

| 文件 | 职责 |
|---|---|
| `identity.go` | Ed25519 身份、保存/加载、指纹 |
| `trust.go` | 可信对端记录、地址规范化、原子持久化、防重绑 |
| `invite.go` | 邀请/接受签名预映像、过期与重放防护、配对状态 |
| `secure.go` | 临时 Ed25519 TLS 证书（24 小时、6 小时续期窗口）、TLS 1.3 配置、按节点时钟校验证书有效期与提取公钥 |
| `protocol.go` | v1 RPC 帧、严格编解码、稳定错误码映射 |
| `node.go` | 监听、连接处理、`Offer/Send/Query`、重投、`Executor` 注入、并发安全的证书按需续期 |
| `provider.go` | `mesh.peers` 能力、owner 过滤、认证探测与投影 |
| `mux.go` | 持久认证 `Session`、`Stream`、`OpenStream/Accept`、优先级队列、窗口/ACK、`Reset`、artifact `SendResume`/`SendArtifactChunk`/`Recv`、`DialMux`/mux 接入 |
| `mux_wire.go` | 26 字节固定头 + StreamID + Payload 的通用 StreamFrame 编解码、帧类型、优先级、初始窗口 |
| `address.go` | `AddressRecord` 域分离签名/校验、有效期与单调序号、`address-seq.json` 持久化、`Node.AddressRecord`/`ApplyAddressRecord` |
| `discovery.go` | 可选 IPv4 组播发现监听/发送循环、候选地址展开与 Config 校验 |
| `mcast_windows.go` / `mcast_unix.go` | 标准库 syscall 设置组播出口接口与回环选项（不引入 x/net 依赖） |
| `revoke.go` | `Node.RevokePeer`/`ClearRevocation`/`RevokedPeers`、活跃 mux 会话登记与按对端关闭 |
| `lifecycle.go` | `Node.Snapshot`、`Node.Subscribe`/`NodeEvent`、`Session.State`/`Reserve`/`CloseIfIdle`/`CloseIdle`、事件发射 |
| `session_rpc.go` / `project_edge.go` | P4 合入的认证会话 RPC、`ServeHost`、临时项目读端点数（本分支已同步并适配生命周期 API） |

## 配对与发送流程

1. 接收节点 `B` 先启动并监听回环端口（持久目录中生成或加载身份）。
2. 发起节点 `A` 调用 `CreateInvitation(ttl, joinerAudience)`；邀请包含 A 的 Node/Subject/公钥/地址候选，由 A 的 Ed25519 私钥签名。
3. 用户通过可信渠道把邀请交给 `B`。`B.AcceptInvitation(inv, AcceptOptions{InviterAudience, Addresses})` 验证签名、版本、有效期和时钟偏移，固定 A 的身份，返回签名 acceptance（包含 B 的公钥与地址候选）。
4. `A.CompleteInvitation(acceptance)` 核对邀请未过期、摘要与邀请一致、acceptance 签名有效，然后把 B 固定到 `peers.json` 并消耗邀请。重放同一 acceptance 返回 `ErrConflict`。
5. `A.Send(ctx, principal, request)` 通过 TLS 连接 B；B 从客户端证书公钥查本地信任记录，得到真实 `Principal{Subject,Node,Audience}`，检查 `request.From/To` 与连接身份、目标一致后，才调用注入的 `Executor.Accept(ctx, principal, request)`。
6. 如果 B 已提交但回复丢失，A 的 `Send` 可能得到 `ErrOffline` 或（自动重发时）同一回执；`A.Query(ctx, principal, operation)` 用同一 `TaskID + OperationID` 调 `Executor.Lookup` 取回原回执，不触发新写入。

### TLS 临时证书生命周期（Issue #13）

- 每次新建连接前，服务端和客户端都通过 `Node.currentCertificate()` 取证书；`certMu` 串行化续期，并发握手只生成一张新证书。
- 证书 `NotAfter = 签发时刻 + 24h`，续期窗口从到期前 6 小时开始。负载很低或节点长期空闲时不需要后台定时器：下一次握手前会先检查时钟并按需续期；已过期或时钟回退超过一小时也会重新签发。
- 续期只更换临时证书的序列号、签发/到期时间与 DER 字节；**始终使用同一把长期 Ed25519 私钥/公钥**，不修改 `identity.json`、`peers.json` 或其他节点的固定公钥。陌生公钥不会因续期获得信任。
- 续期失败只影响本次新握手的建立，`Send` 仍表现为 `ErrOffline`/结果未知，不会触发新的操作号或写入；调用方按原操作号 `Query` 或重发，由持久 Executor 保证幂等。已建立连接使用旧证书完成当次 RPC，过期后不会再被新握手接受。
- 测试使用可注入的 `Config.Now` 模拟 12 小时、18 小时 1 分、24 小时以上以及第二轮到期；没有进行真实 25 小时墙钟等待。真实连续运行记录仍属后续验收项。

## 认证多路复用、优先级、流控与续传

本包现在同时提供两条互不替代的路径：既有 v1 一次性 RPC `Offer/Send/Query` 保持不变；新增持久会话 `Node.DialMux(ctx, peerNode) (*Session, error)`，由对端 `Config.MuxHandler` 接收。两条路径都复用同一设备身份、固定公钥校验、TLS 1.3 双向证书及 24h 证书续期；mux 通过 TLS ALPN `rhyaxon-mesh-mux/v1` 与 RPC 区分，旧客户端无需改动。

### 帧与优先级

- 通用 `StreamFrame` 留在 `mesh`：版本 1、类型（Open/OpenAck/OpenReject/Data/Ack/End/Reset/Resume）、flags（Final）、`streamId`、每流每连接 `seq`、绝对字节 `offset`、payload；数据帧 payload 上限 256 KiB，artifact 协商块固定 192 KiB。
- 写调度器使用四个独立队列：`control(0) > task_events(1) > artifact(2) > media(3)`。Open/Ack/Resume/Reset 也走 control 优先级；每个数据流只有拿到窗口 credit 才能入队，因此文件窗口满时不会继续堆积数据帧或阻塞控制流。
- 每流窗口与接收缓冲一致：control 32、task_events 16、artifact 4、media 4 帧。接收端在**应用 `Recv` 消费**后才发累计 `frameAck`，不会仅因内核/TLS 读到缓冲就确认，从而形成真正的背压。重复/旧 ACK 不会凭空返还 credit。
- 数据只能由 `StreamOpen.From`（生产者）发往 `To`（消费者）；消费方向的数据/续传帧由传输层控制帧承载，不占用任务事件序号。`Recv` 在同一流内严格按 `seq` 交付，收到乱序/偏移缺口视为协议错误并重置该流。
- `Stream.Reset(code)` 先丢弃该流尚未发送的排队帧，再把 Reset 排入最高优先级的 control 队列（排在所有文件、事件和媒体帧之前）；阻塞在 credit 的发送者会立即解除。`Close` 对生产者按本流优先级在已入队数据之后发送 End，对消费者发送 Reset；已送达但应用未消费的缓冲在 Reset 后不再交付。
- `Session.Accept` 对调用方已取消、尚未被接受的排队流跳过并继续接受下一条流（对应 P4 复核 PR #19 的取消隔离问题）；不会因为一个已取消的 `OpenStream` 让 MuxHandler 退出或关闭整个会话，既有控制流与后续新流保持可用。

### artifact 续传与 `StageStream`

1. 消费方发起/接受逻辑流时使用现有 `contracts.StreamOpen{Kind: StreamArtifact, From: producer, To: consumer, OperationID, AttemptID, GrantRef, ExpiresAt, ViewVersion, Artifact, ChunkSize: contracts.MaxChunkSize}`；本包只验证形状/端点/有效期，授权与撤销由宿主/生产者在开流、恢复和每块发送前复核。
2. 建立流后，消费方先调用 `Stream.SendResume(ctx, nextOffset)`（`nextOffset` 为已校验前缀末尾/首个缺失字节），生产者在 `Stream.ReceiveResume(ctx)` 得到该偏移；生产者在发送每个 `ArtifactChunk` 前校验偏移连续、块长和 `Final` 与清单 `bytes` 完全匹配，`SendArtifactChunk` 受窗口 credit 限制。块 ACK 仅代表传输/接收进度，**不是** `committed`。
3. 断线后原 `Session` 终止并唤醒所有阻塞读写；双方新建认证 mux 会话并复用同一 `StreamOpen`（同一 `streamId`/`operationId`/artifact 摘要）。消费方传入已持久化的 `nextOffset`，生产者从该字节开始发送，不重传已校验前缀；重连后的帧 `seq` 从 1 重新计数，绝对 `offset` 和 `nextOffset` 保留业务连续性。
4. 测试中用真实 `bridge.OpenInbox` + `Inbox.StageStream`、`contracts.ArtifactCursor` 完成 7 块（约 1.1 MiB）传输：第一连接消费首块后断开→新 mux 会话从 192 KiB 续传→`StageStream` 返回后 `Inbox.Accept` 发布 `committed`，再次 `Accept` 与 `Lookup` 返回同一回执而不重复发布，最终文件与源字节一致；生产者日志确认第二次从未请求/发送 `< nextOffset` 的块。
5. 撤权测试：断线后设置来源 `revoked`，即使传入宽松的 `check` 回调，生产者也会在续传前 `Reset("revoked")`，记录中没有第二次 resume/发送；部分暂存仍为 `received`，`OpenCommitted` 返回 `ErrConflict`，不发布残缺文件。

### 事件与媒体

- `task_events`：`StreamOpen.AfterSeq` 携带起始上下文；业务载荷为 JSON `contracts.Event`，测试直接交给 `contracts.EventCursor.Apply` 连续推进 `AfterSeq` 并保留 `ErrGap` 语义。流控/重置不替代 `TaskStore/FlowStore` 的权威序号。
- `media`：框架只接受 `contracts.ReceiveOnly` 方向与低优先级队列；帧序号/采集时刻/关键帧由后续媒体层在 payload 内定义，不占任务 `seq`。本切片未实现 WebRTC/ICE、采集或真实屏幕；这只是为独立媒体链路预留的有界传输通道。

### 给角色 4 的接线点

```go
producerCfg := mesh.Config{..., MuxHandler: func(sess *mesh.Session) {
    for {
        st, err := sess.Accept(ctx)
        if err != nil { return }
        go serveApprovedStream(ctx, st) // host checks grant, ReceiveResume/SendArtifactChunk...
    }
}}
sess, err := consumer.DialMux(ctx, producerNode) // ALPN mux，同一固定对端
st, err := sess.OpenStream(ctx, streamOpen)      // 现有 contracts.StreamOpen
st.SendResume(ctx, nextOffset)                   // host 已核验/恢复的 cursor.NextOffset
// fetch callback: st.Recv(ctx) -> contracts.ArtifactChunk -> StageStream(..., check, fetch)
```

- `Node.Config.MuxHandler` 可为任意已配对连接提供 mux 会话；nil 时 mux 连接被拒绝（`ErrDisabled`）。客户端 `Session` 也可自行并发调用 `Accept` 接收对端反向打开的流。
- 当前宿主（`character4` e7bb1ff 起）已通过 `Session.Send/Query/ServeHost` 接入 mux 与项目读端点，并保留 v1 RPC 兼容路径；宿主连接池仍用自己的 users/tasks 计数与原始 `Session.Close`。本包没有修改 `cmd/rhyax`、`bridge` 或公共契约；下面的生命周期接口供 P4 逐步接入，未使用前宿主现有行为保持兼容。
- mux 连接握手在 TLS 内部只使用固定证书认证；每次开流/续传仍须由宿主重新核验授权、`grantRef`、过期与撤销，不能只看流已打开。

## N2 首片：签名地址更新、局域网发现、可撤销配对与断线重连

本切片在 `internal/mesh` 内补齐 N2 的本地可达性与重连基础；不改变公共契约或宿主。默认 `DiscoveryAddr == ""` 时不打开组播 socket、不发送任何广播；原有单机/回环测试行为不变。

### 签名地址记录与发现

```go
node, err := mesh.NewNode(mesh.Config{
    Dir: "运行目录", Node: "A/laptop", Subject: "A", OwnerAudience: "owner",
    ListenAddr: "0.0.0.0:0",             // 或显式 AdvertiseAddresses
    DiscoveryAddr: "239.255.42.99:47899", // 可选；IPv4 组播
    DiscoveryInterface: "Wi-Fi",          // 可选；接口名或本地 IP；为空用系统默认
    DiscoveryInterval: 5 * time.Second,
    AddressTTL: 10 * time.Minute,
})
```

- `ListenAddr` 为通配地址时 `Addresses()` 展开本机非回环 IPv4 接口地址；跨 NAT/多网卡请显式设置 `AdvertiseAddresses`。`AdvertiseAddresses` 只影响候选拨号地址，不改变 TLS 固定公钥校验。
- `AddressRecord` 只包含 `version/node/publicKey/seq/issuedAt/expiresAt/addresses/signature`，不含用户目录、文件、能力或任务；签名域为 `rhyaxon/mesh/address/v1`。有效期最长 24 小时，默认 10 分钟，过期/未来签发/超长有效期均拒绝。
- 接收方先按记录公钥验证签名，再要求该公钥与本地 `peers.json` 固定公钥一致、`node` 已配对且未撤销、`seq` 严格大于已保存值，才原子更新地址并持久化 `addressSeq/addressExpiresAt`。过期、篡改、陌生设备、同序号/旧序号以及已撤销设备均不改变信任或地址。
- 组播监听与发送均使用标准库 + `syscall` 设置 `IP_MULTICAST_LOOP=1` 和出口接口（Go `ListenMulticastUDP` 默认关闭 loopback，单机回环/同机双进程测试需要显式打开）。`address-seq.json` 在每次签发前持久化递增序号，设备重启也不会用旧序号覆盖对端缓存。
- **边界**：这是自定义 UDP 组播信标，不是 mDNS/libp2p 发现，也不加密/隐藏局域网内的 node 别名、公钥和候选地址元数据（内容仍不包含文件、能力或用户数据）。未配对设备可看到组播但无法获得信任；信标只更新已配对缓存。跨网发现、可信设备介绍、Lighthouse 会合、NAT/中继/DHT 仍未实现。

### 可撤销配对

- `Node.RevokePeer("A/workstation")`：从本地信任移除对端，写入 `RevokedPeer` 墓碑（node、公钥、时间）并保存到 `peers.json`；关闭本地登记的所有该对端活跃 mux `Session`，阻塞中的流被唤醒，后续新 TLS 连接因固定公钥查不到而拒绝。
- 墓碑跨重启持久化；旧邀请、旧 acceptance、旧签名地址记录都不能静默重新加入（`trust.put`/`updateAddresses` 拒绝已撤销 node/key）。
- `Node.ClearRevocation(node)` 只是本地操作者显式清除墓碑，不自动恢复信任；仍需重新邀请/接受/完成配对。`Node.RevokedPeers()` 提供只读诊断副本。
- **边界**：撤销是本机决策，不会召回已经交付的数据，也不会自动把撤销传播给其他节点或撤销远端缓存；跨设备成员凭证/撤销版本传播需后续用户根/子网凭证设计。已通过 TLS 握手的既有一次性 RPC 请求可能完成；mux 会话立即关闭。

### 断线重连流程（本机回环证据）

1. A、B 已配对；B 原先在 `127.0.0.1:P1`。双方开启同一 `DiscoveryAddr`，B 的签名记录带 `Seq=1`、地址 P1；A 校验后更新本地固定 B 的地址缓存。
2. B 关闭并重启，同一状态目录保留长期密钥与 `address-seq.json`；新监听端口 P2，签发 `Seq=2` 的签名记录。A 通过组播收到并校验后把 B 的地址更新为 P2（持久化），随后 `a.DialMux(ctx, B)` 在 P2 上完成新的双向 TLS 固定公钥握手。
3. 测试还验证陌生节点 C 同组播组但未被任何节点配对：不会出现在 `TrustedPeers`。真实双机需局域网允许 IPv4 组播并配置正确 `DiscoveryInterface/AdvertiseAddresses`；当前仅在本机回环用两套独立身份目录/两个 TCP 端口验证，物理双机与跨网/断网路径未实测。

## 面向宿主连接池的会话生命周期与状态接口

按 #23/#6 的接口约定，P4 决定保留/释放哪些出站连接与邻居选择；P2 在 `internal/mesh` 提供以下不拨号、可通知且能避免“检查后误关活跃流”的底层入口（均向后兼容，不改 `contracts.Version`）：

```go
snap := node.Snapshot() // NodeSnapshot{Node, TrustedPeers, RevokedPeers, Sessions, At}
for _, s := range snap.Sessions {
    // SessionSnapshot{Peer, Inbound, ReadOnly, OpenStreams, ActiveOps, Idle, Closed, StartedAt}
}
events, unsubscribe := node.Subscribe(128) // 本地缓冲事件；defer unsubscribe()
defer unsubscribe()

release, err := sess.Reserve() // 在实际发起调用/开流前占位，防 CloseIfIdle 抢跑
if err == nil {
    // ... OpenStream / 业务调用 ...
    release()
}
state := sess.State()
closed, err := sess.CloseIfIdle() // 同一把会话锁下原子检查并关闭
```

- **`Node.Snapshot()`**：只读本地内存（信任、撤销墓碑、活动会话的 `Session.State()`），不拨号、不调用 `mesh.peers`、不发网络包；`At` 为本地时钟。`TrustedPeers` 是缓存地址提示，过期记录不会被主动清除，仍以固定公钥授权为准。
- **`Node.Subscribe(buffer)`**：返回 `<-chan NodeEvent` 与幂等 `unsubscribe()`。事件类型：`peer.trusted`、`peer.address.updated`（含 `AddressSeq/Addresses`）、`peer.revoked`、`peer.revocation.cleared`、`session.opened`、`session.closed`（含 `SessionSnapshot`）。事件发送不执行 I/O、不阻塞连接/信任操作；缓冲满时该订阅者后续事件会丢弃，不关闭通道，宿主应以 `Snapshot()`/`TrustedPeers` 对账为准。`unsubscribe` 会移除并关闭通道。
- **`Session.State()`**：返回本地 `OpenStreams`（含尚未 Accept 的入站流）、`ActiveOps`、`Idle`、`Closed`、`Inbound/ReadOnly/StartedAt`。`Idle` 仅在会话已打开、注册流为 0 且 `ActiveOps==0` 时为真。
- **`Session.Reserve()`**：在无需立即开流但即将发起调用的窗口占位（`ActiveOps++`），返回幂等的 release；已关闭会话返回关闭错误。`Session.Send/Query` 的 `exchange` 已自动 `Reserve`，`ServeHost`/`OpenStream`/`Accept` 的实际流均登记在会话 `streams` 表，因此都能被 `CloseIfIdle` 看到。
- **`Session.CloseIfIdle()`（别名 `CloseIdle()`）**：在与会话 `OpenStream`/`handleFrame`/`Reserve` 相同的 `mu` 下检查 `streams==0 && activeOps==0`，满足才标记关闭并断开连接；不满足返回 `(false,nil)` 且绝不关闭。检查与关闭之间不存在新流先注册后被误断的窗口：若先注册，关闭返回 false；若先关闭，后续 `OpenStream/Reserve` 收到关闭错误，宿主重拨即可。已关闭会话返回 `(true,nil)`。原始 `Session.Close()` 仍是强制关闭，**宿主空闲回收应改用 `CloseIfIdle`**；`Node.Close`/`RevokePeer` 仍按原有语义强制断开。
- **核心 P4 可选补丁已合入**：`5ca59c5` 在入队/发送前检查取消，取消的 Send 保留 credit/序号，取消的 `SendResume` 不消耗唯一重试机会（`TestCanceledSendPreservesCreditAndSequence`、`TestCanceledResumeCanRetryOnce`）；`619f66f` 为多候选拨号预留剩余时间，包括 TCP 成功但 TLS 握手卡住的地址（`TestStalledAddressLeavesTimeForPairedPeer`）。`04a1cf6` 的关闭/撤销并发握手拒绝、`7a85f6d` 的项目读边界均随最新 `character4` 保留。
- **边界**：这是底层传输生命周期 API，不决定邻居、不选择路由、不保存任务许可或回执；宿主仍需在自己的租约/任务保护下调用，并处理事件丢失与重连重拨。`Node.Subscribe` 当前为进程内订阅，不跨重启持久化事件。

## 真实墙钟长稳采集（Issue #13）

`internal/mesh/soak_wall_test.go` 提供默认跳过的真实墙钟压测入口，不使用 `Config.Now` 或证书模拟时钟；普通 `go test` 不执行：

```sh
MESH_SOAK_RUN=1 \
MESH_SOAK_DURATION=25h10m \
MESH_SOAK_INTERVAL=10m \
MESH_SOAK_REPORT=/absolute/path/report.json \
go test -count=1 -timeout=0 -run '^TestMeshWallClockSoak$' ./internal/mesh
```

- 两个独立身份目录的真实回环节点配对后，先提交一个请求并**故意丢弃首次回复**（`Attempts=1`，`ReplyFault=dropFirstReply(kindSend)`）；随后只按原 `operationId` `Query`，持续核对 executor `writes/receipts` 保持 `1/1`，不重复执行。
- 整个运行期间保持一条独立认证 mux 会话；每 10 分钟在持久会话上发一次 control 心跳，并用 `Node.Query` 建立**新的真实 TLS 握手**（同时触发到期前 6 小时窗口的证书续期观察）。记录每次探测的证书序列号、`NotBefore/NotAfter`、`certRotations`、双方固定身份公钥指纹、`TrustedPeers`、持久会话是否存活、心跳/查询耗时、操作号、原始回执与计数。
- 报告每个探测周期原子写入 JSON（`state: running|passed|failed`、`probes[]`、`initialCertA/B`、`finalCertA/B`、`renewalObserved`、`identityUnchanged`、`peersUnchanged`、`persistentSessionKept`、`writes/receipts` 等）。计划时长 ≥25h 时，只有结束时双方 `certRotations` 都真实增长、身份/信任关系未变、持久会话未断且计数仍为 `1/1` 才标记 `passed`；短时长仅用于烟测，不宣称长稳。
- **第一次真实运行（被运行器中断，不计通过）**：`2026-12-23 19:16:06 +08:00` 启动的进程在 `23:16:06` 完成第 24 号探测（累计 25 个周期、约 4h）后被 DSH 后台 job runner 清理；报告 `.local/soak-real-20261223/report.json` 停留在 `state=running`，期间心跳/查询 25/25、`writes/receipts=1/1`、固定身份/信任未变、持久会话存活，证书尚未到 18h 续期窗口所以 `certRotations=1/1`。这是运行器生命周期中断，不是长稳失败或成功证据；脚本本身没有写 `passed`。
- **第二次运行（1h 后被 console Ctrl+C 中断，不计通过）**：`2026-12-24 12:31:46 +08:00` 以 `CREATE_BREAKAWAY_FROM_JOB` 启动 `25h10m`，在 `13:31:46` 完成 7 个探测周期后被 console Ctrl+C 终止（日志 `^CEXIT:-1073741510`；只经过 1h，尚未到 18h 续期窗口）；报告 `.local/soak-real-20261224/report.json` 停留在 `state=running`，期间计数 `1/1`、身份/信任/持久会话正常。该段同样只作中断前片段，不写 `passed`。
- **当前真实运行（第三次，无 console + 忽略 Ctrl+C）**：`2026-12-24 22:34:39 +08:00` 以 `CREATE_NO_WINDOW | CREATE_BREAKAWAY_FROM_JOB | CREATE_NEW_PROCESS_GROUP` 启动，并在启动器/子进程忽略 Ctrl+C/Ctrl+Break；PID `29888`，计划 `25h10m`（每 10 分钟探测），预计完成 `2026-12-25 23:44:39 +08:00`。报告写在 `.local/soak-real-20261224c/report.json`（被忽略的本地运行目录，不提交）。启动后首个探测通过：`state=running`、`writes/receipts=1/1`、`certRotations=1/1`、初始证书 A/B `NotAfter=2026-12-25T14:34:39Z`。**当前未到完成时间，不得宣称 #13 已通过或关闭**；需待报告 `state=passed` 后由 P4 核对宿主记录。该压测是同进程两身份回环的真实墙钟 TLS，不等同物理双机或宿主运行记录。在 Windows 上不要用受 4h 上限的后台 job 或共享 console 启动长跑；`go test` 命令应在持久服务/无 console 独立会话中运行，并保留报告。

## 公共接口接线点（交给角色 4）

```go
node, err := mesh.NewNode(mesh.Config{
    Dir: "运行目录", Node: "B/reviewer", Subject: "B", OwnerAudience: "owner",
    ListenAddr: "127.0.0.1:0", Executor: hostExecutor, OfferPolicy: policy,
})
// node 满足 contracts.Transport：Offer / Send / Query。
// node.Provider() 满足 contracts.Provider：List / Invoke(mesh.peers)。
```

- `Executor` 由宿主提供真实实现或适配器；生产路径应使用带真实许可、撤销、过期与持久回执的实现，不能把本包的假执行器带入产品。
- 本包没有调用 `contracts.TaskStore`、`Catalog`、`Approver` 或 `Draft`；这些仍由角色 4 在账本/桥接层接入。`mesh.propose`、`screen.request` 等后续能力未在目录中声明，避免空能力。
- `ReplyFault` 只用于测试/演示注入；生产配置必须为零值。

## 验证

```sh
go test -count=1 -v ./internal/mesh/...
go vet ./internal/mesh/...
go test -race -count=1 ./internal/mesh/...
go test -count=1 ./internal/contracts/... ./internal/bridge/...
```

`TestTwoProcessQueryAfterDroppedReply` 与 `TestTwoProcessBoundedResendRecoversDroppedReply` 用 `os/exec` 启动独立测试子进程作为接收端；子进程使用同一测试二进制运行 `TestMeshHelperProcess`，其 stdout 控制行带 `MESHCTL ` 前缀。父进程是发送端 A。两边有不同 PID、不同临时目录和各自的身份/信任文件。子进程的假执行器在第一次 `Accept` 提交后通过 `ReplyFault` 丢掉回复：

- 发送端 `Attempts=1`：`Send` 返回 `ErrOffline`（结果未知），接收端计数为 writes=1、receipts=1；随后 `Query` 取回 `committed` 且计数不变；显式重发同请求仍不增加写入。
- 发送端 `Attempts=2`：自动在新认证连接上重发同一请求，`Send` 返回 `committed`；接收端仍只有一次写入和一份回执。

其余安全用例覆盖：邀请/acceptance 篡改、过期、重放、防同名换钥；未配对节点和直接 TLS 连接无法触达 Executor；伪造 `From` 被拒绝；固定公钥与恶意监听端证书不匹配返回 `ErrDenied`；Offer 策略只收到认证主体且不生成许可；Executor 缺失返回 `ErrDisabled`；F1–F5 的 `committed/uncertain/denied/expired` 均原样传递。

### 本次运行记录（2026-12-23，Windows x64，Go 1.27.5）

工作目录为角色 2 的 `character2` 分支，使用本地下载的 Go 1.27.5、便携 WinLibs MinGW-w64 GCC 16.2.0（UCRT）与模块代理；没有设置或调用任何真实模型密钥。GCC 压缩包经官方发布 SHA-256 校验后解压到被忽略的 `.local/tools/mingw64`，仅通过本次进程环境设置 `CGO_ENABLED=1` 与 `CC`，未修改系统 PATH。

- 已同步最新基线 `9443dd2`（PR #24 已合并；本地 `character2` 与远端同步）。`go test -count=1 ./internal/mesh/... ./internal/contracts/... ./internal/bridge/... ./internal/bridge/synapse ./internal/learning/... ./internal/extensions/...`：通过。`internal/mesh` 共 45 个 `Test` 入口，其中 43 个正常活跃通过，`TestMeshHelperProcess` 仅子进程运行、`TestMeshWallClockSoak` 默认跳过（真实运行另启）；`contracts/contracttest`、`bridge`、`bridge/synapse`、`learning`、`extensions/devices` 基线通过。
- `go test -count=1 -cover ./internal/mesh/...`：语句覆盖率 76.8%（`internal/mesh/memorysync` 80.4%）。
- `go test -race -count=3 ./internal/mesh/...`：通过（CGO_ENABLED=1，MinGW-w64 GCC 16.2.0），包含并发证书续期、并发重发、双进程、mux 优先级/流控/续传与 StageStream 集成测试。
- 已并入 P4 的回归 `TestMuxCancelledPendingOpenDoesNotCloseOtherStreams`；`go test -count=10 -p 1 -tags=mesh -run '^TestMuxCancelledPendingOpenDoesNotCloseOtherStreams$' ./internal/mesh` 通过。
- N2 新增测试：`TestSignedAddressRecordMonotonicPersistenceAndReconnect`、`TestAddressRecordRejectsTamperExpiryFutureAndStrangers`、`TestRevokePeerClosesMuxSessionsAndBlocksStaleRepair`、`TestLANDiscoveryUpdatesOnlyPairedPeersAndReconnectAfterRestart`；覆盖地址持久化/重启/重连、篡改/过期/未来/陌生设备、撤销墓碑/活跃会话关闭/禁止静默重配/显式清除后重配、回环组播发现与陌生设备忽略。`GOOS=linux` 与 `GOOS=darwin` 交叉编译 `internal/mesh` 测试通过。
- 生命周期新增测试：`TestNodeSnapshotEventsAndCloseIdleGuard`（快照、会话开关/换址/撤销/清除事件、Reserve/活动流阻止误关闭、CloseIfIdle 与事件通道关闭）、`TestCloseIdleRacesStartingOpenWithoutClosingAcceptedStream`（并发起流与空闲关闭二选一，不出现已接受流被误断）；合入 P4 的 `TestMuxLifecycleDuringHandshake`、`TestCanceledSendPreservesCreditAndSequence`、`TestCanceledResumeCanRetryOnce`、`TestStalledAddressLeavesTimeForPairedPeer`；完整 mesh 套件 `-race -count=3` 通过。
- 宿主定向联测（`-tags mesh ./cmd/rhyax`）：`TestStationDiscoveryAfterPortChange`、`TestHostMuxResumeAndGuide`、`TestHostMuxRevokeWhileStalled`、`TestHostMuxPoolClose`、`TestPlanRestartAfterLostReceipt`、`TestSparseIntroduction`、`TestSparseBusyStreamThenColdRedial`、`TestSparsePressureAndProtection`、`TestSparseBackboneReplacement`、`TestSparseRetention`、`TestSparseRefillDeadline`、`TestSparseTopologyShift` 全部通过。**整仓 `-tags mesh ./cmd/rhyax` 中依赖 AppContainer 的 12 个工程沙箱用例因本机环境 `AppContainer SID: 0x80070005` 失败**（非 mesh 断言失败），其余通过；未声称全量宿主回归通过。
- `go test -race -count=1 ./internal/contracts/... ./internal/bridge/...`：通过。
- `go vet ./internal/mesh/... ./internal/contracts/... ./internal/bridge/...`：通过。

以上仅证明回环、合成样例、假执行器、`bridge.Inbox` 本地文件暂存与模拟时钟环境；没有真实局域网/Wi-Fi、物理双机、公网、NAT、Android、付费模型、真实宿主接线、真实媒体或真实 25 小时连续运行验证。

## 已知限制

- 每次 v1 RPC 仍新建一次 TLS 连接；多路复用走独立持久 `Session`。本切片的 mux 层未做应用层定时重传（TLS/TCP 保序可靠，断线走新会话 + `nextOffset` 续传），没有拥塞窗口/BBR、跨进程 outbox、流持久化或宿主 UI；没有接入真实物理网络/Android/媒体采集。
- 发现仅实现可选的局域网签名组播首片：没有 mDNS 兼容、可信设备介绍、多接口/多播路径选择、跨网会合/灯塔/中继；地址过期后不主动清除旧缓存，由宿主重新配对或后续发现更新处理。撤销是本机墓碑，不跨设备传播。
- 生命周期事件是进程内 best-effort 通知（满缓冲丢弃）；P4 已在 `character4` 的 `f2f6604` 中接入 `Subscribe/Snapshot/Reserve/CloseIfIdle` 到宿主目录与连接池（后续以宿主测试为准）。未执行真实双机换址/断流/撤权重启和真实 25h 长稳；上述仅为回环模拟与回环多进程证据。
- 真实墙钟长稳由可选 `TestMeshWallClockSoak` 采集；已启动的 25h10m 运行在完成前不构成证据。它使用真实 TLS/TCP 回环与真实时钟，但仍是单进程内两身份节点，不是物理双机或 P4 宿主运行记录。
- TLS 只使用 TLS 1.3 + Ed25519 临时证书；没有 OCSP/CRL/PKI。证书续期不等于信任撤销/轮换：后者属于后续角色 4 权限版本与角色 2 的邀请撤销流程。续期依赖节点时钟；严重时钟异常会按证书有效期拒绝并表现为离线，需要校时后由下一次握手恢复。
- 回环地址之外的暴露、NAT 可达性、防火墙、真实网络延迟和丢包未实测。
- `mesh.peers` 的在线探测是读取时短期探测，不是持续心跳；高延迟下可能短暂显示离线。
