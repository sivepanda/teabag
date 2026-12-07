package ui

import (
	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/list"
	"charm.land/lipgloss/v2"
)

type theme struct {
	title, subtle, ok, warn, bad, label, focus, value lipgloss.Style
}

func newTheme(isDark bool) theme {
	ld := lipgloss.LightDark(isDark)
	accent := ld(lipgloss.Color("#6B4FBB"), lipgloss.Color("#B9A2FF"))
	return theme{
		title:  lipgloss.NewStyle().Bold(true).Foreground(accent),
		subtle: lipgloss.NewStyle().Foreground(ld(lipgloss.Color("#767676"), lipgloss.Color("#8A8A8A"))),
		ok:     lipgloss.NewStyle().Bold(true).Foreground(ld(lipgloss.Color("#1A7F37"), lipgloss.Color("#5FD787"))),
		warn:   lipgloss.NewStyle().Foreground(ld(lipgloss.Color("#9A6700"), lipgloss.Color("#E3B341"))),
		bad:    lipgloss.NewStyle().Bold(true).Foreground(ld(lipgloss.Color("#CF222E"), lipgloss.Color("#FF7B72"))),
		label:  lipgloss.NewStyle().Bold(true),
		focus:  lipgloss.NewStyle().Bold(true).Foreground(accent),
		value:  lipgloss.NewStyle(),
	}
}

// newList builds a list with teabag's key bindings and styles.
func newList(showDesc bool, isDark bool) list.Model {
	d := list.NewDefaultDelegate()
	d.ShowDescription = showDesc
	if !showDesc {
		d.SetSpacing(0)
	}
	d.Styles = list.NewDefaultItemStyles(isDark)
	l := list.New(nil, d, 0, 0)
	l.KeyMap = listKeys()
	l.DisableQuitKeybindings()
	l.Styles = list.DefaultStyles(isDark)
	l.Help.Styles = help.DefaultStyles(isDark)
	return l
}

func styleList(l *list.Model, showDesc, isDark bool) {
	d := list.NewDefaultDelegate()
	d.ShowDescription = showDesc
	if !showDesc {
		d.SetSpacing(0)
	}
	d.Styles = list.NewDefaultItemStyles(isDark)
	l.SetDelegate(d)
	l.Styles = list.DefaultStyles(isDark)
	l.Help.Styles = help.DefaultStyles(isDark)
}

// listKeys frees h/l/left/right/d/b/f/u for teabag's own bindings.
func listKeys() list.KeyMap {
	km := list.DefaultKeyMap()
	km.PrevPage = key.NewBinding(key.WithKeys("pgup"), key.WithHelp("pgup", "prev page"))
	km.NextPage = key.NewBinding(key.WithKeys("pgdown"), key.WithHelp("pgdn", "next page"))
	return km
}

func binding(keys, desc string, k ...string) key.Binding {
	return key.NewBinding(key.WithKeys(k...), key.WithHelp(keys, desc))
}
