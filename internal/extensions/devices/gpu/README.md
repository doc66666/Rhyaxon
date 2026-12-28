# 本机 GPU 核心温度

`gpu.New(executable, uuid)` 将本机批准的 NVIDIA 程序和完整 GPU UUID 绑定为一个只读测点。调用 `Read(ctx)` 会向该卡查询一次 `temperature.gpu`。示例只登记一张卡，`gpu-core` 是节点内的公开别名。重启后仍用相同 UUID，登记到另一张卡时应由宿主签发新的注册引用。

| 返回值 | 含义 |
|---|---|
| `source=nvidia-smi`、`unit=°C`、`quality=valid` | 本次读到的 GPU 核心温度，零值有效 |
| `quality=missing`、`value=null` | 驱动可访问，但当前指标不可用 |
| `contracts.ErrOffline`、空读数 | 目标不存在、驱动未加载或 GPU 已不可访问。下一次显式读取会重新查询同一 UUID |
| `gpu.ErrBusy`、空读数 | 同一实例正在读取，并发调用没有启动第二次查询 |
| `ctx.Err()`、空读数 | 调用取消或查询超时。本次结果作废 |

`observedAt` 是宿主收到查询结果时的 UTC 时间。该接口没有提供芯片采集时刻，宿主的 `device.read` v2 保留 `source=nvidia-smi` 和 `observedAt`，省略 `sampledAt`。GPU 核心温度有独立测点身份，不能用于实验 07 的环境温度更正。注册引用、权限、在途撤权和跨节点共享由宿主管理。见[配置与跨节点联测](../../../../docs/hardware-sensors.md)。

## 验证

默认测试使用可控的查询结果，覆盖缺测、忙碌、取消、移除和恢复。实机测试需要显式提供 `RHYAX_GPU_SMI`（已批准的程序绝对路径）和 `RHYAX_GPU_UUID`（选定显卡的完整 UUID）。可选的 `RHYAX_GPU_ABSENT_UUID` 用来验证查询不存在的设备时得到的错误。

单卡 Windows 环境可在临时 PowerShell 会话从仓库根目录运行：

```powershell
$tool = Join-Path $env:SystemRoot 'System32\nvidia-smi.exe'
$ids = @(& $tool '--query-gpu=uuid' '--format=csv,noheader,nounits')
if ($LASTEXITCODE -ne 0 -or $ids.Count -ne 1) { throw '请明确选择目标显卡' }
$env:RHYAX_GPU_SMI = $tool
$env:RHYAX_GPU_UUID = $ids[0].Trim()
$env:RHYAX_GPU_ABSENT_UUID = 'GPU-' + [Guid]::NewGuid().ToString()
go test -count=1 -v -run '^TestLocalGPU$' ./internal/extensions/devices/gpu
```

程序只以固定参数执行只读查询。输出中的温度与状态可以用于联验，UUID、路径及厂商错误原文保留在本机。按 UUID 选卡和厂商退出码见 [NVIDIA System Management Interface](https://docs.nvidia.com/deploy/nvidia-smi/index.html)。
