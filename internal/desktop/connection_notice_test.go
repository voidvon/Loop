package desktop

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"
	"local/loop/internal/app"
	"local/loop/internal/profile"
	"local/loop/internal/testutil"
)

const resetConnectionError = `节点连接测试失败: Get "https://www.gstatic.com/generate_204": read tcp 127.0.0.1:65129->127.0.0.1:2081: read: connection reset by peer`

func TestConnectionFailureStaysCompactAndDetailsCanBeCopied(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	a.Settings().SetTheme(newClientTheme())
	w := a.NewWindow("connection failure")
	defer w.Close()
	p := newConnectionNotice(w, "/test/state/daemon.log")
	w.SetContent(p.root)
	w.Resize(fyne.NewSize(800, 600))
	p.SetError(resetConnectionError)
	if !p.details.Visible() || p.message.Text != "测试连接被中断，请切换节点后重试。" {
		t.Fatal("connection failure did not show a concise explanation", p.message.Text)
	}
	test.Tap(p.details)
	popup := w.Canvas().Overlays().Top()
	if popup == nil {
		t.Fatal("error details did not open")
	}
	var copyButton *widget.Button
	var fullDetails *widget.Label
	visitConnectionObjects(popup, func(object fyne.CanvasObject) {
		if button, ok := object.(*widget.Button); ok && button.Text == "复制详情" {
			copyButton = button
		}
		if label, ok := object.(*widget.Label); ok && strings.Contains(label.Text, resetConnectionError) {
			fullDetails = label
		}
	})
	if copyButton == nil || fullDetails == nil || !fullDetails.Selectable || !strings.Contains(fullDetails.Text, "/test/state/daemon.log") {
		t.Fatal("details lost the original error or log location")
	}
	test.Tap(copyButton)
	if a.Clipboard().Content() != resetConnectionError+"\n\n后台日志：/test/state/daemon.log" {
		t.Fatal("copy truncated or changed error details")
	}
	p.SetError("")
	if p.details.Visible() || p.message.Text != connectionHint || p.raw != "" {
		t.Fatal("recovery left the previous failure visible")
	}
}

func TestConnectionFailureLayoutAndLongDetailsStayWithinBounds(t *testing.T) {
	a := test.NewApp()
	defer a.Quit()
	th := newClientTheme()
	if fonts, err := loadSystemFonts(); err == nil {
		th.fonts = fonts
	}
	a.Settings().SetTheme(th)
	w := a.NewWindow("home failure layout")
	defer w.Close()
	status, toggle := widget.NewLabel("未连接"), widget.NewButton("启动", nil)
	shell := newDesktopShell(w, app.NewService(app.Options{Store: testutil.NewStore(t)}), nil,
		status, toggle, func() bool { return false }, func(profile.Mode) {}, func(bool) {})
	defer shell.documents.Close()
	shell.homeNotice.SetError(resetConnectionError)
	w.SetContent(shell.root)
	w.Show()
	for _, mode := range []string{appearanceLight, appearanceDark} {
		th.mode = mode
		a.Settings().SetTheme(th)
		for _, width := range []float32{1100, 900} {
			w.Resize(fyne.NewSize(width, 720))
			image := w.Canvas().Capture()
			message := shell.homeNotice.message
			messageBottom := a.Driver().AbsolutePositionForObject(message).Y + message.Size().Height
			buttonTop := a.Driver().AbsolutePositionForObject(toggle).Y
			if messageBottom >= buttonTop || toggle.Disabled() || toggle.Size().Height < 34 {
				t.Fatalf("error text obscured the connection button at width %.0f", width)
			}
			visitConnectionObjects(shell.pages[pageHome], func(object fyne.CanvasObject) {
				if label, ok := object.(*widget.Label); ok && strings.Contains(label.Text, "127.0.0.1") && strings.Contains(label.Text, "reset by peer") {
					t.Fatal("raw network error leaked onto the home card")
				}
			})
			if dir := os.Getenv("LOOP_UI_PREVIEW_DIR"); dir != "" && width == 900 {
				file, err := os.Create(filepath.Join(dir, "connection-failure-"+mode+".png"))
				if err != nil {
					t.Fatal(err)
				}
				err = png.Encode(file, image)
				file.Close()
				if err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	// Even unusually tall content must grow the card instead of covering its
	// fixed action row or the dashboard's next row.
	status.SetText(strings.Repeat("连接状态说明\n", 8))
	shell.root.Refresh()
	w.Canvas().Capture()
	statusBottom := a.Driver().AbsolutePositionForObject(status).Y + status.Size().Height
	if statusBottom >= a.Driver().AbsolutePositionForObject(toggle).Y {
		t.Fatal("dashboard kept a fixed card height after its content grew")
	}
	longError := strings.Repeat(resetConnectionError+"\n", 50)
	d := newErrorDetailsDialog(w, longError, "")
	d.Show()
	w.Canvas().Capture()
	var popup *widget.PopUp
	visitConnectionObjects(w.Canvas().Overlays().Top(), func(object fyne.CanvasObject) {
		if value, ok := object.(*widget.PopUp); ok {
			popup = value
		}
	})
	if popup == nil {
		t.Fatal("error dialog popup is missing")
	}
	if popup.Content.Size().Height > w.Canvas().Size().Height || popup.Content.Size().Width > w.Canvas().Size().Width {
		t.Fatal("long error details expanded beyond the window")
	}
	var scroll *container.Scroll
	visitConnectionObjects(popup.Content, func(object fyne.CanvasObject) {
		if value, ok := object.(*container.Scroll); ok {
			scroll = value
		}
	})
	if scroll == nil || scroll.Content.MinSize().Height <= scroll.Size().Height {
		t.Fatal("long error details did not remain scrollable")
	}
}

func visitConnectionObjects(root fyne.CanvasObject, visit func(fyne.CanvasObject)) {
	seen := map[fyne.CanvasObject]bool{}
	var walk func(fyne.CanvasObject)
	walk = func(object fyne.CanvasObject) {
		if seen[object] {
			return
		}
		seen[object] = true
		visit(object)
		switch object := object.(type) {
		case *fyne.Container:
			for _, child := range object.Objects {
				walk(child)
			}
		case fyne.Widget:
			for _, child := range test.WidgetRenderer(object).Objects() {
				walk(child)
			}
		}
	}
	walk(root)
}
