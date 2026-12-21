package desktop

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"local/loop/internal/app"
	"local/loop/internal/profile"
)

type chainNodeInfo struct {
	name     string
	source   string
	protocol string
	missing  bool
}

func (i chainNodeInfo) detail() string {
	if i.missing {
		return "节点已失效"
	}
	if i.protocol == "" {
		return i.source
	}
	if i.source == "" {
		return i.protocol
	}
	return i.source + " · " + i.protocol
}

type chainsPane struct {
	root       fyne.CanvasObject
	window     fyne.Window
	service    *app.Service
	summary    *widget.Label
	status     *widget.Label
	empty      *widget.Label
	add        *widget.Button
	list       *widget.List
	chains     []profile.ProxyChain
	sources    []profile.Subscription
	nodes      map[string]chainNodeInfo
	loadError  error
	available  bool
	busy       bool
	closed     atomic.Bool
	cancelWork context.CancelFunc
	post       func(func())
	OnBusy     func(bool)
	OnChanged  func()
}

func newChainsPane(window fyne.Window, service *app.Service) *chainsPane {
	p := &chainsPane{
		window:    window,
		service:   service,
		nodes:     map[string]chainNodeInfo{},
		available: true,
		post:      fyne.Do,
	}
	p.summary = quietLabel("")
	p.summary.Wrapping = fyne.TextWrapOff
	p.status = quietLabel("配置后，在策略组中选择对应的出口节点时会自动经由中转节点连接。当前支持两跳（中转 → 出口）。")
	p.status.Wrapping = fyne.TextWrapWord
	p.add = widget.NewButtonWithIcon("", theme.ContentAddIcon(), func() { p.openEditor(nil) })
	p.empty = wrappedLabel("暂无链式代理\n点击右上角 + 添加「中转节点 → 出口节点」。\n配置后，在策略组中选中对应出口节点即自动进入链式代理。")
	p.empty.Alignment = fyne.TextAlignCenter
	p.empty.Importance = widget.LowImportance

	p.list = widget.NewList(func() int { return len(p.chains) }, func() fyne.CanvasObject {
		return newChainListRow()
	}, func(id widget.ListItemID, object fyne.CanvasObject) {
		if id < 0 || id >= len(p.chains) {
			return
		}
		chain := p.chains[id]
		row := object.(*chainListRow)
		relay := p.nodeInfo(chain.Relay)
		exit := p.nodeInfo(chain.Exit)
		row.update(relay, exit, p.writable(), func() {
			c := chain
			p.openEditor(&c)
		}, func() {
			p.confirmDelete(chain)
		})
	})
	p.list.HideSeparators = true
	p.list.OnSelected = func(id widget.ListItemID) {
		p.list.UnselectAll()
	}

	colRelay := quietLabel("中转节点")
	colExit := quietLabel("出口节点")
	colRelay.TextStyle.Bold = true
	colExit.TextStyle.Bold = true
	colHeader := inset(0, 6, 12, 12, container.New(chainRowLayout{},
		homeLabel(colRelay),
		container.NewCenter(),
		homeLabel(colExit),
		container.NewHBox(),
	))

	listArea := container.NewStack(
		container.NewThemeOverride(p.list, chainListTheme{fyne.CurrentApp().Settings().Theme()}),
		container.NewCenter(p.empty),
	)
	body := collectionDetail(container.NewBorder(colHeader, inset(10, 0, 0, 0, p.status), nil, nil, listArea))
	heading := collectionPageHeader("链式代理", p.summary, collectionAction(p.add, colorAccent))
	p.root = container.NewBorder(heading, nil, nil, nil, body)
	p.Refresh()
	return p
}

func (p *chainsPane) Close() {
	if p.closed.Swap(true) {
		return
	}
	if p.cancelWork != nil {
		p.cancelWork()
	}
}

func (p *chainsPane) SetAvailable(available bool) {
	p.available = available
	p.updateButtons()
}

func (p *chainsPane) writable() bool {
	return !p.closed.Load() && p.available && !p.busy && p.loadError == nil
}

func (p *chainsPane) updateButtons() {
	setEnabled(p.add, p.writable())
	if p.loadError != nil {
		p.status.SetText("读取链式代理失败：" + p.loadError.Error())
		p.status.Importance = widget.WarningImportance
	} else {
		p.status.SetText("配置后，在策略组中选择对应的出口节点时会自动经由中转节点连接。当前支持两跳（中转 → 出口）。")
		p.status.Importance = widget.LowImportance
	}
	p.status.Refresh()
	p.list.Refresh()
}

func (p *chainsPane) Refresh() {
	p.loadError = nil
	sources, err := p.service.Store.Sources()
	if err != nil {
		p.loadError = err
	} else {
		p.sources = sources
		p.nodes = make(map[string]chainNodeInfo)
		for _, source := range sources {
			sourceName := source.Name
			if source.ID == "manual" {
				sourceName = "本地节点"
			}
			for _, node := range source.Nodes {
				kind, _ := node.Outbound["type"].(string)
				p.nodes[profile.NodeKey(source.ID, node.ID)] = chainNodeInfo{
					name:     node.Name,
					source:   sourceName,
					protocol: strings.ToUpper(kind),
				}
			}
		}
		chains, err := p.service.Store.Chains()
		if err != nil {
			p.loadError = err
		} else {
			p.chains = chains
		}
	}
	broken := 0
	for _, chain := range p.chains {
		if p.nodeInfo(chain.Relay).missing || p.nodeInfo(chain.Exit).missing {
			broken++
		}
	}
	if broken > 0 {
		p.summary.SetText(fmt.Sprintf("%d 条链式代理 · %d 条节点失效", len(p.chains), broken))
	} else {
		p.summary.SetText(fmt.Sprintf("%d 条链式代理", len(p.chains)))
	}
	if len(p.chains) == 0 {
		p.empty.Show()
	} else {
		p.empty.Hide()
	}
	p.updateButtons()
}

func (p *chainsPane) nodeInfo(key string) chainNodeInfo {
	if info, ok := p.nodes[key]; ok {
		return info
	}
	return chainNodeInfo{name: "已失效节点", missing: true}
}

func (p *chainsPane) openEditor(existing *profile.ProxyChain) {
	if !p.writable() {
		return
	}
	if len(p.nodes) < 2 {
		dialog.ShowInformation("节点不足", "配置链式代理至少需要 2 个可用节点，请先在「节点」页添加节点或订阅。", p.window)
		return
	}
	editor := newChainEditor(p, existing)
	editor.dialog.Show()
}

func (p *chainsPane) confirmDelete(chain profile.ProxyChain) {
	if !p.writable() {
		return
	}
	relay := p.nodeInfo(chain.Relay).name
	exit := p.nodeInfo(chain.Exit).name
	dialog.ShowConfirm("删除链式代理", fmt.Sprintf("删除「%s → %s」？\n删除后，选中出口节点「%s」时将不再经过中转。", relay, exit, exit), func(ok bool) {
		if !ok || !p.writable() {
			return
		}
		p.runMutation(func(ctx context.Context) error {
			_, err := p.service.DeleteChain(ctx, nil, chain.ID, false)
			return err
		}, func(err error) {
			if err != nil {
				dialog.ShowError(err, p.window)
			}
		})
	}, p.window)
}

func (p *chainsPane) saveChain(chain profile.ProxyChain, done func(error)) {
	if !p.writable() {
		done(fmt.Errorf("请等待当前操作完成"))
		return
	}
	p.runMutation(func(ctx context.Context) error {
		_, err := p.service.SaveChain(ctx, nil, chain, false)
		return err
	}, done)
}

func (p *chainsPane) runMutation(work func(context.Context) error, done func(error)) {
	p.busy = true
	p.updateButtons()
	if p.OnBusy != nil {
		p.OnBusy(true)
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.cancelWork = cancel
	go func() {
		err := work(ctx)
		cancel()
		if p.closed.Load() {
			return
		}
		p.post(func() {
			if p.closed.Load() {
				return
			}
			p.busy = false
			p.cancelWork = nil
			if p.OnBusy != nil {
				p.OnBusy(false)
			}
			p.Refresh()
			if err == nil && p.OnChanged != nil {
				p.OnChanged()
			}
			if done != nil {
				done(err)
			}
		})
	}()
}

// chainListRow displays one two-hop chain entry: left = relay, center = arrow,
// right = exit, trailing = edit & delete actions.
type chainListRow struct {
	widget.BaseWidget
	background                *surface
	relayBadgeBg, exitBadgeBg *surface
	relayIcon, exitIcon       *widget.Icon
	relayTitle, relayDetail   *widget.Label
	exitTitle, exitDetail     *widget.Label
	arrow                     *widget.Icon
	edit, remove              *widget.Button
	content                   fyne.CanvasObject
}

func newChainListRow() *chainListRow {
	r := &chainListRow{
		background:   themedSurface(colorMemberCard, 12).(*surface),
		relayBadgeBg: themedSurface(colorMemberBadge, 14).(*surface),
		exitBadgeBg:  themedSurface(colorBadgeProxy, 14).(*surface),
		relayIcon:    widget.NewIcon(theme.NewColoredResource(iconNodes, colorAccent)),
		exitIcon:     widget.NewIcon(theme.NewColoredResource(iconChain, colorBadgeProxyText)),
		relayTitle:   widget.NewLabelWithStyle("中转节点", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		relayDetail:  quietLabel("来源"),
		exitTitle:    widget.NewLabelWithStyle("出口节点", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		exitDetail:   quietLabel("来源"),
		arrow:        widget.NewIcon(theme.NewColoredResource(iconArrow, colorAccent)),
		edit:         widget.NewButtonWithIcon("", iconEdit, nil),
		remove:       widget.NewButtonWithIcon("", theme.NewColoredResource(iconTrash, theme.ColorNameError), nil),
	}
	for _, label := range []*widget.Label{r.relayTitle, r.relayDetail, r.exitTitle, r.exitDetail} {
		label.Wrapping = fyne.TextWrapOff
		label.Truncation = fyne.TextTruncateEllipsis
	}
	r.edit.Importance = widget.LowImportance
	r.remove.Importance = widget.LowImportance

	makeNodeCell := func(badgeBg *surface, icon *widget.Icon, title, detail *widget.Label) fyne.CanvasObject {
		badge := container.NewGridWrap(fyne.NewSize(28, 28), container.NewStack(badgeBg, inset(6, 6, 6, 6, icon)))
		text := newTitleDetail(title, detail)
		return container.NewBorder(nil, nil, inset(0, 0, 0, 10, container.NewCenter(badge)), nil, container.NewCenter(container.NewBorder(nil, nil, nil, nil, text)))
	}
	left := makeNodeCell(r.relayBadgeBg, r.relayIcon, r.relayTitle, r.relayDetail)
	right := makeNodeCell(r.exitBadgeBg, r.exitIcon, r.exitTitle, r.exitDetail)
	center := container.NewCenter(container.NewGridWrap(fyne.NewSize(18, 18), r.arrow))
	actions := container.NewHBox(r.edit, r.remove)

	inner := inset(8, 8, 12, 10, container.New(chainRowLayout{}, left, center, right, actions))
	r.content = inset(3, 3, 0, 0, container.NewStack(r.background, inner))
	r.ExtendBaseWidget(r)
	return r
}

func (r *chainListRow) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(r.content)
}

func (r *chainListRow) update(relay, exit chainNodeInfo, writable bool, onEdit, onDelete func()) {
	r.relayTitle.SetText(relay.name)
	r.relayDetail.SetText(relay.detail())
	if relay.missing {
		r.relayDetail.Importance = widget.WarningImportance
		r.relayBadgeBg.name = colorBadgeReject
		r.relayIcon.SetResource(theme.NewColoredResource(iconNodes, theme.ColorNameError))
	} else {
		r.relayDetail.Importance = widget.LowImportance
		r.relayBadgeBg.name = colorMemberBadge
		r.relayIcon.SetResource(theme.NewColoredResource(iconNodes, colorAccent))
	}
	r.relayDetail.Refresh()
	r.relayBadgeBg.Refresh()

	r.exitTitle.SetText(exit.name)
	r.exitDetail.SetText(exit.detail())
	if exit.missing {
		r.exitDetail.Importance = widget.WarningImportance
		r.exitBadgeBg.name = colorBadgeReject
		r.exitIcon.SetResource(theme.NewColoredResource(iconChain, theme.ColorNameError))
	} else {
		r.exitDetail.Importance = widget.LowImportance
		r.exitBadgeBg.name = colorBadgeProxy
		r.exitIcon.SetResource(theme.NewColoredResource(iconChain, colorBadgeProxyText))
	}
	r.exitDetail.Refresh()
	r.exitBadgeBg.Refresh()

	if relay.missing || exit.missing {
		r.arrow.SetResource(theme.NewColoredResource(iconArrow, theme.ColorNameError))
	} else {
		r.arrow.SetResource(theme.NewColoredResource(iconArrow, colorAccent))
	}

	r.edit.OnTapped = onEdit
	r.remove.OnTapped = onDelete
	setEnabled(r.edit, writable)
	setEnabled(r.remove, writable)
	r.Refresh()
}

type chainRowLayout struct{}

func (chainRowLayout) MinSize(objects []fyne.CanvasObject) fyne.Size {
	var h float32
	for _, o := range objects {
		h = fyne.Max(h, o.MinSize().Height)
	}
	return fyne.NewSize(460, fyne.Max(46, h))
}

func (chainRowLayout) Layout(objects []fyne.CanvasObject, size fyne.Size) {
	const arrowW float32 = 34
	const actionsW float32 = 76
	const gap float32 = 8
	avail := fyne.Max(0, size.Width-arrowW-actionsW-gap*3)
	colW := avail / 2
	x := float32(0)
	objects[0].Move(fyne.NewPos(x, 0))
	objects[0].Resize(fyne.NewSize(colW, size.Height))
	x += colW + gap
	objects[1].Move(fyne.NewPos(x, 0))
	objects[1].Resize(fyne.NewSize(arrowW, size.Height))
	x += arrowW + gap
	objects[2].Move(fyne.NewPos(x, 0))
	objects[2].Resize(fyne.NewSize(colW, size.Height))
	x += colW + gap
	actionsSize := objects[3].MinSize()
	ay := (size.Height - actionsSize.Height) / 2
	objects[3].Move(fyne.NewPos(size.Width-actionsSize.Width, fyne.Max(0, ay)))
	objects[3].Resize(fyne.NewSize(actionsSize.Width, fyne.Min(size.Height, actionsSize.Height)))
}

type chainListTheme struct{ fyne.Theme }

func (t chainListTheme) Size(n fyne.ThemeSizeName) float32 {
	switch n {
	case theme.SizeNameSeparatorThickness, theme.SizeNamePadding:
		return 0
	}
	return t.Theme.Size(n)
}
