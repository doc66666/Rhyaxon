package rhyax

import (
	"testing"
	"time"
)

func TestTimerDescriptionAndCommand(t *testing.T) {
	now := time.Now()
	for _, q := range []string{"后台处理，统计每隔10分钟产生的错误日志", "整理每隔5分钟采集的温度记录", "分析每隔 2 小时生成一次的报表"} {
		if timerIntent(q) {
			t.Fatal(q)
		}
		if _, err := (timerAxon{}).plan(q, now); err == nil {
			t.Fatalf("planned description %s", q)
		}
	}
	for _, q := range []string{"每隔5分钟采集一次温度", "统计每隔10分钟产生的错误日志，每隔5分钟提醒我", "请每隔5分钟检查一下"} {
		tm, err := (timerAxon{}).plan(q, now)
		if !timerIntent(q) || err != nil || tm.Every != 300000 {
			t.Fatal(q, tm, err)
		}
	}
}
