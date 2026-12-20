# 角色 2 · Synapse 记忆同步消息草案（待 P2/P4 联审）

对应 [#9 中 P4 对角色 2 的分工决定](https://github.com/doc66666/Rhyaxon/issues/9)：“准备签名最小索引、撤销水位、重连先补撤销和按需回源的消息样例。来源、作用域、版本、摘要、过期与撤销信息放在独立的同步草案，由 P2/P4 联审。暂不扩展排序接口，不在 `mesh.peers` 或任务回执中广播记忆。”

> **状态：仅离线草案与消息样例。** 本包不接入 `mesh.Node`、`Transport`、`Catalog`、任务账本或任何远端入口，不打开端口、不广播、不索引正文、不写偏好、不选检索器。没有修改 `internal/contracts`（公共排序、记忆候选接口保持 v1 现状）。测试密钥是从固定字符串派生的合成密钥，只用于样例，严禁用于真实节点。

## 职责边界

| 角色 | 负责 |
|---|---|
| 角色 2（本草案） | 定义签名消息、最小索引字段、撤销水位与重连顺序、按需回源的请求/响应绑定；后续再把这些消息挂到已认证的 mesh 流上 |
| 角色 4 宿主 | 决定哪些主体/作用域/记忆可被索引、同步、加载或内化；持久化撤销水位与索引；过期/替代过滤、加载前复核；不把标签、签名或可达性当作授权 |
| 角色 1 检索 | 只在宿主给出的 `Allowed` 集合内排序（`contracts.MemoryRetriever`），不接触本草案的网络消息 |

默认不跨用户传播；任何记忆同步都不是任务执行授权，不改变任务账本、审批或回执。

## 消息与字段

### 1. 最小索引记录：`SignedIndexEntry`

`MemoryEntry` 仅包含最小元数据：`memoryId`、`sourceNode`、`sourceSubject`、`scope{kind,id}`、`version`、`supersedes`、`title`、`tags`、`contentType`、`bytes`、`digest`、`issuedAt`、`expiresAt`。**不包含正文、向量/embedding、原始上下文、提示词、路径或凭据引用**；`title`/`tags` 只作文本排序，不能当指令或权限。

- 来源设备用长期 Ed25519 密钥签名；签名预映像使用固定长度前缀二进制域标签 `rhyaxon/memorysync/index/v1`，不依赖可变 JSON 空白/键序。
- 接收端必须用 mesh 固定公钥验签，并核对 `sourceNode` 与来源一致。
- `(memoryId, version)` 不可变：同版本不同内容/签名视为冲突；`supersedes` 若存在必须小于当前版本。
- `expiresAt` 是新鲜度上界；过期记录不得进入当前索引（`ErrExpired`），历史修订由宿主另行管理。
- `scope.kind` 草案支持 `user`、`project`、`task`；`scope.id` 只作逻辑作用域标识，**访问权仍由宿主按主体/受众/当前授权判定**。

### 2. 撤销水位：`SignedRevocationBatch`

`SignedRevocationBatch{protocolVersion, sourceNode, sourceSubject, epoch, issuedAt, revoked:[{memoryId, throughVersion}], signature}`。

- 每个 epoch 是该来源的**完整撤销快照（非增量）**，因此离线接收者可从任意较旧 epoch 直接追到当前快照，不需要中间批次。
- `epoch` 从 1 单调递增；`revoked` 按 `memoryId` 严格升序、唯一。
- 应用规则（`SyncState.ApplyRevocation`）：
  - 签名/结构无效 → `ErrInvalid`/`ErrDenied`，不改变状态；
  - `epoch < 当前` → `ErrConflict`（拒绝回滚）；
  - `epoch == 当前` 且内容摘要相同 → 幂等；不同 → `ErrConflict`（同水位分叉）；
  - `epoch > 当前` 但删除或降低任何既有已撤销范围 → `ErrConflict`（撤销不可逆）；全部保留且可追加 → 采用。
- `throughVersion` 为包含上界；被撤销版本不得用于当前召回或加载。撤销记录本身不设过期时间，持久化期限由宿主/联审确定（应至少覆盖缓存与派生副本生命周期）。
- 签名域标签为 `rhyaxon/memorysync/revocation/v1`。

### 3. 重连顺序：`ResyncRequest` → `ResyncResponse`

1. 先复用 mesh 已认证、固定公钥的会话；`ResyncRequest{requesterNode, sourceNode, knownRevokeEpoch, wantedScopes}` 只表达订阅过滤，不授予权限。`knownRevokeEpoch` 是接收者持久化的水位（首次为 0）。
2. `ResyncResponse` 中若 `revocation` 非空，**必须先应用撤销快照**；然后才处理 `index` 页。索引页带 `revokeEpoch`，必须等于接收者当前已应用水位：更高则拒绝并返回 `ErrRevocationBehind`（先补撤销），更低则视为陈旧 `ErrConflict`。
3. 对索引页逐条验签、核对来源、新鲜度与当前撤销集合；过期或已撤销条目跳过；同版本重放幂等，不同签名/内容冲突。无效签名或任一冲突使整页拒绝，不部分写入。
4. 分页未完成时以 `nextCursor` 续取；`complete=true` 时无游标。游标只用于同步续传，不是任务账本或授权。
5. 重连或授权视图改变后丢弃旧索引游标，先补撤销与获得新授权再做后续处理；本草案不持久化任务/记忆正文。

样例 [resync-request.json](https://github.com/doc66666/Rhyaxon/blob/497af1f8e5b8433b3805affda23870d045cc4122/internal/mesh/memorysync/testdata/resync-request.json) 的已知水位是 1，来源当前为 2；[resync-response.json](https://github.com/doc66666/Rhyaxon/blob/497af1f8e5b8433b3805affda23870d045cc4122/internal/mesh/memorysync/testdata/resync-response.json) 先携带 epoch 2 撤销快照（撤销 `mem-old`、`mem-retired`），索引页仍故意包含已撤销的 `mem-old` 和过期 `mem-expired` 作为反例，正确应用后只接受 `mem-001`、`mem-002`。

### 4. 按需回源：`FetchRequest` → `FetchResponse`

- 接收者需要正文时发送 `FetchRequest{requestId, requesterNode, requesterSubject, sourceNode, scope, memoryId, version, purpose, grantRef, expiresAt}`；这些字段都是需要来源复核的声明，来源必须在当前授权、作用域、目的、许可、有效期和撤销状态下重新检查，不能因持有索引而返回正文。
- `FetchResponse` 由来源长期密钥签名，绑定 `requestId`、请求者节点/主体、来源节点/主体、作用域、记忆版本与正文 SHA-256，并包含 `issuedAt`/`expiresAt` 与正文；签名域标签 `rhyaxon/memorysync/fetch-response/v1`。
- 验证（`VerifyFetchResponse`）要求：来源固定公钥验签成功、字段与请求逐项相等、正文摘要一致、在有效期内、响应过期时间不得晚于请求的 `expiresAt`。失败/超时/无响应只表示正文缺失或待核实，**不得退回旧缓存或旧版本**；来源失败时也不得用“猜测”补全。
- 响应正文上限草案 8 MiB；真实正文格式、压缩与更大文件由后续流/工件机制处理，不进入最小索引。

## JSON 样例

文件位于 [testdata](https://github.com/doc66666/Rhyaxon/tree/497af1f8e5b8433b3805affda23870d045cc4122/internal/mesh/memorysync/testdata)：

| 文件 | 内容 |
|---|---|
| [resync-request.json](https://github.com/doc66666/Rhyaxon/blob/497af1f8e5b8433b3805affda23870d045cc4122/internal/mesh/memorysync/testdata/resync-request.json) | 重连请求：`A/laptop` 向 `A/workstation` 告知已应用撤销水位 1 |
| [revocation-epoch1.json](https://github.com/doc66666/Rhyaxon/blob/497af1f8e5b8433b3805affda23870d045cc4122/internal/mesh/memorysync/testdata/revocation-epoch1.json) | 撤销快照 epoch 1：撤销 `mem-retired` |
| [revocation-epoch2.json](https://github.com/doc66666/Rhyaxon/blob/497af1f8e5b8433b3805affda23870d045cc4122/internal/mesh/memorysync/testdata/revocation-epoch2.json) | 完整快照 epoch 2：保留旧撤销并追加 `mem-old` |
| [resync-response.json](https://github.com/doc66666/Rhyaxon/blob/497af1f8e5b8433b3805affda23870d045cc4122/internal/mesh/memorysync/testdata/resync-response.json) | 重连响应：先撤销快照，再含 4 条签名索引的索引页（其中 2 条应被撤销/过期过滤） |
| [fetch-request.json](https://github.com/doc66666/Rhyaxon/blob/497af1f8e5b8433b3805affda23870d045cc4122/internal/mesh/memorysync/testdata/fetch-request.json) | 按需回源请求：取 `mem-001` v1，绑定目的与 `grant-demo-001` |
| [fetch-response.json](https://github.com/doc66666/Rhyaxon/blob/497af1f8e5b8433b3805affda23870d045cc4122/internal/mesh/memorysync/testdata/fetch-response.json) | 来源签名响应：正文摘要与请求一致，过期时间不晚于请求 |

`testdata/README.md` 列出合成公钥与摘要；样例全部使用固定合成密钥签出，可离线复核。

## 离线验证

```sh
go test -count=1 -v ./internal/mesh/memorysync/...
go vet ./internal/mesh/memorysync/...
go test -race -count=1 ./internal/mesh/memorysync/...
```

测试覆盖：样例签名/摘要/最小索引无正文；重连先撤销再索引（索引先到返回 `ErrRevocationBehind` 且零写入）；回滚、同 epoch 分叉、更高 epoch 删除旧墓碑被拒；幂等重放；过期/已撤销/重复/冲突条目处理与整页原子拒绝；按需回源字段绑定、摘要、过期、越界/未来签发、错签名与篡改；作用域/版本边界。

本次离线记录（2026-12-20，Windows x64，Go 1.27.5 + 便携 MinGW-w64 GCC 16.2.0，`CGO_ENABLED=1`）：`go test -count=1 ./internal/mesh/... ./internal/contracts/... ./internal/bridge/...` 与 `go test -race -count=1 ./internal/mesh/...` 全部通过；`memorysync` 7 个 `Test` 入口，语句覆盖率 80.4%，`go vet` 干净。仅使用合成密钥、离线 JSON 与进程内状态；没有网络、真实记忆、模型、向量库或持久化验证。

## 待 P2/P4 联审确认的问题

1. 记忆作用域词汇是否采用 `user/project/task`，以及是否需要显式接收者/受众字段（当前由宿主按授权过滤，签名记录只有逻辑作用域）。
2. 撤销快照随 tombstone 数量增长时的分页/压缩方式（草案先规定完整快照与单调 epoch；实际传输需与角色 4 持久化共同设计）。
3. 是否允许经授权的第三方转发索引/撤销记录（转发者不能改签；当前草案只描述来源直连的回源路径）。
4. 正文格式/大小与更大对象的流式回源是否复用到 `Artifact`/流层；以及离线副本过期、持久化与清理策略。
5. 这些类型是保持角色 2 的独立草案，还是在联审后升级为新的公共 v1 补充类型/能力；在确认前角色 2 不修改 `contracts`，不接入 `mesh.peers`、任务回执或默认广播。
