package rhyax

import (
	"testing"
	"time"
)

func TestTimerDescriptionAndCommand(t *testing.T) {
	now := time.Now()
	report := "帮我做一次实验报告复核。模拟电压每 5 秒测一次，连续两个采样点都达到 2.50 V 才亮灯。"
	if timerIntent(report) {
		t.Fatal("mistook a measurement interval for a reminder")
	}
	if tm, err := (timerAxon{}).plan(report+"每隔5分钟提醒我核对记录", now); err != nil || tm.Every != 300000 {
		t.Fatal("missed the explicit reminder after the report", err)
	}
	if !timerIntent("请每隔5分钟采样一次电压，写入分析报告") {
		t.Fatal("lost the request to take readings")
	}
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

func TestSamplingRateInSeparateSentence(t *testing.T) {
	const report = "帮我核对一下湿度实验的测量数据。我记的是最后一刻没有报警。每隔 2 分钟采一次，连续两个读数都不超过 40% RH 就在第二次报警，漏记后重新计数。H1 到 H5 依次是 39、空白、41、40、38，单位都是 % RH。我的判断对吗？"
	now := time.Now()
	for _, q := range []string{report, "分析实验记录表。每隔十秒测量一次，读数为 4、5、6。"} {
		if timerIntent(q) {
			t.Fatal("observations should remain a normal question", q)
		}
		if _, err := (timerAxon{}).plan(q, now); err == nil {
			t.Fatal("unexpected schedule", q)
		}
	}
	for _, q := range []string{
		report + "每隔5分钟提醒我检查一次。",
		"准备做湿度实验。请每隔5分钟采一次，依次记录结果并分析。",
		"每隔5分钟采一次，核对读数。",
	} {
		tm, err := (timerAxon{}).plan(q, now)
		if !timerIntent(q) || err != nil || tm.Every != 300000 {
			t.Fatal("missing requested schedule", q, tm, err)
		}
	}
}
