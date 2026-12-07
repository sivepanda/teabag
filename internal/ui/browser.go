package ui

import (
	"os"
	"path/filepath"
	"strings"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"

	"teabag/internal/apps"
	"teabag/internal/xdg"
)

type browseMode int

const (
	pickAppImage browseMode = iota
	pickIcon
)

type fileItem struct {
	name, path string
	dir        bool
	mode       browseMode
}

func (f fileItem) FilterValue() string { return f.name }
func (f fileItem) Description() string { return "" }
func (f fileItem) Title() string {
	switch {
	case f.name == "..":
		return "↩ .."
	case f.dir:
		return "📁 " + f.name + "/"
	case f.mode == pickIcon:
		return "🖼  " + f.name
	default:
		return "📦 " + f.name
	}
}

type browseResult int

const (
	browseNone browseResult = iota
	browseChosen
	browseCancel
	browseQuit
	browseSwitch
)

// browser is a directory browser that shows folders plus AppImages or images,
// with fuzzy filtering (/) from the bubbles list.
type browser struct {
	mode       browseMode
	dir        string
	showHidden bool
	list       list.Model
	err        string
}

func newBrowser(mode browseMode, dir string, isDark bool) browser {
	b := browser{mode: mode, dir: dir, list: newList(false, isDark)}
	b.list.SetStatusBarItemName("entry", "entries")
	b.list.AdditionalShortHelpKeys = func() []key.Binding {
		keys := []key.Binding{
			binding("enter", "select", "enter"),
			binding("⌫", "parent dir", "backspace"),
			binding(".", "hidden files", "."),
		}
		if mode == pickAppImage {
			return append(keys, binding("tab", "installed apps", "tab"), binding("q", "quit", "q"))
		}
		return append(keys, binding("esc", "back", "esc"))
	}
	b.load("")
	return b
}

// load reads the current directory. If selectName is set, that entry is
// selected afterwards (used to keep your place when going up a level).
func (b *browser) load(selectName string) tea.Cmd {
	entries, err := os.ReadDir(b.dir)
	b.err = ""
	if err != nil {
		b.err = err.Error()
	}
	var items, dirs []list.Item
	if b.dir != "/" {
		items = append(items, fileItem{name: "..", path: filepath.Dir(b.dir), dir: true, mode: b.mode})
	}
	for _, e := range entries {
		name := e.Name()
		if !b.showHidden && strings.HasPrefix(name, ".") {
			continue
		}
		path := filepath.Join(b.dir, name)
		isDir := e.IsDir()
		if e.Type()&os.ModeSymlink != 0 {
			if fi, err := os.Stat(path); err == nil {
				isDir = fi.IsDir()
			}
		}
		it := fileItem{name: name, path: path, dir: isDir, mode: b.mode}
		switch {
		case isDir:
			dirs = append(dirs, it)
		case b.mode == pickIcon && apps.IsImageFile(name),
			b.mode == pickAppImage && strings.HasSuffix(strings.ToLower(name), ".appimage"):
			items = append(items, it)
		}
	}
	items = append(items, dirs...) // matching files first, then folders
	b.list.ResetFilter()
	cmd := b.list.SetItems(items)
	b.list.Select(0)
	if len(items) > 1 && !items[1].(fileItem).dir {
		b.list.Select(1) // start on the first AppImage/image rather than ".."
	}
	for i, it := range items {
		if selectName != "" && it.(fileItem).name == selectName {
			b.list.Select(i)
		}
	}
	b.list.Title = xdg.Tilde(b.dir)
	return cmd
}

func (b *browser) setSize(w, h int) { b.list.SetSize(w, h) }

func (b browser) update(msg tea.Msg) (browser, tea.Cmd, browseResult, string) {
	k, isKey := msg.(tea.KeyPressMsg)
	if isKey && k.String() == "ctrl+c" {
		return b, nil, browseQuit, ""
	}
	if isKey && b.list.FilterState() == list.Filtering {
		var cmd tea.Cmd
		b.list, cmd = b.list.Update(msg)
		if k.String() == "enter" && len(b.list.VisibleItems()) > 0 {
			// Enter while typing a filter picks the highlighted entry right away.
			nb, cmd2, res, path := b.activate(true)
			return nb, tea.Batch(cmd, cmd2), res, path
		}
		return b, cmd, browseNone, ""
	}
	if isKey {
		switch k.String() {
		case "enter":
			return b.activate(true)
		case "right", "l":
			return b.activate(false)
		case "backspace", "left", "h":
			if b.dir != "/" {
				from := filepath.Base(b.dir)
				b.dir = filepath.Dir(b.dir)
				return b, b.load(from), browseNone, ""
			}
			return b, nil, browseNone, ""
		case ".":
			b.showHidden = !b.showHidden
			return b, b.load(""), browseNone, ""
		case "~":
			b.dir = xdg.Home()
			return b, b.load(""), browseNone, ""
		case "tab":
			if b.mode == pickAppImage {
				return b, nil, browseSwitch, ""
			}
		case "q":
			return b, nil, browseCancel, ""
		case "esc":
			if b.list.FilterState() == list.FilterApplied {
				b.list.ResetFilter()
				return b, nil, browseNone, ""
			}
			return b, nil, browseCancel, ""
		}
	}
	var cmd tea.Cmd
	b.list, cmd = b.list.Update(msg)
	return b, cmd, browseNone, ""
}

// activate opens the selected folder, or chooses the selected file if
// allowFile is set.
func (b browser) activate(allowFile bool) (browser, tea.Cmd, browseResult, string) {
	it, ok := b.list.SelectedItem().(fileItem)
	if !ok {
		return b, nil, browseNone, ""
	}
	if it.dir {
		from := ""
		if it.name == ".." {
			from = filepath.Base(b.dir)
		}
		b.dir = it.path
		return b, b.load(from), browseNone, ""
	}
	if !allowFile {
		return b, nil, browseNone, ""
	}
	return b, nil, browseChosen, it.path
}

func (b browser) view(t theme) string {
	s := b.list.View()
	if b.err != "" {
		s += "\n" + t.bad.Render("✗ "+b.err)
	}
	return s
}
