# 0.5.1 任务生命周期实验

日期为 2026-12-29。基线 [v0.5.0](https://github.com/doc66666/Rhyaxon/tree/v0.5.0)，实验在独立 Windows x64 工作树运行，使用 Go 1.27.5、mesh 构建和既有 #33 网络试验台。未更新其他客户端。配套 [迁移说明](../../client-migration-0.4.12-to-0.5.1.md)。

## 要验证的假设

0.5.0 将任务有效期、网络等待、允许恢复的时间和执行请求的时间绑在一起。只调大 12 分钟常量会把故障推迟，排队长于有效期时仍会丢失派发机会。改造后让任务由状态驱动，网络调用各自有时延预算，明确授权到期和工程写入租约仍独立生效。验收要求为跨过旧边界后真正交付、恢复没有重复派发、手动暂停不会自行解除、前台对话在忙碌期间完成、第二项任务能被接收。

## 方法与对照

同一个测试进程内的四个节点分别扮演 A 笔记本、B 云电脑、C 服务器、D 手机。A–C 直连，B、D 的 UDP 入站由测试 overlay 注入丢包，经过测试灯塔中继，B 的目标往返时延由 230 ms 变为 270 ms。B 与 C 首尾均未互相配对。A、B、C 使用 GPT，D 用来观察网络。仅在测试构建使用 [filter.py](filter.py)。不能由此推算跨运营商打洞率、实体手机表现或真实四机的断电恢复能力。

使用 OpenAI Responses，模型 gpt-6.2-sol，推理强度 high。每轮并发下发司南、前台聊天和蜂群，记录模型调用、返回码、时间与用量。为了在可控费用下复现长等待，测试层收到真实模型应答后延迟交付，使用真实时钟。表内延迟属于故障注入，不能算作模型持续思考时间。另用持续工作模型每 200 ms 递增一次计数。每轮调用预算和测试进程看门狗只存在于试验台。

|场景|延迟交付|聊天 ms|第二项提交 ms|总耗时 s|调用|结论|
|---|---:|---:|---:|---:|---:|---|
|[soak](trials/soak/tasks.json)|15m30s|3465|22|971.353|4|纠正前分工阻塞，保留失败|
|[repeat](trials/repeat/tasks.json)|15m30s|5123|25|972.909|7|通过|
|[cut](trials/cut/tasks.json)|15m15s|2835|14|961.017|7|通过|
|[ledger](trials/ledger/tasks.json)|15m10s|2924|13|959.346|7|通过|
|[recover](trials/recover/tasks.json)|7m0s|4478|15|467.965|7|通过|

完整的 [复算指标](metrics.jsonl) 包含每轮输入、命中缓存和输出 token。共发出 32 个真实请求，记录输入 132800 token，其中缓存 96329，输出 9518。不含任何密钥或认证头。每轮目录含任务输入、虚拟设备身份、链路和进度原始事件、前台消息、两张任务图及各步输出。请求只记录测试目标、大小、时间与用量，不保存认证头或隐藏推理。

- **有效期冲突**。最早的 [持续负载](checks/wall.log) 在 16 分钟后仍能完成原工作和等待蜂群，司南却在规划校验失败。[soak](trials/soak/sinan.json) 也在空步骤阶段阻塞。旧的执行时限已移除，设备档案的 15 分钟缓存仍在影响对规划输出的校验。将规划视图的时间固定在取样时，实际派发时重新查询身份、能力与权限。只有同一自有设备、同一指纹和档案版本且没有未决操作才允许替换自动接单凭据。显式授权不自动延期。
- **复验**。保持相同业务输入和延迟的 [repeat](trials/repeat/sinan.json) 验证了东、西区合并分钟可用率，蜂群识别重定向环。独立核算为有效 7080 分钟、故障 63 分钟、可用率 99.110%，达到 99.10%。[ledger](trials/ledger/sinan.json) 按最大版本去重并逐单计算费用，净额 2384 分、手续费 36 分，未达到 2400 分。蜂群检测出 F、G、H、K 在环上，I、J、L 受阻。两次前台回复都在释放等待前完成。
- **真实切断本地中继连接**。[cut](trials/cut/events.jsonl) 和 [recover](trials/recover/events.jsonl) 在 B 执行时关闭对应 TCP 连接，35 秒内拒绝重新登记，分别在 39.227 秒和 39.225 秒后建立新连接。原步骤从 running 转 recovering，再找回原回执。每次仅观察到 1 次 B 模型请求。甲仓 2902 分、乙仓 3500 分，合计 6402 分，未达 6500 分。蜂群的关键路径为 A、C、E、G，共 20 天。两轮都使用默认不限并发。
- **持续工作、排队、暂停**。[复跑实钟日志](checks/wall-final.log) 持续 16 分钟，后台并行上限为 1。检查持续工作、排队蜂群、司南依次完成，暂停项保持到明确恢复，四次执行没有重复。
- **重启与边界**。[竞态检测](checks/race.log) 由子进程落盘后直接退出，父进程从同一目录重开，验证排队和手动暂停。另有协调端重启查询原远端回执、接单前掉线、远端取消、19 步、65 条补充、135009 字节中文跨块重组、旧有限记录等测试。[执行端测试](checks/bridge-final.log) 重建回执服务，检查原设备、身份变化、配对变化、错误尝试和分块读取。已返回的文本可按原身份领取，未完成的外部副作用仍需核对。
- **稀疏组网**。[48 节点](checks/scale.log) 完成 2574 次热点读取，三组热点重置均为零，18 次切断全部恢复。570 次重复偶发访问有 270 次重拨。另有 [16 节点工程断线接管](checks/flood-rerun.log) 验证实际源码传输及下游 node 测试。本轮未以增加常驻连接换取恢复。

## 测试过程与未覆盖项

分组首轮共 249 个顶层测试。229 通过、17 跳过、3 失败。初始整包串行执行超出试验台的 20 分钟预算，改为三组完整枚举。故障演练原来从任务截止值计算测试计时，零值立即过期，改用测试上下文。并行探测原测试把失败起点放在先前成功之前，修正事件顺序后再做 100 次回归。工程候选测试区分自动稀疏筛选和显式选择，保留末位专长匹配。三个失败项均已定向复跑，另补接单前恢复测试。组内默认跳过的实钟测试单独执行。

[逐项回归和重跑历史](checks/regression.csv) 合并去重后 234 通过、16 跳过、0 未解决失败。跳过包括需显式启用的真机 GPU、特定 MCP、跨公网和额外付费测试。内部包、[最终重点复测](checks/accept.log)、[vet](checks/vet.log)、客户端编译和 [安装器自检](checks/selfcheck.log) 另列。分阶段构建依次补上档案时效修正、主动恢复和未交付回执持久化。最后一轮 recover 使用含持久化的候选版。早期失败、修正前后的时间和结果均保留。

明确边界包括旧端的截止语义、通信帧容量、发起方约定的有限授权、工程防双写租约、手动终止和非幂等操作的未知结果。可继续优化断网高峰时的重拨率，增加断电中断写盘、跨运营商和异版本实机验证。当前实测不能保证任意第三方操作都能恰好执行一次。

## 复算与重跑

在本目录运行 `python -X utf8 verify.py`。仅用 Python 标准库，按固定样本重算数字和图结果。它会断言历史失败确实发生，所有后续候选轮次成功。需要复核开发过程时可按各轮相对毫秒值合并 events.jsonl，模型请求 n 与响应 n 一一对应。

从仓库根目录运行以下命令即可做无付费的边界测试。

```powershell
go test -race -tags mesh -count=1 -run 'TestDurable|TestReceiptAutoRestart|TestStoredReplyReconnect|TestAdmissionIsNotExecutionLifetime' ./cmd/rhyax ./internal/bridge
$env:RHYAX_WALL_TEST='16m'
go test -tags mesh -count=1 -timeout=22m -run '^TestDurableWall$' -v ./cmd/rhyax
```

需要另行付费的复测使用独立目录，将 filter.py 放在实验目录生成 overlay，把一轮 tasks.json 复制成同级 case.json。通过进程环境提供 RHYAX_API_KEY。关闭模型调用可将模式改成 network 做连通性预检。旧版失败结果保留为对照，当前版本重跑相同输入预期成功。

```powershell
$lab=Join-Path $PWD '.local/lifetime-lab'
New-Item -ItemType Directory -Force $lab
Copy-Item docs/experiments/lifecycle-051/filter.py $lab
Copy-Item docs/experiments/lifecycle-051/trials/cut/tasks.json "$lab/case.json"
python "$lab/filter.py"
go test -tags 'mesh netaudit plantrial' "-overlay=$lab/filter.json" -c -o "$lab/measure.exe" ./cmd/rhyax
$env:RHYAX_LOCAL33_DIR="$lab/case"
$env:RHYAX_LOCAL33_LOSS='1'
$env:RHYAX_LOCAL33='parallel'
$env:RHYAX_TRIAL_NODE='B'
$env:RHYAX_TRIAL_DROP='1'
$env:RHYAX_TRIAL_HOLD='15m15s'
& "$lab/measure.exe" '-test.timeout=26m' '-test.v' '-test.run' '^TestIssue33LocalGPT$'
```

排队和暂停使用 repeat 或 ledger 的输入，把延迟节点改为 A，断线开关改为 0，并按上表设置延迟。每次复测使用新目录，保留上一轮数据。
