package main

// 真实提交验证（R-FBK-SYSINFO-20261203）：仅当设置 XD_REAL_SUBMIT=1 时执行，
// 向 xdownload.cn 生产反馈库提交一条标注验证的记录（走与 SendFeedback 完全相同的
// fbSeal/fbPost 通道与 systemInfo 构造）。默认跳过，不影响常规测试。

import (
	"os"
	"testing"
)

func TestRealFeedbackSubmitCarryingSystemInfo(t *testing.T) {
	if os.Getenv("XD_REAL_SUBMIT") != "1" {
		t.Skip("未设置 XD_REAL_SUBMIT=1，跳过真实提交")
	}
	plain := map[string]any{
		"type":       "功能建议",
		"contact":    "",
		"content":    "【v1.3.1 systemInfo 上报验证】本条由发布验证流程自动提交（R-FBK-SYSINFO-20261203），确认后台反馈卡片出现「计算机与网络信息」折叠块后可删除。",
		"appVersion": version,
		"systemInfo": sysInfoFields(version),
	}
	if err := fbPost("/api/feedback/submit.php", plain); err != nil {
		t.Fatalf("真实提交失败（服务端未收纳）: %v", err)
	}
	t.Log("真实提交成功：官网 submit.php 已受理（含 systemInfo 信封）")
}
