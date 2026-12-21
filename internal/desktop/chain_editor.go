package desktop

import (
	"fmt"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"local/loop/internal/profile"
)

type chainEditor struct {
	pane                 *chainsPane
	dialog               *dialog.CustomDialog
	pickerDialog         *dialog.CustomDialog
	root                 fyne.CanvasObject
	relayRow, exitRow    *infoRow
	relayPick, exitPick  *widget.Button
	warning, message     *widget.Label
	save                 *widget.Button
	chainID              string
	relayKey, exitKey    string
	adding, busy, closed bool
}

func newChainEditor(p *chainsPane, existing *profile.ProxyChain) *chainEditor {
	e := &chainEditor{pane: p, adding: existing == nil}
	if existing != nil {
		e.chainID = existing.ID
		e.relayKey = existing.Relay
		e.exitKey = existing.Exit
	}
	e.relayPick = widget.NewButton("选择节点", func() { e.openPicker(true) })
	e.exitPick = widget.NewButton("选择节点", func() { e.openPicker(false) })
	e.relayRow = newInfoRow(theme.SizeNameText, 10, 12, 20, theme.NewColoredResource(iconNodes, colorAccent), e.relayPick)
	e.exitRow = newInfoRow(theme.SizeNameText, 10, 12, 20, theme.NewColoredResource(iconChain, colorBadgeProxyText), e.exitPick)

	e.warning = wrappedLabel("")
	e.warning.Importance = widget.WarningImportance
	e.warning.Hide()
	e.message = wrappedLabel("")
	e.message.Importance = widget.DangerImportance
	e.message.Hide()

	e.save = widget.NewButtonWithIcon("保存", theme.DocumentSaveIcon(), e.submit)
	e.save.Importance = widget.HighImportance

	connector := container.NewCenter(container.NewHBox(
		widget.NewIcon(theme.NewColoredResource(iconDown, colorAccent)),
		quietLabel("经由中转节点连接至出口节点"),
	))
	relayCard := panel(container.NewVBox(quietLabel("中转节点（第一跳）"), e.relayRow))
	exitCard := panel(container.NewVBox(quietLabel("出口节点（第二跳 · 在策略组中选中此节点即生效）"), e.exitRow))

	footer := container.NewVBox(e.warning, e.message, container.NewHBox(
		layout.NewSpacer(),
		widget.NewButton("取消", func() { e.dialog.Hide() }),
		e.save,
	))
	e.root = container.NewBorder(nil, footer, nil, nil, container.NewVBox(relayCard, connector, exitCard))

	title := "新建链式代理"
	if !e.adding {
		title = "编辑链式代理"
	}
	e.dialog = dialog.NewCustomWithoutButtons(title, e.root, p.window)
	e.dialog.SetOnClosed(func() {
		e.closed = true
		if e.pickerDialog != nil {
			e.pickerDialog.Hide()
		}
	})
	e.dialog.Resize(fyne.NewSize(560, 410))
	e.refreshSelection()
	return e
}

func (e *chainEditor) refreshSelection() {
	if e.relayKey == "" {
		e.relayRow.setText("未选择中转节点", "点击右侧按钮选择第一跳节点")
	} else {
		info := e.pane.nodeInfo(e.relayKey)
		e.relayRow.setText(info.name, info.detail())
	}
	if e.exitKey == "" {
		e.exitRow.setText("未选择出口节点", "点击右侧按钮选择第二跳节点")
	} else {
		info := e.pane.nodeInfo(e.exitKey)
		e.exitRow.setText(info.name, info.detail())
	}
	e.updateProtocolWarning()
	e.message.Hide()
	e.root.Refresh()
}

func (e *chainEditor) updateProtocolWarning() {
	if e.relayKey == "" || e.exitKey == "" {
		e.warning.Hide()
		return
	}
	relay := e.pane.nodeInfo(e.relayKey)
	exit := e.pane.nodeInfo(e.exitKey)
	udpExit := exit.protocol == "HYSTERIA2" || exit.protocol == "HYSTERIA" || exit.protocol == "TUIC"
	if udpExit && relay.protocol == "HTTP" {
		e.warning.SetText(fmt.Sprintf("提示：出口节点使用 UDP 协议（%s），HTTP 中转通常不支持 UDP 转发，可能无法正常连通。", exit.protocol))
		e.warning.Show()
		return
	}
	e.warning.Hide()
}

func (e *chainEditor) disabledNodes(pickingRelay bool) map[string]string {
	disabled := map[string]string{}
	if pickingRelay && e.exitKey != "" {
		disabled[e.exitKey] = "已选为出口节点"
	}
	if !pickingRelay && e.relayKey != "" {
		disabled[e.relayKey] = "已选为中转节点"
	}
	for _, chain := range e.pane.chains {
		if chain.ID == e.chainID {
			continue
		}
		if pickingRelay {
			if _, exists := disabled[chain.Exit]; !exists {
				disabled[chain.Exit] = "已作为其他链出口"
			}
		} else {
			if _, exists := disabled[chain.Exit]; !exists {
				disabled[chain.Exit] = "已配置链式代理"
			}
			if _, exists := disabled[chain.Relay]; !exists {
				disabled[chain.Relay] = "已作为其他链中转"
			}
		}
	}
	return disabled
}

func (e *chainEditor) openPicker(pickingRelay bool) {
	if e.closed || e.busy || e.pickerDialog != nil {
		return
	}
	disabled := e.disabledNodes(pickingRelay)
	current := e.exitKey
	title := "选择出口节点"
	if pickingRelay {
		current = e.relayKey
		title = "选择中转节点"
	}
	var dlg *dialog.CustomDialog
	picker := newChainNodePicker(e.pane.sources, current, disabled, func(key string) {
		if e.closed || e.busy {
			return
		}
		if pickingRelay {
			e.relayKey = key
		} else {
			e.exitKey = key
		}
		e.refreshSelection()
		if dlg != nil {
			dlg.Hide()
		}
	})
	search := widget.NewEntry()
	search.SetPlaceHolder("搜索节点名称或订阅")
	empty := quietLabel("没有找到匹配的节点")
	empty.Alignment = fyne.TextAlignCenter
	empty.Hide()
	search.OnChanged = func(query string) {
		picker.filter(query)
		if picker.visible != nil && !picker.visible[""] {
			empty.Show()
		} else {
			empty.Hide()
		}
	}
	footer := container.NewHBox(layout.NewSpacer(), widget.NewButton("取消", func() { dlg.Hide() }))
	content := container.NewBorder(
		container.NewVBox(search, quietLabel("点击节点即可选择；不可串联的节点已自动禁用。")),
		footer, nil, nil,
		container.NewStack(picker.tree, container.NewCenter(empty)),
	)
	dlg = dialog.NewCustomWithoutButtons(title, content, e.pane.window)
	dlg.SetOnClosed(func() {
		if e.pickerDialog == dlg {
			e.pickerDialog = nil
		}
	})
	dlg.Resize(fyne.NewSize(540, 480))
	e.pickerDialog = dlg
	dlg.Show()
}

func (e *chainEditor) submit() {
	if e.closed || e.busy {
		return
	}
	if e.relayKey == "" {
		e.showError(fmt.Errorf("请选择中转节点"))
		return
	}
	if e.exitKey == "" {
		e.showError(fmt.Errorf("请选择出口节点"))
		return
	}
	if e.relayKey == e.exitKey {
		e.showError(fmt.Errorf("中转节点和出口节点不能相同"))
		return
	}
	e.busy = true
	e.save.Disable()
	e.relayPick.Disable()
	e.exitPick.Disable()
	e.pane.saveChain(profile.ProxyChain{ID: e.chainID, Relay: e.relayKey, Exit: e.exitKey}, func(err error) {
		e.busy = false
		if e.closed {
			return
		}
		e.save.Enable()
		e.relayPick.Enable()
		e.exitPick.Enable()
		if err != nil {
			e.showError(err)
			return
		}
		e.dialog.Hide()
	})
}

func (e *chainEditor) showError(err error) {
	e.message.SetText(err.Error())
	e.message.Show()
	e.root.Refresh()
}

type chainNodeOption struct {
	label  string
	detail string
	key    string
}

type chainNodePicker struct {
	tree     *widget.Tree
	options  map[string]chainNodeOption
	children map[string][]string
	visible  map[string]bool
	current  string
	disabled map[string]string
	onPick   func(string)
}

func newChainNodePicker(sources []profile.Subscription, current string, disabled map[string]string, onPick func(string)) *chainNodePicker {
	p := &chainNodePicker{
		options:  map[string]chainNodeOption{},
		children: map[string][]string{},
		current:  current,
		disabled: disabled,
		onPick:   onPick,
	}
	branch := func(parent, id, label string) {
		p.children[parent] = append(p.children[parent], id)
		p.children[id] = []string{}
		p.options[id] = chainNodeOption{label: label}
	}
	for _, source := range sources {
		if len(source.Nodes) == 0 {
			continue
		}
		branchID := "source:" + source.ID
		label := source.Name
		if source.ID == "manual" {
			label = "本地节点"
		}
		branch("", branchID, fmt.Sprintf("%s（%d）", label, len(source.Nodes)))
		for _, node := range source.Nodes {
			key := profile.NodeKey(source.ID, node.ID)
			id := "node:" + key
			kind, _ := node.Outbound["type"].(string)
			p.children[branchID] = append(p.children[branchID], id)
			p.options[id] = chainNodeOption{
				label:  node.Name,
				detail: strings.ToUpper(kind),
				key:    key,
			}
		}
	}
	p.tree = widget.NewTree(func(id string) []string {
		if p.visible == nil {
			return p.children[id]
		}
		var out []string
		for _, child := range p.children[id] {
			if p.visible[child] {
				out = append(out, child)
			}
		}
		return out
	}, func(id string) bool {
		_, ok := p.children[id]
		return ok
	}, func(bool) fyne.CanvasObject {
		title := widget.NewLabel("")
		title.Truncation = fyne.TextTruncateEllipsis
		tag := quietLabel("")
		tag.Wrapping = fyne.TextWrapOff
		return container.NewBorder(nil, nil, nil, tag, title)
	}, func(id string, isBranch bool, object fyne.CanvasObject) {
		row := object.(*fyne.Container)
		title := row.Objects[0].(*widget.Label)
		tag := row.Objects[1].(*widget.Label)
		item := p.options[id]
		title.SetText(item.label)
		title.TextStyle.Bold = isBranch
		title.Importance = widget.MediumImportance
		if isBranch {
			tag.SetText("")
			title.Refresh()
			tag.Refresh()
			return
		}
		if reason, blocked := p.disabled[item.key]; blocked {
			title.Importance = widget.LowImportance
			tag.SetText(reason)
		} else if item.key == p.current {
			title.Importance = widget.HighImportance
			tag.SetText("当前选择")
		} else {
			tag.SetText(item.detail)
		}
		title.Refresh()
		tag.Refresh()
	})
	p.tree.OnSelected = func(id string) {
		p.tree.UnselectAll()
		item, ok := p.options[id]
		if !ok || item.key == "" {
			return
		}
		if _, blocked := p.disabled[item.key]; blocked {
			return
		}
		if p.onPick != nil {
			p.onPick(item.key)
		}
	}
	p.tree.OpenAllBranches()
	return p
}

func (p *chainNodePicker) filter(query string) {
	query = strings.ToLower(strings.TrimSpace(query))
	p.visible = nil
	if query != "" {
		p.visible = map[string]bool{}
		var visit func(string, bool) bool
		visit = func(id string, parentMatch bool) bool {
			opt := p.options[id]
			match := parentMatch || (id != "" && (strings.Contains(strings.ToLower(opt.label), query) || strings.Contains(strings.ToLower(opt.detail), query)))
			found := match
			for _, child := range p.children[id] {
				if visit(child, match) {
					found = true
				}
			}
			p.visible[id] = found
			return found
		}
		visit("", false)
	}
	p.tree.Refresh()
	if query != "" {
		p.tree.OpenAllBranches()
	}
}
