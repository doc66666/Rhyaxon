# 只读硬件驱动

第一版支持每个节点显式绑定一张 NVIDIA 显卡的核心温度。节点所有者在本机选择设备。另一端需要先配对，再获得这个测点的读取授权。未配置 `sensors` 的机器不会启动硬件查询。

## 在设备端启用

用 `nvidia-smi --query-gpu=name,uuid --format=csv` 在本机核对目标显卡。把下面的示例合入启动参数 `-extensions` 指向的本机 JSON 清单，替换为实际绝对路径和完整 UUID。清单放在工作目录和版本库之外，仅允许本机所有者访问。Linux 上同样使用本机批准的 `nvidia-smi` 绝对路径。

```json
{
  "sensors": [{
    "driver": "nvidia-smi",
    "path": "C:\\Windows\\System32\\nvidia-smi.exe",
    "uuid": "GPU-<本机显卡的完整 UUID>"
  }]
}
```

在设备面板的「本机外设」选择「显卡核心温度」，可重新检测或读取一次。选择接收节点，勾选所选测点后再发布档案或授权。切换接收方或测点会清空勾选。

| 授权 | 对端可做的事 |
| --- | --- |
| 仅配对 | 无测点信息 |
| 档案附带测点 | 查看状态和时间，不能读取值 |
| 文本计划或蜂群附带测点 | 在本次获准任务内读取，可向参与设备和模型传递结果 |
| 撤回某个测点 | 此授权下的在途读取取消，已存回执的结果与委托读票失效。其他独立授权不受影响，已交付给对方的内容无法收回 |

## 驱动与宿主

[驱动接口](../internal/contracts/sensor.go)只要求 `Read(context.Context) (contracts.Observation, error)`，可选 `Check(context.Context) error`。每次读都应重新观测，响应取消，失败返回空观测和错误。宿主使用五秒超时。驱动须让阻塞调用遵守上下文。没有独立检查方法时，宿主在登记和每十五秒巡检时读一次并丢弃值。检查超过四十五秒未更新，测点不再可选。忙碌或取消不应误报设备离线。

新增测点时，P3 实现本机驱动和厂商错误映射。P4 在[可信清单适配器](../cmd/rhyax/sensors.go)绑定驱动，在[测点声明](../internal/bridge/sensors.go)登记允许公开的字段和能力标识，并同步目录别名、选择器与隔离测试。授权、设备引用、健康检查及重放沿用现有宿主。首版只开放读操作。

| 字段 | 显卡映射 |
| --- | --- |
| 目录 | `kind=sensor.temperature`，`sample=gpu-core`，发现标签 `sensor.temperature.gpu` |
| 读数 | `device=gpu-core`，`source=nvidia-smi`，`unit=°C` |
| 质量 | `valid` 接受有限数值，包括 0。缺测为 `missing` 和 `value:null`。断连或调用失败无读数 |
| 时间 | `observedAt` 是宿主收到本次观测的 UTC 时间。更新 `checkedAt`，有效时才更新 `lastValidAt`。不推算 `sampledAt` |

本机目录按 `device.read` v2 和 `{"device":"gpu-core"}` 读取。任务通过 `requires.sample` 或授权的设备引用选定测点。网络上的身份包含节点与注册引用，两个节点的同名显卡不能相互替代。断线重连保持原进程内的登记与操作编号，重新挂载会产生新引用，必须重新授权。模拟 S3、S5 保留 v1 结构，实验补测不会调用显卡。

## 复现

按[显卡驱动说明](../internal/extensions/devices/gpu/README.md)在本机临时设置 `RHYAX_GPU_SMI`、`RHYAX_GPU_UUID`，可选 `RHYAX_GPU_ABSENT_UUID`。这些变量只供测试选择硬件。用仓库的 Go 工具链执行下列命令。

```powershell
go test -tags mesh -count=1 -run '^Test(LocalGPU|GPUHardwareMesh|Sensor.*)$' -v ./internal/extensions/devices/gpu ./cmd/rhyax
./scripts/with-mesh.ps1 build
node scripts/station-eval.mjs
```

硬件联测在同一台机器上运行两个进程，经回环地址建立配对连接。测试关闭并恢复接收端网络监听，用同一操作查询和重放，再发起新读取并撤销授权。另用可控驱动在撤权后交回结果，验证迟到数据被丢弃。浏览器脚本使用本地模型替身。物理拔插和不同机器之间的实际网络故障仍需单独验证。
