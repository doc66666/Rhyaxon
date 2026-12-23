# 语义检索与 GPU 共享

## 启用

1. 使用启用 Mesh 的客户端，先将设备配对到同一用户。打开设备面板中的「语义检索与 GPU 共享」。
2. 只在有 NVIDIA GPU 和本地模型的设备上点击「启用本机 GPU」。确认显示设备名。未通过显存、放置或健康检查时保持基础检索。
3. 在需要互用编码的两台设备上分别为对方「开启共享」。工作台授权、远程桌面和工程任务权限各自独立。可以随时撤回。只使用远端 GPU 的设备无需安装模型或开启本地推理。

所有开关默认关闭，保存在本机网络目录的 `owner-desk.json`。授权绑定对端公钥指纹及本次配对时间，重配需要重新授权。`embedding.start`、`embedding.stop`、`embedding.allow`、`embedding.revoke` 和 `embedding.status` 由本机工作台调用。远端无法借这些接口启停本机服务或改变授权。

## 编码设备

本轮在 Windows、RTX 4060 Laptop、CUDA 12 环境验证。需要 `nvidia-smi`、可用的 CUDA 运行库和以下本地文件。模型和运行库不进入 Git。

| 资源 | Windows 默认路径 |
|---|---|
| [Qwen3-Embedding-0.6B Q8_0](https://huggingface.co/Qwen/Qwen3-Embedding-0.6B-GGUF) | `%LOCALAPPDATA%\Rhyaxon\models\Qwen3-Embedding-0.6B-Q8_0.gguf` |
| [llama.cpp b13364 CUDA 12.4 x64](https://github.com/ggml-org/llama.cpp/releases/tag/b13364) | `%LOCALAPPDATA%\Rhyaxon\toolchains\llama-b13364-cuda12\llama-server.exe`，保留同目录依赖 |

也可用 `RHYAX_EMBED_MODEL` 和 `RHYAX_EMBED_SERVER` 设置可信本地文件的绝对路径。使用同一版本模型和后端，其他后端的日志格式可能无法通过自检。启动时校验模型 SHA-256 为 `06507c7b42688469c4e7298b0a1e16deff06caf291cf0a5b278c308249c3e439`。本次使用的 `llama-b13364-bin-win-cuda-12.4-x64.zip` 的 SHA-256 为 `a569293be80e9e964d6b1c4f9d50746307f507a11c36d89424864f3575444f4c`。

首版只使用 GPU 0。启动前要求空闲至少 2048 MiB，关闭自动适配和预热，强制全部 29 层、词嵌入、KV 与单一计算图在 CUDA0。发现 CPU 权重、KV、计算缓冲、切分图或无法核验时关闭进程。CUDA_Host 是传输缓冲。分词、消息处理和本地余弦排序仍使用 CPU。运行时每 4 秒检查健康状态和显存，低于 256 MiB、进程退出或状态过期时不再接单。Windows 通过 Job Object 回收子进程。

## 数据路径和恢复

- 复用已配对 Mesh 的 `Host.Call`、会话池和被动探测路径。就绪探测每轮至多轮询两台已授权设备，结果 10 秒失效。有空闲本地 GPU 时无需反向轮询客户端。编码只向选中的提供端发起请求，失败可尝试另一个合格端。提供端不会代转。模型后端仅在本机回环地址监听，使用临时凭据。
- `embedding.describe` 返回模型空间、设备、显存和负载。`embedding.encode` 用于单条查询，`embedding.batch` 用于补索引。每条最多 480 个 UTF-8 字节，每批最多 8 条。每端最多 4 个在途请求。3 毫秒内的交互请求可合批，连续 4 批交互后优先处理等待中的补索引请求。回复按空间、输入摘要、数量、1024 维和归一化校验。
- GPU 端会接触经过凭据过滤和截短的查询或标题、标签。过滤无法识别所有私人信息，只向可信自有设备授权。历史正文、Git 版本映射和索引不随请求发送。当前接入本机历史池，群体记忆的跨用户授权、传播与正文读取另行处理。
- 候选沿用原有范围，在最近 2048 个版本中选取近三天和用户显式调回某日的已完成版本。明确指定标签或历史版本时直接走原检索。语义查询受 250 毫秒预算约束，编码失败、缺索引时回到原路径。命中后再按原权限核对版本。有效空结果保持为空。
- 本机 `vectors-v1` 仅保存带校验的向量，按模型空间、作用域和编码文本去重。掉线时保留有效缓存，新增记录仍写入历史池。重启后按当前候选集重算差集，提供端恢复后逐批补齐，写入前复核来源。历史删除、归档或退出授权范围后清除对应派生索引。关闭所有编码与共享开关会清理本机派生缓存，原始历史不受影响。

## 复测

```powershell
go test -tags mesh ./internal/embedding ./cmd/rhyax -run 'Test(EmbeddingOwn|StrictPlacement|PeerBound|RepairOffline|RejectStale|VectorProtocol)'
$env:RHYAX_TEST_CUDA = '1'
try {
  go test -tags mesh -v -count=1 -timeout 180s ./cmd/rhyax -run '^TestEmbeddingGPURealMesh$'
} finally {
  Remove-Item Env:RHYAX_TEST_CUDA
}
```

真实联测在同一台机器上启动 5 个独立配对节点，用回环 TCP 传输。4 个请求端并发访问一张物理 GPU，第三组请求中关闭提供节点，离线写入历史，再以原身份和地址重新启动。测试检查前台检索、增量补齐、重连后的并发和单端撤权。对话回复使用固定桩，编码经过真实 CUDA 后端，不调用付费 API。该测试不覆盖跨公网、物理网卡断开或多 GPU 负载均衡。
