# 多设备工作台、工程接管与共享 GPU 编码

本轮从 `character4` 的 [732e78c](https://github.com/doc66666/Rhyaxon/commit/732e78c) 开始。下面的结果来自同一台 Windows 电脑上的独立配对节点。节点经过实际 Mesh 连接通信，GPU 测试使用一张 RTX 4060 Laptop。尚未在多台物理设备或多张显卡上验证。

## 这次能做什么

| 入口 | 已交付 | 需要留意 |
|---|---|---|
| [设备工作台](device-workbench.md) | 选择自有设备，查看对话、任务和交付文件，向指定设备发送或补充任务 | 默认单设备执行。观察设备间对话时没有输入框。工作台、屏幕和 GPU 分别授权 |
| 定时结果 | 全局通知显示来源，断线后按执行编号补发、去重，引用一次结果回到来源设备继续 | 定时任务仍在原设备运行。详情按需拉取，来源离线时只能查看已同步的摘要 |
| 默认司南 | 新任务采用最新选择。旧任务保留原司南与版本，修改和重试沿用原归属 | 显式接管与更换默认值是两项操作 |
| [工程接管](device-workbench.md#工程任务) | 备份设备保存拓扑、需求、回执和文件摘要。新司南先查回执，再从产出端按需取回文件 | 需预先保留进度并具备授权。交付许可已发出且写入结果不明时，须先核实原设备。不会冒险重复发布 |
| [语义检索](embedding.md) | 复用 Mesh 会话池，向已授权自有设备请求 GPU 编码。历史和向量索引留在请求端 | 双方分别开启共享。仅服务提供端安装模型。无 GPU 时使用基础检索，恢复后只补缺项 |

[工程接管回归](../cmd/rhyax/desk_project_mesh_test.go)模拟工作已提交、回执尚未记入进度时断线，同时覆盖发起端备份和单独指定备份设备。断言包括旧司南重启后不能继续派发、同一轮不重复派工、原有文件未被覆盖、只生成一份交付目录。另见[交接租约回归](../internal/bridge/project_handoff_test.go)和[浏览器验收](../scripts/station-eval.mjs)。

## 共享编码实测

[五节点联测](../cmd/rhyax/embedding_mesh_test.go)使用 Qwen3-Embedding-0.6B Q8_0，输出 1024 维向量。对话回复由测试桩提供。编码、配对、通信、断线、重启与索引修复走实际实现。

- 4 个请求端每次各发 3 条。断线前两组、重连后一组均为 12/12 成功，每组在提供端合为 2 批。三组延迟中位数依次约为 101、82、94 毫秒。
- 另一组执行期间关闭 GPU 节点，12 个在途编码请求中断。四端都能从实际对话入口用原标签检索命中目标。4 条原索引保留，新增 8 条待补。
- 以原身份和地址重启后约 6.85 秒补齐。提供端只收到 8 条索引输入，随后四端语义检索均恢复。撤回其中一台的授权不影响另一台。
- 本地启动验证模型摘要、29/29 层、CUDA 权重、KV 和计算图。无法确认时停用编码。分词和本地排序可使用 CPU，模型推理没有 CPU 兜底。

## P1 检索对照

[对照样例](../cmd/rhyax/embedding_relevance_mesh_test.go)用 8 条合成元数据和 12 个预先标注的问题。两边拿到相同的 `Allowed` 和 `Limit=1`。一边调用 [P1 的 MemoryRanker](../internal/learning/memory.go)，另一边由独立配对设备通过 P2P 编码，调用 [Index.Prepared](../internal/embedding/index.go) 在本机排序，沿用当前相似度阈值 0.55。没有给测试单独扩充别名表。

| 问法 | 词频和别名 | 模型向量 |
|---|---:|---:|
| 直接术语，首条正确 | 4/4 | 4/4 |
| 同义改写，首条正确 | 1/6 | 5/6 |
| 无关问题，正确返回空 | 2/2 | 2/2 |

“探头漏报了一次，下次还可以接着算吗？”只有向量检索找到了“缺测或采样中断时的连续计数规则”。“交作业要写哪些项目？”两边都没找到实验报告要求。样本很小，只用于定位相似表达的漏检。这里没有测讲义全文、G1/G2 选版、数值判定或群体记忆跨用户传播，不能据此推算这些功能的准确率。

### 复测

先按[配置说明](embedding.md)准备 CUDA 环境。两个真实 GPU 用例按顺序运行，不需要对话模型密钥。

```powershell
$env:RHYAX_TEST_CUDA = '1'
try {
  go test -tags mesh -count=1 -v -timeout 240s ./cmd/rhyax -run '^TestEmbedding(GPURealMesh|RelevanceMesh)$'
} finally {
  Remove-Item Env:RHYAX_TEST_CUDA
}
```

## 当前分工

- **P1 负责检索、讲义映射与实验 07 证据。** 在 `internal/learning` 用本地样例验证授权候选、章节、修订与重导，保留词频和别名路径。无需准备 GPU 环境。
- **P4 负责模型部署、调用适配和真机联测。** [部署说明](embedding.md)覆盖 Windows 和 Linux x86-64 的 CUDA 后端。[vectorService](../cmd/rhyax/embedding.go) 管理提供端进程、发现、并发与断线。对接时由宿主注入受控的 [emb.Encoder](../internal/embedding/index.go)，学习模块无需依赖 `cmd/rhyax` 或自行拨号。现有 `embedding.describe`、`embedding.encode`、`embedding.batch` 沿用 [Mesh 接口](../internal/bridge/sharing.go)。扩展到讲义时须单独判定片段能否离开本机，当前工作台或 GPU 共享授权不会自动开放讲义正文。
- **共同验收。** [MemoryRetriever.Rank](../internal/contracts/memory.go) 保持本地纯排序，成功空结果仍是空结果。先在授权范围内准备向量，加载之前由宿主复核。检索用于定位证据。G1/G2 生效版本、原文引用、修订和实验 07 数值判定继续使用原有规则。覆盖同义改写、无关查询、旧版引用、删除重导、服务中断和恢复。
