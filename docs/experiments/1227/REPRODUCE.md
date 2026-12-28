# 复现与审计

[回到结论](README.md) · [文件校验清单](SHA256SUMS)

## 先看原始证据

前五个包只改了归档文件名，保留上次生成的包内容。旧包里若包含同名脚本或文档，以包内的当时版本解读对应数据。本轮的新策略、记录与结论单列在第六个包和同目录表格中。

| 包 | 记录 | 配套说明 |
|---|---|---|
| [01-wan.zip](archive/01-wan.zip) | 早期直连探测、传输摘要和对照 | [直连实验工具](../../natlab.md) |
| [02-audit.zip](archive/02-audit.zip) | 初始网络核查、虚拟网关和问题样本 | [网络核查](../../network-audit.md) |
| [03-recovery.zip](archive/03-recovery.zip) | 修订版故障、断点与重试记录 | [恢复联测](../../network-recovery.md) |
| [04-followup.zip](archive/04-followup.zip) | 传播开销、规模回归和真实公网样本 | [优化与公网复测](../../network-followup.md) |
| [05-adaptive.zip](archive/05-adaptive.zip) | 热点迁移、中心、长链及备用连接 | [自适应实验](../../network-adaptive.md) |
| [06-comparison.zip](archive/06-comparison.zip) | 本轮 306 个记录文件，含失败尝试、控制组、路由、切换、映射与模型输入 | [本轮结论](README.md) |

在仓库根执行。只复算无需管理员权限、外网、API、GPU 或设备配对。选择空目录解压，避免混入上轮文件。以下用 Python 3.14，校验工具使用 GNU sha256sum。

```sh
(cd docs/experiments/1227 && sha256sum -c SHA256SUMS)
python3 -m zipfile -e docs/experiments/1227/archive/06-comparison.zip .local/readback/raw
python3 scripts/net-compare.py .local/readback/raw .local/readback/results
for name in blocks phases routes recovery handover lease lag risk schedule
do
  cmp ".local/readback/results/$name.csv" "docs/experiments/1227/$name.csv" || exit 1
done
cmp .local/readback/results/playback.html docs/experiments/1227/playback.html
cmp .local/readback/results/routes.html docs/experiments/1227/routes.html
python3 scripts/test_net_route_report.py
```

可以直接打开 playback.html。切换轮次、观察设备和时间，查看瞬态与最终状态。断网按各自的连通分量判定。原始观测约每秒一次，时间轴没有在两个采样点之间生成新事件。另一个 routes.html 对比同轮不同策略。负对照测试只修改临时解出的副本，分别验证伪造重复标记、缺失一跳、发送摘要损坏和缺少最终回执都会被拒绝。

若已安装仓库前端依赖和 Chrome，可在解压目录所在平台另跑渲染器。封存的四份 *-ui.jsonl 是原运行的输出，离线重算脚本不会假设浏览器已装好。

```sh
node scripts/net-audit-ui.mjs .local/readback/raw/control .local/readback/raw/controlhard .local/readback/raw/retest .local/readback/raw/retesthard
node scripts/net-compare-ui.mjs .local/readback/results
```

## 怎么对账

- 控制组 control、controlhard，复测组 retest、retesthard。每组 events.log 是编排端记录，编号日志来自各工作台，main.log 和 spare.log 来自灯塔。transfer.csv 记录校验前缀、续传位置和是否人工重试。程序在节点日志里另核对发出和接收摘要、执行次数与结果。严格模式比较所有有向边，最后一段连续正确的样本至少为两次。
- 第一批 route1–3、random1–2、open1–2。第二批 short1–3、strict3–4、clear3–4。两批三类环境依次对应站点互封、随机映射、开放。种子与策略数从 events.log 验证。有效载荷按阶段和块序号生成，算法可从 [逐块核验脚本](../../../scripts/net-route-report.py) 独立重建。
- 选一条 blocks.csv。按 run 找目录，按 block 在 1.log 查 sample 和 try，在路径上各节点查 hop，在 4.log 查 commit。块号等于阶段 × 100 加策略 × 20 加序号。0 代表现有策略，1 代表最多四跳，2 代表限一台邻居。path 字段写逻辑节点序列，1-4 可能是直连也可能经灯塔，要一起看 lighthouse 列。elapsed_us 包含前面失败的等待，不能再加一次。示例为 route1 的块 120，第一次经 7 失败，第二次经 2、8、5 成功。
- handover1.log 存逐块地址与回显、会话数、时延、丢包计数。lease3.jsonl 保存固定实验元组的 MAP 原始帧、响应、规则和投递结果。model 下的 JSONL 是图、候选池、备用对、故障集合和每次心跳的到达与本机延迟。模型输出再生成时要求逐字节匹配。
- model/schedule.jsonl 中每个 trace 项依次为发出时间、块序号、路径号、确认或超时的时间、是否被丢弃，时间单位为微秒。两条路径的环境参数和随机种子见 [双路径模型](../../../scripts/net-multipath-replay.py)。
- 夹具密钥、真实用户材料、设备档案、编译产物和全局环境变量均不入包。保留的是实验定义、完整采样日志和可核验的摘要。没有采集业务报文明文、整机抓包或真实用户的推理过程。

## 重建网络

实测使用 Windows x64，Go 1.27.5 交叉编译，CGO 关闭。WSL2 Linux 6.18.33.2，Python 3.14.6，nftables 1.1.3，iproute2，util-linux 的 unshare 和 nsenter。Windows 用 Python 3.15.2、Node 24.12.0 与 Chrome 复算。每次进入独立的用户和网络命名空间，路由器使用 veth、网桥、conntrack 和 nftables，不动宿主网络。单工作台 GOMAXPROCS 为 2。无需真实灯塔。若系统不支持非特权网络命名空间，应在支持这些特性的测试机执行。

在已准备好 Go 依赖的 Linux 环境，从仓库根执行。新的输出目录必须不存在。二进制基线取 256553a，第一批使用 944e6ff 对应夹具，第二批使用 7d63cf2。当前夹具同时保留两批入口，仅在第二批开启 --bounded。复跑工具按顺序执行，原始实验中控制组、路由和编译有部分并行。延迟、端口分配、核内随机丢包和加密随机数不承诺一致。

```sh
mkdir -p .local
git worktree add --detach .local/net-1227-base 256553a
export GOOS=linux GOARCH=amd64 CGO_ENABLED=0
(cd .local/net-1227-base && go test -tags=mesh,netaudit -c -o ../compare-old ./cmd/rhyax)
go test -tags=mesh,netaudit -c -o .local/compare-new ./cmd/rhyax
python3 scripts/net-compare.py .local/repeat/raw .local/repeat/results --run .local/compare-new --baseline .local/compare-old
```

只复跑一个条件也可以。下面是同一对设备受阻、加入第三种短路线策略时的一轮。

```sh
export PATH=/usr/sbin:/usr/bin:/bin
unshare -Urn python3 scripts/net-audit.py .local/compare-new .local/one/short1 --sites 3 --seed 2771 --unique --mapping plain --drop-input --routes filtered --bounded
python3 scripts/net-route-report.py .local/one/short1 --out .local/one/summary
```

## 修订经过和失败样本

1. 站点互封后仍有经第三站的可用路径。7 号设备断线后，第一批连续三轮在旧路径上等约 1.1 秒。未抹掉失败记录，第二批让三种策略在同轮轮换，控制额外跳数、载荷和尝试时长。短路线仍有一次超时，见 short3 的块 144。
2. 搭建 MAP 夹具时最初用了 nft 保留字 fwd 作链名，规则未装入，lease1.jsonl 为空。第二次在发送主机 OUTPUT 注入丢包，sendto 返回 EPERM，lease2.jsonl 只有两个完成的样本。把阻断放在网关 DNAT 之前，第三次才得到完整的 12 轮。前两次保留作排障记录，不进汇总。映射撤销后只对新的五元组验证。
3. 首次跨系统复算发现回放页面在 Windows 与 Linux 相差 136 个回车符，已固定按 LF 生成，加入双路径补充实验后再次复算，九份 CSV 和回放一致。
4. 单一最短路没有纳入中间设备带宽与占用率。使用当前站点观测生成候选，不允许中间节点建立嵌套灯塔中继。传输计量仅覆盖应用层分块及已记录的逐跳调用，不能把净荷节省比解释为账单节省比。

### 原始测试二进制 SHA-256

用于标识当次编译输出。构建目录、Go 工具链和版本元信息可能影响重编译摘要。归档包及各表的完整性另以 SHA256SUMS 为准。

```text
808effd0e1f7d7832765bed168951c587a1363fe032d74fe66307a8a5a0ec46e  baseline
a4e4180bc7e4738a11ec2bf84791c84efb807695f71d7c3ce67d1f3235dc3449  first-routes-and-retest
1b90f1360ce7c2512e2fad2c02e8c4fce8673189cce8826d6a1c085d1fa2648d  quic-handover
a73b73b8dbcbf2e37220964df0e40990bda8286234fbc99e6118722a50667fb9  three-policies
```
