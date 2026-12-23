//go:build mesh

package main

import (
	"os"
	"testing"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
	emb "github.com/doc66666/Rhyaxon/internal/embedding"
	"github.com/doc66666/Rhyaxon/internal/learning"
)

// Diagnostic comparison for #9. One pre-labelled synthetic metadata set,
// no bodies, no live revisions and no task-specific synonym expansion.
// Log relevance rather than encoding the current model's mistakes as a contract.
func TestEmbeddingRelevanceMesh(t *testing.T) {
	if os.Getenv("RHYAX_TEST_CUDA") != "1" {
		t.Skip("requires a local CUDA encoder")
	}
	inv := emb.Inventory{Scope: "lab", Items: []c.MemoryCandidate{
		{Revision: "alarm", Title: "温度告警触发条件", Tags: []string{"实验07", "G2", "阈值"}},
		{Revision: "gap", Title: "缺测或采样中断时的连续计数规则"},
		{Revision: "report", Title: "实验报告必填内容和复核依据"},
		{Revision: "fix", Title: "修正传感器错误读数并保留原始记录"},
		{Revision: "rail", Title: "高铁车票退票与改签流程"},
		{Revision: "stock", Title: "生鲜仓库库存盘点"},
		{Revision: "desk", Title: "查看远程设备屏幕"},
		{Revision: "retry", Title: "节点断线重连后恢复未完成的任务"},
	}}
	cases := []struct{ group, text, want string }{
		{"literal", "温度报警触发条件", "alarm"},
		{"literal", "缺测时连续计数规则", "gap"},
		{"literal", "实验报告复核依据", "report"},
		{"literal", "高铁车票改签", "rail"},
		{"paraphrase", "多热才会拉响警报？", "alarm"},
		{"paraphrase", "探头漏报了一次，下次还可以接着算吗？", "gap"},
		{"paraphrase", "交作业要写哪些项目？", "report"},
		{"paraphrase", "仪器数值抄错了，如何更正又能查到原值？", "fix"},
		{"paraphrase", "火车出发日期能换到明天吗？", "rail"},
		{"paraphrase", "电脑掉网了，之前的工作还能接着跑吗？", "retry"},
		{"unrelated", "怎样烤一条法式面包？", ""},
		{"unrelated", "月球的公转周期有多少天？", ""},
	}
	owner := freshID("u-") + "/"
	gpu := enrolledStation(t, owner+freshID("d-"), offline{})
	client := enrolledStation(t, owner+freshID("d-"), offline{})
	pairForProfile(t, gpu, client)
	deskDo(t, gpu, request{Op: "embedding.allow", Peer: client.host.Node}, nil)
	deskDo(t, gpu, request{Op: "embedding.start"}, nil)
	deskDo(t, client, request{Op: "embedding.allow", Peer: gpu.host.Node}, nil)
	vectorWait(t, "remote GPU", client, func(s embeddingStatus) bool { return !s.GPU && s.Providers == 1 })
	ctx := t.Context()
	idx := emb.NewIndex("")
	mustPlan(t, idx.Reconcile(ctx, func() emb.Inventory { return inv }, client.vectors.encode))
	if idx.Counts().Indexed != len(inv.Items) {
		t.Fatal("incomplete fixture index")
	}
	baseline := learning.NewMemoryRanker()
	totals := map[string][3]int{}
	for _, tc := range cases {
		q := c.MemoryQuery{Scope: inv.Scope, Text: tc.text, Allowed: inv.Items, Limit: 1}
		res, err := client.vectors.encode(ctx, emb.Request{Space: emb.Space, Query: true, Texts: []string{emb.QueryText(q.Text)}})
		mustPlan(t, err)
		top := func(r c.MemoryRetriever) string {
			ids, err := r.Rank(ctx, q)
			mustPlan(t, err)
			if len(ids) == 0 {
				return ""
			}
			if len(ids) != 1 {
				t.Fatalf("invalid top-1 %v", ids)
			}
			return ids[0]
		}
		a, b := top(baseline), top(idx.Prepared(res.Vectors[0]))
		t.Logf("%s %s want=%q lexical=%q vector=%q", tc.group, q.Text, tc.want, a, b)
		counts := totals[tc.group]
		counts[0]++
		if a == tc.want {
			counts[1]++
		}
		if b == tc.want {
			counts[2]++
		}
		totals[tc.group] = counts
	}
	for _, group := range []string{"literal", "paraphrase", "unrelated"} {
		n := totals[group]
		t.Logf("%s cases=%d lexical_correct=%d vector_correct=%d", group, n[0], n[1], n[2])
	}
	if gpu.vectors.gpu().Info().Inputs != uint64(len(inv.Items)+len(cases)) {
		t.Fatal("unexpected provider input count")
	}
}
