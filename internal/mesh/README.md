# 角色 2 · internal/mesh 首个可独立验收切片

对应 [角色 2 任务文档](https://github.com/doc66666/Rhyaxon/blob/497af1f8e5b8433b3805affda23870d045cc4122/docs/plan/mesh.md) 的 **N1 · 本机双进程** 与 [公共接口 v1](https://github.com/doc66666/Rhyaxon/blob/497af1f8e5b8433b3805affda23870d045cc4122/docs/plan/contracts.md)。本目录只依赖 Go 标准库与 `internal/contracts`，不修改 `internal/rhyax`、`internal/workspace`、`internal/sandbox`、`internal/pool` 或本机 HTTP 入口。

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

## 明确仍是模拟、后续或未实现

- **模拟/受控环境**：双进程在 `127.0.0.1` 回环上完成配对、TLS、发送、丢回执、查询；`ReplyFault` 在假 Executor 成功后故意不写回复，模拟“写完丢回执”。接收端使用 `contracttest.Executor` 内存假执行器；没有真实文件落盘或真实 Rhyax 运行时接入。
- **没有实现**：mDNS、跨网发现、Lighthouse/中继、AutoNAT、DCUtR/打洞、QUIC、长连接多路复用、持久发件箱、Android/Flutter、WebRTC/媒体、Boss 计划图、蜂群、文件分块传输。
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

### 本次运行记录（2026-12-19，Windows x64，Go 1.27.5）

工作目录为角色 2 的 `character2` 分支，使用本地下载的 Go 1.27.5、便携 WinLibs MinGW-w64 GCC 16.2.0（UCRT）与模块代理；没有设置或调用任何真实模型密钥。GCC 压缩包经官方发布 SHA-256 校验后解压到被忽略的 `.local/tools/mingw64`，仅通过本次进程环境设置 `CGO_ENABLED=1` 与 `CC`，未修改系统 PATH。

- `go test -count=1 ./internal/mesh/... ./internal/contracts/... ./internal/bridge/...`：通过。`internal/mesh` 共 23 个 `Test` 入口，其中 22 个实际执行通过，`TestMeshHelperProcess` 只在父测试启动的子进程中运行、普通列表中被跳过；`contracts/contracttest` 与 `bridge` 基线通过。
- `go test -count=1 -cover ./internal/mesh/...`：语句覆盖率 79.0%。
- `go test -race -count=3 ./internal/mesh/...`：通过（CGO_ENABLED=1，MinGW-w64 GCC 16.2.0），包含并发证书续期、并发重发与双进程测试。
- `go test -race -count=1 ./internal/contracts/... ./internal/bridge/...`：通过。
- `go vet ./internal/mesh/... ./internal/contracts/... ./internal/bridge/...`：通过。

以上仅证明回环、合成样例、假执行器与模拟时钟环境；没有真实局域网/Wi-Fi、公网、NAT、Android、付费模型、真实文件落盘或真实 25 小时连续运行验证。

## 已知限制

- 每个 RPC 新建一次 TLS 连接，适合 N1 的双进程闭环；高并发长连接多路复用、流优先级、断线续传是 N2 的后续工作，本包不宣称已经实现。
- TLS 只使用 TLS 1.3 + Ed25519 临时证书；没有 OCSP/CRL/PKI。证书续期不等于信任撤销/轮换：后者属于后续角色 4 权限版本与角色 2 的邀请撤销流程。续期依赖节点时钟；严重时钟异常会按证书有效期拒绝并表现为离线，需要校时后由下一次握手恢复。
- 回环地址之外的暴露、NAT 可达性、防火墙、真实网络延迟和丢包未实测。
- `mesh.peers` 的在线探测是读取时短期探测，不是持续心跳；高延迟下可能短暂显示离线。
