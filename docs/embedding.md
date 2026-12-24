# 语义检索与 GPU 共享

## 启用

1. 使用启用 Mesh 的客户端，先将设备配对到同一用户。打开设备面板中的「语义检索与 GPU 共享」。
2. 在提供编码的电脑上选择「检测显卡」，保留自动选择或指定一张显卡。首次安装点击「准备编码环境」，确认后才会下载缺少的文件。准备期间可以取消，已经校验完成的组件下次复用。准备完成后点击「启用本机 GPU」。设备名、空闲显存和每批上限出现后即可接单。
3. 在需要互用编码的两台设备上分别为对方「开启共享」。工作台授权、远程桌面和工程任务权限各自独立。可以随时撤回。只使用远端 GPU 的设备无需安装模型或开启本地推理。

所有开关默认关闭，保存在本机网络目录的 `owner-desk.json`。授权绑定对端公钥指纹及本次配对时间，重配需要重新授权。`embedding.start`、`embedding.stop`、`embedding.allow`、`embedding.revoke` 和 `embedding.status` 由本机工作台调用。远端无法借这些接口启停本机服务或改变授权。

## 安装和自检

首版提供端支持 Windows x64 和 Linux x86-64 的 NVIDIA CUDA 设备。请预先安装适合本机的 NVIDIA 驱动，确认 `nvidia-smi` 可用。程序只向用户缓存目录写入模型和运行库，不改驱动、注册表或全局环境变量。Windows 使用 CUDA 12.4 发行包，Linux 使用 Ubuntu CUDA 12.8 发行包，其他发行版需具备兼容的系统动态库。Windows 已在 RTX 4060 Laptop 实测。Linux 已交叉编译并校验真实压缩包，尚待 Linux NVIDIA 真机验收。

无界面设备可直接运行下列命令。三个命令均无需对话 API 密钥，不会启动聊天或共享服务。`setup` 下载并检查本地组件。`check` 独立加载模型、执行一次真实向量自检并退出。检查前请先关停该设备正在使用的编码服务，以免同时加载两份模型。

```sh
# Linux，仓库根目录
go build -tags mesh -o rhyax ./cmd/rhyax
./rhyax -embedding devices
./rhyax -embedding setup
./rhyax -embedding check
```

```powershell
# Windows，仓库根目录
.\scripts\with-mesh.ps1 build
.\.local\rhyax-mesh.exe -embedding devices
.\.local\rhyax-mesh.exe -embedding setup
.\.local\rhyax-mesh.exe -embedding check
```

- Windows 缓存根目录为 `%LOCALAPPDATA%\Rhyaxon`，Linux 为 `$XDG_CACHE_HOME/Rhyaxon` 或 `~/.cache/Rhyaxon`。`models/` 放模型，`toolchains/llama-b13364-cuda12/` 放后端，旁边的同名 `-libs` 目录放私有运行库。已有可用的 Windows CUDA 12 动态库时可跳过运行库包。
- 版本与摘要见[安装清单](../internal/embedding/install.go)。下载使用固定的 [Qwen3-Embedding-0.6B Q8_0](https://huggingface.co/Qwen/Qwen3-Embedding-0.6B-GGUF/tree/370f27d7550e0def9b39c1f16d3fbaa13aa67728) 和 [llama.cpp b13364](https://github.com/ggml-org/llama.cpp/releases/tag/b13364)。安装前校验文件大小与 SHA-256，临时目录解压后才发布。已有目录或模型校验不通过时保留原件并报错，先移走损坏组件再重试。
- 离线部署可将 `RHYAX_EMBED_PACKAGES` 设为本机绝对目录。把下表所选平台的原始发行包和 `Qwen3-Embedding-0.6B-Q8_0.gguf` 放到同一目录，再执行 `setup`。离线模式缺文件时会指出缺项，不会自动联网。
- `RHYAX_EMBED_MODEL` 和 `RHYAX_EMBED_SERVER` 可以指向自行提供的可信绝对路径。自定义后端由部署者校验并准备依赖，仍须满足当前模型摘要、启动参数、CUDA 放置日志和自检要求。

| 平台 | 后端 | 运行库 |
|---|---|---|
| Windows | `llama-b13364-bin-win-cuda-12.4-x64.zip` | `cudart-llama-bin-win-cuda-12.4-x64.zip` |
| Linux | `llama-b13364-bin-ubuntu-cuda-12.8-x64.tar.gz` | `cudart-llama-b13364-bin-ubuntu-cuda-12.8-x64.tar.gz` |

## 选卡与显存

默认按当前空闲显存和负载选卡。`RHYAX_EMBED_DEVICE` 可填 `devices` 返回的完整 GPU UUID。工作台显式指定的卡优先，选择会随本机设置保存。指定卡不可用时不私自改用另一张本机卡，仍可调用已授权的其他设备。UUID 只在本机使用。子进程只看得到选中的一张卡，因此其日志中的 `CUDA0` 表示选中的卡。可用 `RHYAX_EMBED_BATCH` 将单批上限进一步限制为 1、4 或 8。

| 启动时空闲显存 | 本机单批上限 | 推理窗口 |
|---|---:|---:|
| 少于 1536 MiB | 停止本机编码 | — |
| 1536 至 1791 MiB | 1 | 512 |
| 1792 至 2047 MiB | 4 | 2048 |
| 至少 2048 MiB | 8 | 4096 |

同一模型空间下，提供端按实际容量拆批并逐项保序返回。降低批量不会更换权重、缩短单条上限或触发重新建库。表内为启动策略，具体可用性由设备实测决定。运行中每 4 秒核验选中卡的状态，显存低于 256 MiB、卡消失、服务失效时撤下服务并释放进程。启动失败后按 2、4、8、16、20 秒逐渐拉长重试间隔，后续最长 20 秒。每次重试重新评估容量。Windows 使用 Job Object，Linux 使用父进程退出信号回收编码器。

启动时禁止自动卸载到主存。只有所有 29 层、词嵌入、KV 和计算图通过 CUDA 放置校验，并实际生成合格的 1024 维向量后才发布服务。CPU 仍负责分词、传输和排序。缺少 GPU 时停用模型推理。

## 数据路径和恢复

- 复用已配对 Mesh 的 `Host.Call`、会话池和被动探测路径。就绪探测每轮至多轮询两台已授权设备，结果 10 秒失效。有空闲本地 GPU 时无需反向轮询客户端。编码只向选中的提供端发起请求，失败可尝试另一个合格端。提供端不会代转。模型后端仅在本机回环地址监听，使用临时凭据。
- `embedding.describe` 返回模型空间、设备、显存和负载。`embedding.encode` 用于单条查询，`embedding.batch` 用于补索引。每条最多 480 个 UTF-8 字节，每批最多 8 条。每端最多 4 个在途请求。3 毫秒内的交互请求可合批，连续 4 批交互后优先处理等待中的补索引请求。回复按空间、输入摘要、数量、1024 维和归一化校验。
- GPU 端会接触经过凭据过滤和截短的查询或标题、标签。过滤无法识别所有私人信息，只向可信自有设备授权。历史正文、Git 版本映射和索引不随请求发送。当前接入本机历史池，群体记忆的跨用户授权、传播与正文读取另行处理。
- 候选沿用原有范围，在最近 2048 个版本中选取近三天和用户显式调回某日的已完成版本。明确指定标签或历史版本时直接走原检索。语义查询受 250 毫秒预算约束，编码失败、缺索引时回到原路径。命中后再按原权限核对版本。有效空结果保持为空。
- 本机 `vectors-v1` 仅保存带校验的向量，按模型空间、作用域和编码文本去重。掉线时保留有效缓存，新增记录仍写入历史池。重启后按当前候选集重算差集，提供端恢复后逐批补齐，写入前复核来源。历史删除、归档或退出授权范围后清除对应派生索引。关闭所有编码与共享开关会清理本机派生缓存，原始历史不受影响。

## 复测

Windows 4060 Laptop 单机验收使用相同的 8 条输入，其中包含一条 480 字节的边界输入。以每批 8 条为基准，每批 4 条和 1 条的向量按原顺序逐一比对，最低余弦相似度保留六位小数均为 1.000000。三个档位的空闲显存差值约为 1404、1044、784 MiB，属于本机观测值。另以空缓存和只含系统目录的 PATH 完成离线安装、重复安装和私有 CUDA 运行库推理。

最终一次五节点回环测试中，正常和重连后的三组请求共成功 36/36。另有意在一组并发请求期间断开提供端，12 条在途请求中断。4 个客户端都切回标签检索，重启提供端后约 4.38 秒补齐 8 个缺项，未重算已有 4 条。独立的设备可见性测试中，恢复可见后约 6.01 秒重新完成远程编码。恢复时间会受重试时点、模型加载和网络影响。

```powershell
go test ./internal/embedding
go test -tags mesh ./cmd/rhyax -run '^TestEmbeddingOwnDeviceIsolation$'
$env:RHYAX_TEST_CUDA = '1'
try {
  go test -count=1 -v ./internal/embedding -run '^TestCUDAProfileParity$'
  go test -tags mesh -v -count=1 -timeout 240s ./cmd/rhyax -run '^TestEmbedding(GPURealMesh|DeviceRecovery|RelevanceMesh)$'
} finally {
  Remove-Item Env:RHYAX_TEST_CUDA
}
```

真实联测在同一台机器上启动 5 个独立配对节点，用回环 TCP 传输。4 个请求端并发访问一张物理 GPU，第三组请求中关闭提供节点，离线写入历史，再以原身份和地址重新启动。测试检查前台检索、增量补齐、重连后的并发和单端撤权。对话回复使用固定桩，编码经过真实 CUDA 后端，不调用付费 API。该测试不覆盖跨公网、物理网卡断开或多 GPU 负载均衡。

`TestEmbeddingDeviceRecovery` 保持配对和网络在线，通过改变测试进程的可见设备列表模拟显卡消失与恢复。`RHYAX_TEST_EMBED_PACKAGES` 指向离线包目录后可运行 `TestReleasePackages` 检查两套发行包。再设置 `RHYAX_TEST_CUDA=1` 可运行 `TestCUDAFreshInstall` 在空缓存中安装所在平台的组件并实际推理。
