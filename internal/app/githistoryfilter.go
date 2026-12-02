package app

import (
	"context"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/Licoy/huncrow/internal/gitx"
	"github.com/Licoy/huncrow/internal/icons"
	"github.com/Licoy/huncrow/internal/theme"
	"github.com/Licoy/huncrow/locales"
)

type historyFilterDialog struct {
	open                         bool
	filter                       gitx.LogFilter
	branches, authors            string
	branchChoices, authorChoices []string
	generation                   uint64
}

func historyRowsFiltered(f gitx.LogFilter) bool {
	return f.Query != "" || len(f.Authors) != 0 || f.NoMerges || f.FirstParent
}

func historyFilterActive(f gitx.LogFilter) bool {
	return historyRowsFiltered(f) || len(f.Branches) != 0 || f.DateOrder
}

func (w *Workbench) openHistoryFilters() {
	f := w.git.historyFilter
	d := &w.git.filterDialog
	gen := d.generation + 1
	*d = historyFilterDialog{open: true, filter: f, generation: gen,
		branches: strings.Join(f.Branches, "\n"), authors: strings.Join(f.Authors, "\n")}
	for _, cm := range w.git.history {
		d.authorChoices = append(d.authorChoices, cm.Author)
	}
	gitReadUI(w, func(ctx context.Context, r *gitx.Repo) ([]gitx.Branch, error) { return r.Branches(ctx) }, func(branches []gitx.Branch) {
		if !d.open || d.generation != gen {
			return
		}
		for _, b := range branches {
			d.branchChoices = append(d.branchChoices, b.Name)
		}
	})
}

func historyFilterLines(value string) []string {
	var lines []string
	for line := range strings.SplitSeq(value, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func (w *Workbench) reloadHistorySelection() {
	g := &w.git
	g.history, g.historyGraph, g.graphRows = nil, nil, nil
	g.expandedHash, g.historyErr, g.detailErr = "", "", ""
	g.historyMore, g.historyLoaded, g.detailLoading = false, false, false
	g.detailGen++
	g.logSelection.Clear()
	g.historyList.ScrollTo(0, ui.Start)
	w.loadGitHistory(true)
}

func (w *Workbench) setHistoryFilter(f gitx.LogFilter) {
	g := &w.git
	g.historyFilter = f
	g.filterDialog.open, g.graphCollapsed = false, false
	w.reloadHistorySelection()
}

func (w *Workbench) historyFiltersDialog(c *ui.Context, p *theme.Palette) {
	d := &w.git.filterDialog
	if !d.open {
		return
	}
	ui.DialogBase(c.Key("git-history-filters"), &d.open, func(backdrop, panel ui.Element) {
		backdrop.Background(p.Shadow.Alpha(theme.ScrimAlpha))
		theme.ShadowDialog.On(panel, p).Width(theme.DialogWidth).Padding(theme.Space16).Gap(theme.Space6).
			Radius(theme.RadiusXL).Background(p.Elev).Border(theme.Hairline, p.Line).AlignItems(ui.Stretch).
			Label(locales.GitHistoryFilters())
		panel.Children(func() {
			ui.Text(c, locales.GitHistoryFilters()).FontSize(theme.FontTitle).FontWeight(theme.WeightSemibold).TextColor(p.Text)
			q := ui.TextInputBase(c.Key("query"), &d.filter.Query).AutoFocus()
			styleHistoryField(q, p, locales.GitHistoryQuery())
			q.Height(theme.ButtonHeight)
			ui.Row(c).Gap(theme.Space12).Children(func() {
				ui.Checkbox(c.Key("regex"), &d.filter.Regex, locales.SearchRegex()).Cursor(ui.CursorPointer)
				ui.Checkbox(c.Key("case"), &d.filter.CaseSensitive, locales.SearchMatchCase()).Cursor(ui.CursorPointer)
			})
			invalid := d.filter.ValidateQuery() != nil
			if invalid {
				ui.Text(c, locales.SearchInvalidRegex()).FontSize(theme.FontCaption).TextColor(p.Deleted)
			}
			for _, field := range []struct {
				key, label string
				value      *string
				choices    []string
			}{
				{"branches", locales.GitHistoryBranchLines(), &d.branches, d.branchChoices},
				{"authors", locales.GitHistoryAuthorLines(), &d.authors, d.authorChoices},
			} {
				ui.Row(c).Gap(theme.Space4).Children(func() {
					ui.Text(c, field.label).Grow(1).FontSize(theme.FontCaption).TextColor(p.Text2)
					b := IconButton{Icon: icons.More, Label: field.label}.Build(c.Key(field.key + "-choices"))
					w.popupMenu(c, p, b, popupMenuOptions{ID: "filter-choices-" + field.key, At: ui.AnchorBottomEnd, Self: ui.AnchorTopEnd}, func() []menuEntry {
						selected := historyFilterLines(*field.value)
						choices := slices.Concat(selected, field.choices)
						slices.Sort(choices)
						var entries []menuEntry
						for _, choice := range slices.Compact(choices) {
							if choice == "" {
								continue
							}
							entries = append(entries, menuEntry{Label: choice, Checked: slices.Contains(selected, choice), Do: func() {
								values := historyFilterLines(*field.value)
								if slices.Contains(values, choice) {
									values = slices.DeleteFunc(values, func(v string) bool { return v == choice })
								} else {
									values = append(values, choice)
								}
								*field.value = strings.Join(values, "\n")
							}})
						}
						return entries
					})
				})
				in := ui.TextAreaBase(c.Key(field.key), field.value)
				styleHistoryField(in, p, field.label)
				in.Height(theme.CommitBoxMin)
			}
			for _, field := range []struct {
				key, label string
				value      *bool
			}{
				{"date-order", locales.GitHistoryDateOrder(), &d.filter.DateOrder},
				{"first-parent", locales.GitHistoryFirstParent(), &d.filter.FirstParent},
				{"no-merges", locales.GitHistoryNoMerges(), &d.filter.NoMerges},
			} {
				ui.Checkbox(c.Key(field.key), field.value, field.label).Cursor(ui.CursorPointer)
			}
			apply := func() {
				f := d.filter
				f.Query = strings.TrimSpace(f.Query)
				f.Branches, f.Authors = historyFilterLines(d.branches), historyFilterLines(d.authors)
				w.setHistoryFilter(f)
			}
			ui.Row(c).Gap(theme.Space6).Children(func() {
				IconButton{Icon: icons.Clear, Label: locales.GitHistoryClear()}.Build(c.Key("clear")).
					OnClick(func() { w.setHistoryFilter(gitx.LogFilter{}) })
				ui.Spacer(c)
				textButton(c.Key("cancel"), p, locales.ActionCancel(), buttonNormal).OnClick(func() { d.open = false })
				setButtonDisabled(textButton(c.Key("apply"), p, locales.GitHistoryApply(), buttonPrimary), invalid).
					OnClick(apply)
			})
			if q.Submitted() && !invalid {
				apply()
			}
		})
	})
}

func styleHistoryField(in ui.Element, p *theme.Palette, label string) {
	in.Padding(theme.Space6).Radius(theme.RadiusM).Border(theme.Hairline, p.Line).
		Background(p.Base).TextColor(p.Text).FontSize(theme.FontUI).Placeholder(label).PlaceholderColor(p.Text3).Label(label)
	if in.Focused() {
		in.BorderColor(p.Accent)
	}
}
