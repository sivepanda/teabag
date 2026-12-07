package ui

import (
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
)

type field struct {
	key, label, hint string
	input            textinput.Model
	err              string
}

func newField(key, label, placeholder, hint, value string, isDark bool) field {
	ti := textinput.New()
	ti.Prompt = "› "
	ti.Placeholder = placeholder
	ti.SetStyles(textinput.DefaultStyles(isDark))
	ti.SetValue(value)
	ti.CursorEnd()
	return field{key: key, label: label, hint: hint, input: ti}
}

type formResult int

const (
	formNone formResult = iota
	formSubmit
	formCancel
	formQuit
	formBrowse
)

// form is a vertical list of text inputs.
type form struct {
	title  string
	fields []field
	focus  int
	err    string
}

func (f *form) focusField(i int) tea.Cmd {
	for j := range f.fields {
		f.fields[j].input.Blur()
	}
	f.focus = max(0, min(i, len(f.fields)-1))
	return f.fields[f.focus].input.Focus()
}

func (f *form) index(key string) int {
	for i, fl := range f.fields {
		if fl.key == key {
			return i
		}
	}
	return -1
}

func (f *form) value(key string) string {
	if i := f.index(key); i >= 0 {
		return f.fields[i].input.Value()
	}
	return ""
}

func (f *form) setValue(key, v string) {
	if i := f.index(key); i >= 0 {
		f.fields[i].input.SetValue(v)
		f.fields[i].input.CursorEnd()
		f.fields[i].err = ""
	}
}

// setErr shows msg under the field and focuses it. It reports false if the
// form has no such field.
func (f *form) setErr(key, msg string) (tea.Cmd, bool) {
	i := f.index(key)
	if i < 0 {
		return nil, false
	}
	f.fields[i].err = msg
	return f.focusField(i), true
}

func (f *form) setSize(w int) {
	for i := range f.fields {
		f.fields[i].input.SetWidth(max(10, w-6))
	}
}

func (f *form) setDark(isDark bool) {
	for i := range f.fields {
		f.fields[i].input.SetStyles(textinput.DefaultStyles(isDark))
	}
}

func (f form) focusedKey() string { return f.fields[f.focus].key }

func (f form) update(msg tea.Msg) (form, tea.Cmd, formResult) {
	if k, ok := msg.(tea.KeyPressMsg); ok {
		switch k.String() {
		case "ctrl+c":
			return f, nil, formQuit
		case "esc":
			return f, nil, formCancel
		case "enter":
			if f.focus == len(f.fields)-1 {
				return f, nil, formSubmit
			}
			return f, f.focusField(f.focus + 1), formNone
		case "ctrl+s":
			return f, nil, formSubmit
		case "tab", "down":
			return f, f.focusField((f.focus + 1) % len(f.fields)), formNone
		case "shift+tab", "up":
			return f, f.focusField((f.focus + len(f.fields) - 1) % len(f.fields)), formNone
		case "ctrl+o":
			if key := f.focusedKey(); key == "icon" || key == "appimage" {
				return f, nil, formBrowse
			}
		}
	}
	fl := &f.fields[f.focus]
	before := fl.input.Value()
	var cmd tea.Cmd
	fl.input, cmd = fl.input.Update(msg)
	if fl.input.Value() != before {
		fl.err = ""
		f.err = ""
	}
	return f, cmd, formNone
}

func (f form) view(t theme) string {
	var b strings.Builder
	b.WriteString(t.label.Render(f.title) + "\n\n")
	for i, fl := range f.fields {
		label := "  " + fl.label
		if i == f.focus {
			label = t.focus.Render("▸ " + fl.label)
		}
		b.WriteString(label + "\n  " + fl.input.View() + "\n")
		if fl.err != "" {
			b.WriteString("  " + t.bad.Render("✗ "+fl.err) + "\n")
		} else if i == f.focus && fl.hint != "" {
			b.WriteString("  " + t.subtle.Render(fl.hint) + "\n")
		}
		b.WriteString("\n")
	}
	if f.err != "" {
		b.WriteString(t.bad.Render("✗ "+f.err) + "\n\n")
	}
	b.WriteString(t.subtle.Render("enter: next field · tab/↑/↓: move · ctrl+s: review · esc: back"))
	return b.String()
}
