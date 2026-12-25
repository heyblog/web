package mail

import (
	"context"
	"fmt"
	"strings"
)

type SubmissionDecision struct {
	Recipient       string
	Action          string
	Intent          string
	Status          string
	ReviewerComment string
	Account         bool
}

type SubmissionMailer struct {
	sender Sender
	from   string
}

func NewSubmissionMailer(sender Sender, from string) *SubmissionMailer {
	return &SubmissionMailer{sender: sender, from: from}
}

func (mailer *SubmissionMailer) SendDecision(ctx context.Context, decision SubmissionDecision) error {
	if strings.TrimSpace(decision.Recipient) == "" {
		return fmt.Errorf("submission decision recipient is required")
	}
	statusLabel := "已通过"
	if decision.Status == "CLOSED" {
		statusLabel = "已自动关闭"
	}
	if decision.Status == "REJECTED" {
		statusLabel = "未通过"
	}
	label := actionLabel(decision.Intent)
	if label == "" {
		label = actionLabel(decision.Action)
	}
	text := fmt.Sprintf("您的站点%s申请%s。", label, statusLabel)
	if comment := strings.TrimSpace(decision.ReviewerComment); comment != "" {
		text += "\n\n审核意见：\n" + comment
	}
	guidance := "请使用提交时保存的查询凭证查看完整状态。"
	if decision.Account {
		guidance = "请登录 HeyBlog，在“我的提交”中查看完整状态。"
	}
	text += "\n\n" + guidance
	html, err := RenderDefaultEmail(EmailTemplate{Title: "站点申请审核结果", Message: guidance, Preheader: "HeyBlog 站点申请审核结果", Details: []EmailDetail{{Label: "申请类型", Value: label}, {Label: "审核结果", Value: statusLabel}, {Label: "审核意见", Value: strings.TrimSpace(decision.ReviewerComment)}}})
	if err != nil {
		return fmt.Errorf("render submission email: %w", err)
	}
	if err := mailer.sender.Send(ctx, Message{From: mailer.from, To: decision.Recipient, Subject: "HeyBlog 站点申请审核结果", Text: text, HTML: html.HTML, InlineImage: html.InlineImage}); err != nil {
		return fmt.Errorf("send submission decision email: %w", err)
	}
	return nil
}

func actionLabel(action string) string {
	switch action {
	case "CREATE":
		return "新增收录"
	case "UPDATE":
		return "资料修改"
	case "DELETE":
		return "下架"
	case "RESTORE":
		return "恢复上架"
	case "RELIST":
		return "重新收录"
	case "RECLASSIFY":
		return "收录为博客"
	default:
		return ""
	}
}
