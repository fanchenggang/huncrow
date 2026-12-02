package app

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/Licoy/huncrow/internal/gitx"
	"github.com/Licoy/huncrow/internal/icons"
	"github.com/Licoy/huncrow/internal/theme"
	"github.com/Licoy/huncrow/locales"
)

// branchPicker is the title bar's branch picker: open under the branch
// switcher, the text typed, and the branches it finds in.
type branchPicker struct {
	open bool
	text string
	// creating tells that the text typed names a new branch.
	creating bool
	input    ui.Handle
	// sel is the row chosen, for the text typed, built.
	sel      int
	built    string
	list     ui.ListState
	branches []gitx.Branch
	loading  bool
	err      string
	gen      uint64
}

// branchItem is a row of the branch picker: a group's title, a branch, or
// making a new one.
type branchItem struct {
	header string
	branch gitx.Branch
	hl     []int
	// create is the name of the branch the row makes; newPrompt asks
	// for one.
	create    string
	newPrompt bool
}

// branchLabel is the branch the switcher shows: HEAD's, or its commit
// when detached.
func branchLabel(st gitx.Status) string {
	if st.Detached || st.Branch == "" {
		if len(st.Head) > 7 {
			return st.Head[:7]
		}
		return st.Head
	}
	return st.Branch
}

// toggleBranches opens the branch picker, reading the branches in the
// background, or closes it.
func (w *Workbench) toggleBranches() {
	b := &w.branches
	if b.open {
		b.open = false
		return
	}
	g := &w.git
	if g.repo == nil {
		return
	}
	b.open, b.text, b.creating, b.sel, b.err = true, "", false, 0, ""
	b.loading = true
	b.gen++
	gen, repo, ctx := b.gen, g.repo, g.ctx
	go func() {
		branches, err := repo.Branches(ctx)
		w.update(func() {
			if gen != w.branches.gen {
				return
			}
			b.loading, b.branches, b.err = false, branches, ""
			if err != nil {
				b.err = shortMessage(err)
			}
		})
	}()
}

// branchItems are the picker's rows for the text typed: making a new
// branch first while nothing is typed, the local branches, the remote
// ones without a local branch tracking them, and making a branch of the
// name typed last, as none has it.
func (w *Workbench) branchItems() []branchItem {
	b := &w.branches
	name := strings.TrimSpace(b.text)
	if b.creating {
		if name == "" {
			return nil
		}
		return []branchItem{{create: name}}
	}
	tracked := map[string]bool{}
	exact := false
	for _, br := range b.branches {
		if !br.Remote {
			tracked[br.Upstream] = true
			exact = exact || br.Name == name
		}
	}
	var local, remote []branchItem
	for _, br := range b.branches {
		if br.Remote && tracked[br.Name] {
			continue
		}
		hl, _, ok := fuzzy(name, br.Name)
		if !ok {
			continue
		}
		it := branchItem{branch: br, hl: hl}
		if br.Remote {
			remote = append(remote, it)
		} else {
			local = append(local, it)
		}
	}
	var items []branchItem
	if name == "" {
		items = append(items, branchItem{newPrompt: true})
	}
	if len(local) > 0 {
		items = append(items, branchItem{header: locales.BranchLocal()})
		items = append(items, local...)
	}
	if len(remote) > 0 {
		items = append(items, branchItem{header: locales.BranchRemote()})
		items = append(items, remote...)
	}
	if name != "" && !exact {
		items = append(items, branchItem{create: name})
	}
	return items
}

// moveBranch moves the row chosen by step, past the groups' titles.
func (w *Workbench) moveBranch(items []branchItem, step int) {
	b := &w.branches
	n := len(items)
	for i := 1; i <= n; i++ {
		next := ((b.sel+step*i)%n + n) % n
		if items[next].header == "" {
			b.sel = next
			b.list.ScrollIntoView(next)
			return
		}
	}
}

// chooseBranch does what a row does: switch to its branch, make a new
// one, or ask for its name.
func (w *Workbench) chooseBranch(it branchItem) {
	b := &w.branches
	switch {
	case it.header != "":
		return
	case it.newPrompt:
		b.creating, b.text, b.sel = true, "", 0
		b.input.Focus()
		return
	}
	b.open = false
	g := &w.git
	if g.repo == nil || g.busy {
		return
	}
	name, create := it.branch.Name, it.create != ""
	if create {
		name = it.create
	} else if it.branch.Current {
		return
	}
	if !create {
		if it.branch.Remote {
			w.refAction("checkout", browserRef{CommitRef: gitx.CommitRef{Name: it.branch.Name, Kind: gitx.RefRemote}}, g.operation)
		} else {
			w.checkoutRef(gitx.CheckoutTarget{Branch: name})
		}
		return
	}
	g.busy = true
	cmdName := "checkout " + name
	if create {
		cmdName = "checkout -b " + name
	}
	w.logf(outputGit, false, locales.OutputGitCommand(cmdName))
	w.gitWrite(func(ctx context.Context, r *gitx.Repo) error {
		if create {
			return r.CreateBranch(ctx, name, "", true)
		}
		return r.Checkout(ctx, name)
	}, func(err error) {
		w.git.busy = false
		switch {
		case err == nil:
			w.toast(locales.BranchSwitched(name))
		case errors.Is(err, context.Canceled):
		default:
			w.logf(outputGit, true, locales.OutputGitCommandFailed(cmdName, gitMessage(err)))
			title := locales.BranchCheckoutFailed(name)
			if create {
				title = locales.BranchCreateFailed(name)
			}
			w.ask = &askRequest{title: title, body: gitMessage(err), open: true}
		}
	})
}

// branchPanel is the branch picker open under the switcher: the input,
// and the branches.
func (w *Workbench) branchPanel(c *ui.Context, p *theme.Palette, entry ui.Element) {
	b := &w.branches
	if !b.open {
		return
	}
	items := w.branchItems()
	if b.built != b.text {
		b.built, b.sel = b.text, -1
	}
	if b.sel >= len(items) || b.sel < 0 || len(items) > 0 && items[b.sel].header != "" {
		b.sel = slices.IndexFunc(items, func(it branchItem) bool { return it.header == "" })
	}
	ui.Overlay(c, func() {
		panel := ui.Column(c.Key("branch-panel")).AttachTo(entry, ui.AnchorBottomStart, ui.AnchorTopStart).
			Width(theme.BranchPickerWidth).AlignItems(ui.Stretch).Background(p.Elev).Border(theme.Hairline, p.Line).
			Radius(theme.RadiusXL).Clip().Role(ui.RoleDialog).Label(locales.TitleSwitchBranch())
		theme.ShadowPopover.On(panel, p)
		panel.Children(func() {
			w.branchInput(c, p, items)
			ui.Box(c).Height(theme.Hairline).Background(p.Line)
			w.branchList(c, p, items)
		})
		if panel.PressedOutside() || panel.OverlayShortcut(0, ui.KeyEscape) {
			b.open = false
		}
	})
}

func (w *Workbench) branchInput(c *ui.Context, p *theme.Palette, items []branchItem) {
	b := &w.branches
	placeholder := locales.BranchPlaceholder()
	icon := icons.Search
	if b.creating {
		placeholder, icon = locales.BranchNewPlaceholder(), icons.NewBranch
	}
	ui.Row(c).Height(theme.OmniInputHeight).Padding(0, theme.Space12).Gap(theme.Space8).Children(func() {
		ui.Icon(c, icon).FontSize(theme.IconSize).TextColor(p.Text3)
		in := ui.TextInputBase(c.Key("branch-input"), &b.text).Bind(&b.input).Grow(1).MinWidth(0).
			FontSize(theme.FontBody).TextColor(p.Text).Placeholder(placeholder).PlaceholderColor(p.Text3).
			Label(placeholder).AutoFocus()
		switch {
		case len(items) > 0 && in.Shortcut(0, ui.KeyDown):
			w.moveBranch(items, 1)
		case len(items) > 0 && in.Shortcut(0, ui.KeyUp):
			w.moveBranch(items, -1)
		case in.Submitted():
			if b.sel >= 0 && b.sel < len(items) {
				w.chooseBranch(items[b.sel])
			}
		case in.Shortcut(0, ui.KeyEscape):
			b.open = false
		}
	})
}

func (w *Workbench) branchList(c *ui.Context, p *theme.Palette, items []branchItem) {
	b := &w.branches
	if len(items) == 0 {
		msg := locales.BranchNone()
		switch {
		case b.loading:
			msg = locales.BranchLoading()
		case b.err != "":
			msg = b.err
		case b.creating:
			msg = locales.BranchNewPlaceholder()
		}
		ui.Text(c, msg).FontSize(theme.FontUI).TextColor(p.Text3).Padding(theme.Space10, theme.Space14)
		return
	}
	ui.List(c.Key("branch-list"), &b.list, len(items)).MaxHeight(theme.BranchListMax).
		Padding(theme.Space4, theme.ScrollbarGutter, theme.Space4, theme.Space4).
		Label(locales.TitleSwitchBranch()).Rows(func(row ui.ListRow) {
		c := row.Context
		it := items[row.Index]
		if it.header != "" {
			ui.Row(c).Height(theme.OmniRowHeight).Padding(0, theme.Space10).Role(ui.RoleHeading).Children(func() {
				ui.Text(c, it.header).FontSize(theme.FontCaption).FontWeight(theme.WeightSemibold).TextColor(p.Text3).
					SingleLine()
			})
			return
		}
		title, icon, color := it.branch.Name, icons.Branch, p.Text3
		switch {
		case it.newPrompt:
			title, icon = locales.BranchNew(), icons.NewBranch
		case it.create != "":
			title, icon = locales.BranchCreate(it.create), icons.NewBranch
		case it.branch.Current:
			icon, color = icons.Check, p.AccentText
		case it.branch.Remote:
			icon = icons.Remote
		}
		r := ui.Row(c).Height(theme.OmniRowHeight).Padding(0, theme.Space10).Gap(theme.Space8).Radius(theme.RadiusM).
			FontSize(theme.FontUI).TextColor(p.Text).Cursor(ui.CursorPointer)
		if row.Hovered() {
			r.Background(p.Hover)
		}
		if row.Index == b.sel {
			color = p.AccentText
			r.TextColor(p.AccentText).Background(p.Select)
		}
		r.Label(title).Children(func() {
			ui.Icon(c, icon).FontSize(theme.IconSize).TextColor(color).Shrink(0)
			ui.RichText(c, highlight(title, it.hl, p)...).SingleLine().MinWidth(0).Shrink(1)
			ui.Spacer(c)
			br := it.branch
			if detail := branchDetail(br); it.header == "" && it.create == "" && !it.newPrompt && detail != "" {
				ui.Text(c, detail).FontSize(theme.FontSmall).TextColor(p.Text3).SingleLine().MinWidth(0).Shrink(1)
			}
			if br.Current {
				ui.Text(c, locales.OmniCurrent()).FontSize(theme.FontSmall).TextColor(p.AccentText).SingleLine().
					Shrink(0)
			}
		})
		if r.RowClicked() {
			w.chooseBranch(it)
		}
	})
}

// branchDetail is what a branch's row tells beside its name: how far it
// is from its upstream.
func branchDetail(br gitx.Branch) string {
	if br.Remote || br.Upstream == "" || br.Ahead == 0 && br.Behind == 0 {
		return ""
	}
	return locales.GitAheadBehind(br.Ahead, br.Behind)
}
