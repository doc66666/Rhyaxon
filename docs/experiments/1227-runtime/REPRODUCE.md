# 传输连续性实验复核

[结论](README.md) · [原始日志](network-logs.zip) · [文件清单](SHA256SUMS) · [每次接收](files.csv) · [各节点采样](nodes.csv) · [按轮统计](runs.csv) · [成对差值](pairs.csv)

## 在仓库根复算

```sh
(cd docs/experiments/1227-runtime && sha256sum -c SHA256SUMS)
python3 -m zipfile -e docs/experiments/1227-runtime/network-logs.zip .local/readback-mob/raw
python3 scripts/net-continuity-report.py .local/readback-mob/raw .local/readback-mob/rebuilt
for f in runs.csv files.csv nodes.csv pairs.csv replay.html
do
  cmp ".local/readback-mob/rebuilt/$f" "docs/experiments/1227-runtime/$f" || exit 1
done
```

解压至空目录。复算只依赖 Python 标准库。每轮有驱动的 events.log、每台工作台的序号日志和两台灯塔日志。驱动在临时目录交换邀请、测试屏障、授权引用和期望摘要。测试文件按作业序号确定性生成，通过真实网络协议拉取，接收端从已提交的收件箱重读并比对长度和完整 SHA-256。日志中的 16 位十六进制只用于配对核查。临时信任库、私钥及文件正文不进档案。

复算脚本核查每个进程退出、每份文件的唯一发送和接收、路径字节和、工作节点调用次数、派发回执、无人工重试，以及基线和实验组是否逐项使用相同端点、大小和摘要前缀。复算还检查起读位置严格递增，具体数值见 files.csv 中的 offsets。每轮日志里 attempt 在读取结束时统一打印，时间戳不能用作开流时刻。

## 编译与场景

环境使用 Windows x64 上的 Go 1.27.5 交叉编译，WSL2 内核 6.18.33.2、Python 3.14.6、iproute2 6.14.0、nftables 1.1.3。每组单独 unshare，内部为每台设备及路由器再建网络命名空间。只使用保留测试网段，不依赖公网或模型服务。每个工作台 GOMAXPROCS=2。采集时最多两组并行，调度和端口随机性会影响时间及控制报文，种子只控制配对顺序。

| 标识 | 对应版本 | 用法 |
|---|---|---|
| base | 167b300 | 0efca24 的生产代码加同一套观测代码 |
| new | ea385da | 首次接入，普通切网、邻居离线和严格映射的三轮配对 |
| fixed | 439e2bd | 修复流量计数、停滞回收及冷却后复测邻居离线，补做反复切网和集中负载 |
| retry | 9fd76d7 | 放宽仍有活跃流的旧路径迁移资格，重放 cycle。只有本轮用 retry 标识 |
| hold 与 upstream 的 fixed | 2e53771 | 生产代码同 9fd76d7，增加并发屏障。对应基线仍用 0efca24，拷入 2e53771 的 network_namespace_mesh_test.go 和 audit_role.go |
| hold 的 control、long | 同 hold 的 base、fixed | 额外保留 60 秒无业务观察，只与彼此比较 |
| pilot | 接入中的工作树 | 两次仪器预跑，保留原始记录，不计入比较。早于 ea385da 的连接热度回填和迁移错误计数完善 |

用最终版 Python 驱动运行各个版本的二进制。早期驱动没有 cycle 和 pressure 两个选项，部分普通切网的 events.log 没有 new-source 标记。复现时在有 ip、nft、ping、nsenter、unshare 的 Linux 环境里执行。示例将输出写入新的目录。

```sh
set -eu
root="$PWD"
mkdir -p .local/repro-mob
out="$root/.local/repro-mob"
build() {
  git worktree add --detach "$out/src-$1" "$2"
  (cd "$out/src-$1" && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go test -tags=mesh,netaudit -c -o "$out/$1" ./cmd/rhyax)
}
build base 167b300
build new ea385da
build fixed 439e2bd
build retry 9fd76d7
build latest 2e53771
git worktree add --detach "$out/src-control" 0efca24
for f in cmd/rhyax/network_namespace_mesh_test.go internal/mesh/audit_role.go
do
  cp "$out/src-latest/$f" "$out/src-control/$f"
done
(cd "$out/src-control" && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go test -tags=mesh,netaudit -c -o "$out/control" ./cmd/rhyax)
trial() {
  mapping=plain
  if [ "$1" = strict ]; then mapping=random; fi
  binary=$4
  case "$1-$4" in
    hold-base|upstream-base) binary=control ;;
    hold-fixed|upstream-fixed) binary=latest ;;
  esac
  unshare -Urn python3 scripts/net-audit.py "$out/$binary" "$out/raw/$1-$2-$4" --continuity "$1" --seed "$2" --sites "$3" --unique --mapping "$mapping" --drop-input
}
for seed in 341 342 343
do
  sites=12
  if [ "$seed" = 342 ]; then sites=16; fi
  for mode in move peer strict
  do
    trial "$mode" "$seed" "$sites" base
    trial "$mode" "$seed" "$sites" new
  done
  trial peer "$seed" "$sites" fixed
done
for variant in base fixed
do
  trial cycle 344 12 "$variant"
  trial pressure 345 16 "$variant"
  trial hold 346 16 "$variant"
  trial upstream 344 12 "$variant"
done
trial cycle 344 12 retry
unshare -Urn python3 scripts/net-audit.py "$out/control" "$out/raw/hold-346-control" --continuity hold --seed 346 --sites 16 --unique --mapping plain --drop-input --settle 60
unshare -Urn python3 scripts/net-audit.py "$out/latest" "$out/raw/hold-346-long" --continuity hold --seed 346 --sites 16 --unique --mapping plain --drop-input --settle 60
python3 scripts/net-continuity-report.py "$out/raw" "$out/report"
```

## 读数边界

- 每站三台，36 台时 60 条配对边，48 台时 80 条。pressure 和 hold 在原图替换两条边并加两条，使 9 号成为三组文件的共同候选。预热跨各站再发小文件，覆盖所有设备。正式窗口从 meter start 到 meter end，每轮八份文件，包括前后三组各三份、6 MiB 受影响文件、一份 1 MiB 独立分支。普通窗口为 19 MiB，集中负载为 103 MiB。files 和 verified_bytes 另计入预热文件。
- hub_wire 是根网络命名空间内两台灯塔 43001、43002 端口 TCP 和 UDP 的入站加出站 IP 字节，含协议、心跳、控制和重发。中继数据会计收发两次。relay、direct、peer 是八份文件在接收端逐块计数的有效载荷。forward 是邻居向两端写入的内层加密流字节，含握手，未计外层 IP 开销。三种读数不能相加。没有测量每个进程的 CPU、电耗或公网计费。
- 文件首次报告进度时暂停应用回调，驱动做故障注入后创建 cut 文件放行。恢复过程不触发重试指令。QUIC 和流量窗口已有在途数据，释放后可以再提交数块，所以 checkpoint 往往小于第二次起读位置。复算以路径字节和、起读点及收件箱最终校验为准。无法从应用层字节排除底层重发。
- file_ms、task_ms、parallel_ms 从 resume 到各自回执打印，包含文件结果队列的轮询误差。带 after_link 的字段在 strict 从插回网线时算。move 在 3.5 秒新旧路径重叠结束后才放行。cycle 和 upstream 同样排除故意等待的多轮切换时间。files.csv 的 elapsed_ms 计入屏障等待。
- moves 是拨号节点的主动 Switch 成功计数。reader_moves 只观察接收会话，若发件方是拨号端，它可能为零。两者配合事件中的 route、attempt 和封旧路后的实际文件结果解读。网卡切换改变出口源地址并保留同一远端，不覆盖双方同时换址、IPv4 与 IPv6 互切、仅公网 NAT 重映射等情况。
- meter_exact 使用计量结束前最后一个样本，exact 将最后一次 graph 的节点数和有向边集合与事件首行的双向配对逐一比对。每秒记录图，每五秒记录物理路径和转发计数。peak 为转发器内部的并发峰值，peak_paths 是采样看到的单机 QUIC 路径数峰值。末次相符不保证故障中每个瞬间都一致。
- 任务通过正式 dispatch、授权、收据和恢复流程发送。测试执行器在工作节点记录调用、等待故障注入，再按固定逻辑返回 checksum-verified。它与大文件并行，未读那份文件。文件内容由接收方单独校验。这里检验网络与调度连续性，不涉及模型输出质量或运行中进程崩溃后的内存恢复。
