# 合成签名样例

本目录的 JSON 全部是离线草案样例，不含真实用户资料、真实密钥、路径或正文出处。`title`/`tags` 与正文均为测试用合成内容。

- 来源设备 `A/workstation`（subject `A`）公钥：
  `6aa020c9c316b4d2dd64803225367c3f5ffa2f4cfdce820b4b73f941bda41b7f`
- 请求者 `A/laptop`（subject `A`）公钥：
  `e445d90af17129dbe2c37c579f54f869023eea91841a294191134eab2edc9696`

这对密钥来自固定测试标签的 SHA-256 种子，只用于生成可重复验证的样例；不是任何节点的真实身份，也不得用于生产。签名使用长期 Ed25519 密钥；验签时应使用 mesh 已固定到来源节点的公钥，而不是信任 JSON 自报字段。

- 样例时钟：`2027-01-07T08:00:00Z`
- `mem-001` 正文（UTF-8，78 字节）SHA-256：`6a87cf518ace01ac539001095d030c78c768c167a37b69f51983322b4a035a32`
- `mem-002` 正文 SHA-256：`768de99c92cd4db5a7dc0fe0cac265630e69ebc8408646becec0506d53ddb26d`
- 撤销快照 `revocation-epoch1.json` 是 epoch 1 完整集合（`mem-retired`）；`revocation-epoch2.json` 是 epoch 2 完整集合（保留 `mem-retired` 并追加 `mem-old`）。
- `resync-response.json` 故意保留已撤销的 `mem-old` 与已过期的 `mem-expired` 索引条目作为反例；必须先应用撤销快照再应用索引，正确结果为接受 `mem-001`、`mem-002` 两条。
- `fetch-response.json` 的正文是合成文本“实验 07 复核（合成样例）：S3 首次触发依赖 S2 连续达标。\n”；它的过期时间等于请求的过期时间，未超出授权窗口。

签名预映像使用长度前缀二进制域标签（见 `sign.go`），因此重排 JSON 空白或对象键不会改变验签结果；修改任一受签名覆盖的字段都会失败。
