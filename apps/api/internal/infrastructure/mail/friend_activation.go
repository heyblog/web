package mail

import "context"

// This result is distinct from approval of the recommended site.
func (m *SubmissionMailer) SendFriendActivation(ctx context.Context, recipient string) error {
	const subject = "HeyBlog 友链已建立"
	const text = "您推荐的站点已通过审核，等待中的友链现已建立。请登录 HeyBlog，在个人区的站点管理中查看。"
	html, err := RenderDefaultEmail(EmailTemplate{Title: subject, Message: text, Preheader: subject})
	if err != nil {
		return err
	}
	return m.sender.Send(ctx, Message{From: m.from, To: recipient, Subject: subject, Text: text, HTML: html.HTML, InlineImage: html.InlineImage})
}
