package service

import (
	"cmp"
	"fmt"
	"strings"
	"time"
)

// Only bounded display text and routing flags cross the queue. Never retain a
// request context, account credentials, sample replies or raw error messages.
type dubiasNotice struct {
	effect        bool
	at            time.Time
	planID        int64 // zero for a manual fingerprint test
	status        string
	modelChanged  bool
	familyChanged bool
	bankChanged   bool
	text          string
}

func (n dubiasNotice) matches(cfg TelegramNotificationOptions) bool {
	if !cfg.Enabled || (n.planID == 0 && !cfg.IncludeManual) {
		return false
	}
	e := cfg.Events
	if n.effect {
		return n.status == "success" && e.EffectSuccess || n.status == "failed" && e.EffectFailure
	}
	switch n.status {
	case "scored":
		return e.Success || (e.ModelChanged && n.modelChanged) || (e.FamilyChanged && n.familyChanged) || (e.BankChanged && n.bankChanged)
	case "failed":
		return e.Failure
	case "partial", "unscorable", "not_model":
		return e.Incomplete
	}
	return false
}

func dubiasLabel(value string) string {
	value = strings.ToValidUTF8(value[:min(len(value), 160)], "")
	return (&TestDiagnostic{}).clean(value)
}

func newDubiasNotice(p *DubiasPlan, r DubiasRun) dubiasNotice {
	n := dubiasNotice{at: time.Now(), planID: p.ID, status: r.Status}
	origin := "手动检测"
	if p.ID > 0 {
		origin = fmt.Sprintf("计划 #%d", p.ID)
	}
	if p.EffectPrompt != nil {
		n.effect = true
		title := "生成失败"
		if r.Status == "success" {
			title = "生成成功"
		}
		n.text = fmt.Sprintf("效果测试 · %s · %s\n账号：%s #%d\n请求模型：%s\n%s · 耗时 %s", title, origin, dubiasLabel(p.AccountName), p.AccountID, dubiasLabel(p.ModelID), r.Started.Format("2006-01-02 15:04:05 MST"), time.Duration(r.Duration)*time.Millisecond)
		return n
	}
	title := "无法评分"
	switch r.Status {
	case "scored":
		title = "检测成功"
		if p.ID > 0 && r.Previous != nil {
			n.modelChanged, n.familyChanged, n.bankChanged = r.ModelChanged, r.FamilyChanged, r.BankChanged
		}
		if n.modelChanged || n.familyChanged {
			title = "指纹匹配变化"
		} else if n.bankChanged {
			title = "参考库版本变化"
		}
	case "failed":
		title = "检测失败"
	case "partial":
		title = "样本不全，仅初步匹配"
	case "not_model":
		title = "未匹配参考模型"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Dubias · %s · %s\n账号：%s #%d\n请求模型：%s", title, origin, dubiasLabel(p.AccountName), p.AccountID, cmp.Or(dubiasLabel(p.ModelID), "默认"))
	if v := r.Ranking; v != nil && r.Status != "failed" {
		fmt.Fprintf(&b, "\n有效样本：%d/%d", v.Used, fingerprintSamples)
		if len(v.Results) > 0 && (r.Status == "scored" || r.Status == "partial") {
			best := v.Results[0]
			b.WriteString("\n最相似模型：")
			if n.modelChanged {
				b.WriteString(dubiasLabel(cmp.Or(r.Previous.Name, r.Previous.Model)) + " → ")
			}
			b.WriteString(dubiasLabel(cmp.Or(best.DisplayName, best.Model)))
			if r.Status == "scored" && best.Probability != nil {
				fmt.Fprintf(&b, "（%.2f%%）", *best.Probability*100)
			}
		}
		if n.familyChanged {
			fmt.Fprintf(&b, "\n模型家族：%s → %s", dubiasLabel(cmp.Or(r.Previous.Family, r.Previous.FamilyID)), dubiasLabel(cmp.Or(v.Family, v.FamilyID)))
		}
		if n.bankChanged {
			fmt.Fprintf(&b, "\n参考库：%s → %s", dubiasLabel(r.Previous.BuiltAt), dubiasLabel(v.BuiltAt))
		}
	} else if d := r.Diagnostic; d != nil {
		switch d.Stage {
		case "http", "network", "stream", "response", "rpm":
			fmt.Fprintf(&b, "\n失败阶段：%s", d.Stage)
		}
		if d.HTTP >= 300 {
			fmt.Fprintf(&b, " · HTTP %d", d.HTTP)
		}
	}
	fmt.Fprintf(&b, "\n%s · 耗时 %s", r.Started.Format("2006-01-02 15:04:05 MST"), time.Duration(r.Duration)*time.Millisecond)
	n.text = b.String()
	return n
}
