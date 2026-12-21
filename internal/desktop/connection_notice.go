package desktop

import (
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

const connectionHint = "默认入口与 TUN 跟随首页模式；全局入口独立代理。"

type connectionNotice struct {
	root    *fyne.Container
	message *widget.Label
	details *widget.Button
	raw     string
}

func newConnectionNotice(window fyne.Window, logPath string) *connectionNotice {
	p := &connectionNotice{message: quietLabel(connectionHint)}
	p.details = widget.NewButton("查看详情", func() { showErrorDetails(window, p.raw, logPath) })
	p.details.Importance = widget.LowImportance
	p.details.Hide()
	link := container.NewThemeOverride(p.details, compactActionTheme{fyne.CurrentApp().Settings().Theme()})
	p.root = container.NewBorder(nil, nil, nil, link, homeLabel(p.message))
	return p
}

func (p *connectionNotice) SetError(raw string) {
	if raw == p.raw {
		return
	}
	p.raw = raw
	p.message.Importance = widget.LowImportance
	p.message.SetText(connectionHint)
	p.details.Hide()
	if raw != "" {
		p.message.Importance = widget.WarningImportance
		p.message.SetText(connectionErrorSummary(raw))
		p.details.Show()
	}
	p.root.Refresh()
}

// Errors cross the daemon boundary as text. Summarize recognizable failures
// without presenting local socket addresses or URLs as the primary message.
func connectionErrorSummary(raw string) string {
	text := strings.ToLower(raw)
	switch {
	case strings.Contains(text, "connection reset"), strings.Contains(text, "broken pipe"), strings.Contains(text, "unexpected eof"):
		return "测试连接被中断，请切换节点后重试。"
	case strings.Contains(text, "timeout"), strings.Contains(text, "deadline exceeded"), strings.Contains(text, "超时"):
		return "连接超时，请检查网络或切换节点。"
	case strings.Contains(text, "connection refused"):
		return "连接被拒绝，请检查节点配置或切换节点。"
	case strings.Contains(text, "no such host"), strings.Contains(text, "server misbehaving"):
		return "地址解析失败，请检查网络和节点地址。"
	case strings.Contains(text, "x509"), strings.Contains(text, "certificate"):
		return "安全连接验证失败，请检查节点配置。"
	case strings.Contains(text, "address already in use"):
		return "代理端口被占用，请在“代理端口”中调整。"
	case strings.Contains(text, "找不到 sing-box"), strings.Contains(text, "找不到内核"):
		return "未找到代理内核，请重新安装完整应用包。"
	case strings.Contains(text, "配置检查失败"), strings.Contains(text, "内核配置检查失败"):
		return "配置未通过检查，请修正后重试。"
	case strings.Contains(text, "节点连接测试失败"):
		return "节点连通性测试未通过，请切换节点后重试。"
	default:
		return "操作未完成，请查看详情后重试。"
	}
}

func showErrorDetails(window fyne.Window, raw, logPath string) {
	newErrorDetailsDialog(window, raw, logPath).Show()
}

func newErrorDetailsDialog(window fyne.Window, raw, logPath string) *dialog.CustomDialog {
	text := raw
	if logPath != "" {
		text += "\n\n后台日志：" + logPath
	}
	details := widget.NewLabel(text)
	details.Wrapping = fyne.TextWrapBreak
	details.Selectable = true
	details.SizeName = theme.SizeNameCaptionText
	summary := wrappedLabel(connectionErrorSummary(raw))
	summary.Importance = widget.WarningImportance
	content := container.NewBorder(summary, nil, nil, nil, container.NewVScroll(details))
	d := dialog.NewCustom("错误详情", "关闭", content, window)
	copy := widget.NewButtonWithIcon("复制详情", theme.ContentCopyIcon(), func() { fyne.CurrentApp().Clipboard().SetContent(text) })
	d.SetButtons([]fyne.CanvasObject{copy, widget.NewButton("关闭", d.Hide)})
	size := window.Canvas().Size()
	d.Resize(fyne.NewSize(fyne.Min(600, size.Width-64), fyne.Min(360, size.Height-64)))
	return d
}
