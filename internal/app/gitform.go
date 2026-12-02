package app

import (
	"github.com/Licoy/huncrow/internal/theme"
	"github.com/Licoy/huncrow/locales"
	"github.com/egoist/mygo/ui"
	"strconv"
	"strings"
)

type gitField struct {
	choices                    []string
	display                    func(string) string
	label, value               string
	optional, multiline, check bool
}
type gitForm struct {
	title, hint, accept string
	fields              []gitField
	danger              bool
	open                bool
	submit              func([]string)
}

func (w *Workbench) askGitForm(f gitForm) {
	repo, gen, submit := w.git.repo, w.git.gen, f.submit
	f.submit = func(values []string) {
		if w.git.repo == repo && w.git.gen == gen {
			submit(values)
		}
	}
	f.open = true
	w.gitForm = &f
}
func (w *Workbench) gitFormView(c *ui.Context, p *theme.Palette) {
	f := w.gitForm
	if f == nil || !f.open {
		return
	}
	ui.DialogBase(c.Key("git-form"), &f.open, func(bg, panel ui.Element) {
		bg.Background(p.Shadow.Alpha(theme.ScrimAlpha))
		theme.ShadowDialog.On(panel, p).Width(theme.SetupDialogWidth).MaxWidthPercent(theme.SetupDialogMaxWidthPercent).Padding(theme.Space16).Gap(theme.Space8).Radius(theme.RadiusXL).Background(p.Elev).Border(theme.Hairline, p.Line).AlignItems(ui.Stretch).Label(f.title)
		panel.Children(func() {
			ui.Text(c, f.title).FontSize(theme.FontTitle).FontWeight(theme.WeightSemibold).TextColor(p.Text)
			if f.hint != "" {
				ui.Scroll(c.Key("git-form-hint")).MaxHeight(theme.DialogListMax).Children(func() { ui.Text(c, f.hint).FontSize(theme.FontUI).TextColor(p.Text2) })
			}
			valid := true
			for i := range f.fields {
				field := &f.fields[i]
				if field.check {
					yes := field.value == "true"
					box := ui.Checkbox(c.Key("check-"+strconv.Itoa(i)), &yes, field.label).Cursor(ui.CursorPointer)
					if i == 0 && !f.danger {
						box.AutoFocus()
					}
					if box.Changed() {
						field.value = strconv.FormatBool(yes)
					}
					continue
				}
				ui.Text(c, field.label).FontSize(theme.FontCaption).TextColor(p.Text2)
				rc := c.Key("field-" + strconv.Itoa(i))
				var e ui.Element
				if len(field.choices) > 0 {
					display := field.display
					if display == nil {
						display = func(s string) string { return s }
					}
					e = selectControl(rc, p, field.label+" · "+display(field.value), &field.value, field.choices, display, false)
					if i == 0 && !f.danger {
						e.AutoFocus()
					}
					continue
				}
				if field.multiline {
					e = ui.TextAreaBase(rc, &field.value).Height(theme.CommitBoxMax)
				} else {
					e = ui.TextInputBase(rc, &field.value).Height(theme.ButtonHeight)
				}
				styleHistoryField(e, p, field.label)
				if i == 0 && !f.danger {
					e.AutoFocus()
				}
				valid = valid && (field.optional || strings.TrimSpace(field.value) != "")
			}
			ui.Row(c).Gap(theme.Space6).Children(func() {
				ui.Spacer(c)
				cancel := textButton(c.Key("cancel"), p, locales.ActionCancel(), buttonNormal).OnClick(func() { w.gitForm = nil })
				kind := buttonPrimary
				if f.danger {
					cancel.AutoFocus()
					kind = buttonDanger
				}
				setButtonDisabled(textButton(c.Key("accept"), p, f.accept, kind), !valid).OnClick(func() {
					args := make([]string, len(f.fields))
					for i, field := range f.fields {
						args[i] = field.value
					}
					w.gitForm = nil
					f.submit(args)
				})
			})
		})
	})
}
