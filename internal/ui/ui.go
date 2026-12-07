// Package ui is teabag's terminal interface, built on Bubble Tea v2.
package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/list"
	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"teabag/internal/apps"
	"teabag/internal/config"
	"teabag/internal/desktop"
	"teabag/internal/xdg"
)

// StartMode picks the first screen.
type StartMode int

const (
	StartBrowse StartMode = iota // pick an AppImage to install
	StartFile                    // install Options.File
	StartManage                  // manage installed entries
)

// Options configures the program.
type Options struct {
	Start      StartMode
	File       string
	StartDir   string // where the AppImage browser opens
	ConfigPath string
	Config     config.Config
	HaveConfig bool // false triggers first-time setup before installing
	Manager    *apps.Manager
}

type screen int

const (
	scrBrowse screen = iota
	scrSetup
	scrForm
	scrPick
	scrReview
	scrWorking
	scrDone
	scrManage
	scrConfirm
)

type applyMsg struct {
	app apps.App
	err error
}

type removeMsg struct {
	app apps.App
	res apps.RemoveResult
	err error
}

type cleanupMsg struct {
	n   int
	err error
}

// Model is the root Bubble Tea model.
type Model struct {
	opts   Options
	mgr    *apps.Manager
	scr    screen
	w, h   int
	isDark bool
	th     theme
	init   tea.Cmd

	browse      browser
	browseReady bool
	pick        browser
	pickReady   bool
	pickField   string

	setup    textinput.Model
	setupErr string

	form     form
	appImage string    // install: the chosen AppImage
	editing  *apps.App // edit: the entry being edited
	plan     *apps.Plan
	applyErr string
	result   apps.App

	manage      list.Model
	manageReady bool
	inManager   bool // flows return to the manager when done
	leftovers   []string
	status      string

	confirm *apps.App
	spin    spinner.Model
	working string

	// Summary is printed by main after the program exits.
	Summary string
}

// New builds the model for the given options.
func New(opts Options) Model {
	m := Model{
		opts:   opts,
		mgr:    opts.Manager,
		isDark: true,
		th:     newTheme(true),
		spin:   spinner.New(spinner.WithSpinner(spinner.Dot)),
	}
	switch opts.Start {
	case StartManage:
		m.openManage()
	case StartFile:
		m.init = m.startInstall(opts.File)
	default:
		m.openBrowse()
	}
	return m
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(tea.RequestBackgroundColor, m.init)
}

func (m *Model) openBrowse() {
	if !m.browseReady {
		dir := m.opts.StartDir
		if dir == "" {
			dir, _ = os.Getwd()
		}
		m.browse = newBrowser(pickAppImage, dir, m.isDark)
		m.browseReady = true
		m.resize()
	}
	m.scr = scrBrowse
}

func (m *Model) startInstall(path string) tea.Cmd {
	abs, err := xdg.ExpandPath(path)
	if err != nil {
		abs = path
	}
	m.appImage, m.editing = abs, nil
	if !m.opts.HaveConfig {
		m.setup = textinput.New()
		m.setup.Prompt = "› "
		m.setup.SetStyles(textinput.DefaultStyles(m.isDark))
		m.setup.SetValue(xdg.Tilde(config.DefaultAppImageDir()))
		m.setup.CursorEnd()
		m.setupErr = ""
		m.scr = scrSetup
		m.resize()
		return m.setup.Focus()
	}
	return m.openInstallForm()
}

func (m *Model) openInstallForm() tea.Cmd {
	m.form = form{
		title: "Install " + filepath.Base(m.appImage),
		fields: []field{
			newField("name", "Name", "e.g. Obsidian", "Shown in your launcher (required)", desktop.GuessName(m.appImage), m.isDark),
			newField("comment", "Description", "optional", "A short description some launchers show under the name", "", m.isDark),
			newField("icon", "Icon", "optional: image path or icon theme name", "ctrl+o: browse for an image · it's copied so the original can be deleted", "", m.isDark),
			newField("categories", "Categories", "Utility", categoriesHint, "Utility;", m.isDark),
		},
	}
	m.scr = scrForm
	m.resize()
	return m.form.focusField(0)
}

const categoriesHint = "Semicolon-separated. Main ones: " +
	"AudioVideo Development Education Game Graphics Network Office Science Settings System Utility"

func (m *Model) openEditForm(a apps.App) tea.Cmd {
	m.editing = &a
	cats := ""
	if len(a.Categories) > 0 {
		cats = strings.Join(a.Categories, ";") + ";"
	}
	m.form = form{
		title: "Edit " + a.Name,
		fields: []field{
			newField("name", "Name", "e.g. Obsidian", "Shown in your launcher (required)", a.Name, m.isDark),
			newField("comment", "Description", "optional", "A short description some launchers show under the name", a.Comment, m.isDark),
			newField("icon", "Icon", "optional: image path or icon theme name", "ctrl+o: browse for an image", a.Icon, m.isDark),
			newField("categories", "Categories", "Utility", categoriesHint, cats, m.isDark),
			newField("appimage", "AppImage", "path to the AppImage", "ctrl+o: pick a different AppImage, e.g. a newer version", a.AppImage, m.isDark),
		},
	}
	m.scr = scrForm
	m.resize()
	if a.Missing {
		cmd, _ := m.form.setErr("appimage", "This AppImage is missing, so GNOME hides the entry. Pick the current file with ctrl+o.")
		return cmd
	}
	return m.form.focusField(0)
}

func (m *Model) openManage() {
	if !m.manageReady {
		m.manage = newList(true, m.isDark)
		m.manage.Title = "Installed with teabag"
		m.manage.SetStatusBarItemName("app", "apps")
		m.manage.AdditionalShortHelpKeys = func() []key.Binding {
			return []key.Binding{
				binding("enter", "edit", "enter"),
				binding("x", "remove", "x"),
				binding("i", "install", "i"),
				binding("q", "quit", "q"),
			}
		}
		m.manageReady = true
	}
	entries, err := m.mgr.List()
	if err != nil {
		m.status = "Couldn't read entries: " + err.Error()
	}
	items := make([]list.Item, len(entries))
	for i, a := range entries {
		items[i] = appItem{a}
	}
	// Reload unfiltered (a stale filter wouldn't be re-applied to new items)
	// and keep the same app selected; edits never change an app's ID.
	keep := ""
	if it, ok := m.manage.SelectedItem().(appItem); ok {
		keep = it.app.ID
	}
	sel := m.manage.GlobalIndex()
	m.manage.ResetFilter()
	m.manage.SetItems(items)
	sel = min(sel, max(0, len(items)-1))
	for i, a := range entries {
		if a.ID == keep {
			sel = i
		}
	}
	m.manage.Select(sel)
	m.leftovers = m.mgr.Leftovers()
	m.editing, m.confirm, m.inManager = nil, nil, true
	m.scr = scrManage
	m.resize()
}

func (m *Model) setDark(isDark bool) {
	m.isDark = isDark
	m.th = newTheme(isDark)
	if m.browseReady {
		styleList(&m.browse.list, false, isDark)
	}
	if m.pickReady {
		styleList(&m.pick.list, false, isDark)
	}
	if m.manageReady {
		styleList(&m.manage, true, isDark)
	}
	m.form.setDark(isDark)
	m.setup.SetStyles(textinput.DefaultStyles(isDark))
}

const headerLines = 2

func (m *Model) resize() {
	if m.w == 0 {
		return
	}
	h := max(4, m.h-headerLines)
	if m.browseReady {
		m.browse.setSize(m.w, h)
	}
	if m.pickReady {
		m.pick.setSize(m.w, h)
	}
	if m.manageReady {
		extra := 0
		if m.status != "" {
			extra++
		}
		if len(m.leftovers) > 0 {
			extra++
		}
		m.manage.SetSize(m.w, max(4, h-extra))
	}
	m.form.setSize(m.w)
	m.setup.SetWidth(max(10, m.w-6))
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		m.resize()
		return m, nil
	case tea.BackgroundColorMsg:
		m.setDark(msg.IsDark())
		return m, nil
	case spinner.TickMsg:
		if m.scr != scrWorking {
			return m, nil
		}
		var cmd tea.Cmd
		m.spin, cmd = m.spin.Update(msg)
		return m, cmd
	case applyMsg:
		if msg.err != nil {
			m.applyErr = msg.err.Error()
			m.scr = scrReview
			return m, nil
		}
		m.result = msg.app
		m.scr = scrDone
		verb := "Installed"
		if m.editing != nil {
			verb = "Updated"
		}
		m.Summary = fmt.Sprintf("%s %s → %s", verb, msg.app.Name, xdg.Tilde(msg.app.EntryPath))
		return m, nil
	case removeMsg:
		m.openManage()
		if msg.err != nil {
			m.status = "✗ " + msg.err.Error()
		} else {
			m.status = fmt.Sprintf("Removed %s from your launcher", msg.app.Name)
			if msg.res.DeletedAppImage {
				m.status += " and deleted its AppImage"
			}
			if msg.res.Masked {
				m.status += " (old system copy hidden; press c to delete it)"
			}
		}
		m.resize()
		return m, nil
	case cleanupMsg:
		if msg.err == nil {
			m.mgr.FinishCleanup()
		}
		m.openManage()
		if msg.err != nil {
			m.status = "✗ Cleanup didn't run: " + msg.err.Error()
		} else {
			m.status = fmt.Sprintf("Deleted %d old system entr%s", msg.n, plural(msg.n, "y", "ies"))
		}
		m.resize()
		return m, nil
	}

	switch m.scr {
	case scrBrowse:
		return m.updateBrowse(msg)
	case scrPick:
		return m.updatePick(msg)
	case scrSetup:
		return m.updateSetup(msg)
	case scrForm:
		return m.updateForm(msg)
	case scrReview:
		return m.updateReview(msg)
	case scrDone:
		return m.updateDone(msg)
	case scrManage:
		return m.updateManage(msg)
	case scrConfirm:
		return m.updateConfirm(msg)
	case scrWorking:
		if k, ok := msg.(tea.KeyPressMsg); ok && k.String() == "ctrl+c" {
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m Model) updateBrowse(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	var res browseResult
	var path string
	m.browse, cmd, res, path = m.browse.update(msg)
	switch res {
	case browseChosen:
		return m, m.startInstall(path)
	case browseCancel:
		if m.inManager {
			m.openManage()
			return m, nil
		}
		return m, tea.Quit
	case browseQuit:
		return m, tea.Quit
	case browseSwitch:
		m.openManage()
		return m, nil
	}
	return m, cmd
}

func (m Model) updatePick(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	var res browseResult
	var path string
	m.pick, cmd, res, path = m.pick.update(msg)
	switch res {
	case browseChosen:
		m.form.setValue(m.pickField, path)
		m.scr = scrForm
		return m, m.form.focusField(m.form.index(m.pickField))
	case browseCancel:
		m.scr = scrForm
		return m, nil
	case browseQuit:
		return m, tea.Quit
	}
	return m, cmd
}

func (m Model) updateSetup(msg tea.Msg) (tea.Model, tea.Cmd) {
	if k, ok := msg.(tea.KeyPressMsg); ok {
		switch k.String() {
		case "ctrl+c":
			return m, tea.Quit
		case "esc":
			if m.browseReady {
				m.scr = scrBrowse
				return m, nil
			}
			return m, tea.Quit
		case "enter":
			v := strings.TrimSpace(m.setup.Value())
			if v == "" {
				v = config.DefaultAppImageDir()
			}
			dir, err := xdg.ExpandPath(v)
			if err == nil {
				err = os.MkdirAll(dir, 0o755)
			}
			if err == nil {
				err = config.Save(m.opts.ConfigPath, config.Config{AppImageDir: dir})
			}
			if err != nil {
				m.setupErr = err.Error()
				return m, nil
			}
			m.opts.HaveConfig = true
			m.opts.Config.AppImageDir = dir
			m.mgr.AppImageDir = dir
			return m, m.openInstallForm()
		}
	}
	before := m.setup.Value()
	var cmd tea.Cmd
	m.setup, cmd = m.setup.Update(msg)
	if m.setup.Value() != before {
		m.setupErr = ""
	}
	return m, cmd
}

func (m Model) updateForm(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	var res formResult
	m.form, cmd, res = m.form.update(msg)
	switch res {
	case formQuit:
		return m, tea.Quit
	case formCancel:
		if m.inManager {
			m.openManage()
			return m, nil
		}
		if m.browseReady {
			m.scr = scrBrowse
			return m, nil
		}
		return m, tea.Quit
	case formBrowse:
		m.pickField = m.form.focusedKey()
		mode, dir := pickIcon, xdg.Home()
		if m.pickField == "appimage" {
			mode, dir = pickAppImage, m.mgr.AppImageDir
		}
		if cur, err := xdg.ExpandPath(m.form.value(m.pickField)); err == nil && m.form.value(m.pickField) != "" {
			if fi, err := os.Stat(cur); err == nil && fi.IsDir() {
				dir = cur
			} else if fi, err := os.Stat(filepath.Dir(cur)); err == nil && fi.IsDir() {
				dir = filepath.Dir(cur)
			}
		}
		if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
			dir = xdg.Home()
		}
		m.pick = newBrowser(mode, dir, m.isDark)
		m.pickReady = true
		m.pick.list.AdditionalShortHelpKeys = func() []key.Binding {
			return []key.Binding{binding("enter", "select", "enter"), binding("⌫", "parent dir", "backspace"), binding("esc", "back", "esc")}
		}
		m.scr = scrPick
		m.resize()
		return m, nil
	case formSubmit:
		return m.submitForm()
	}
	return m, cmd
}

func (m Model) submitForm() (tea.Model, tea.Cmd) {
	appImage := m.appImage
	if m.editing != nil {
		appImage = m.form.value("appimage")
	}
	plan, err := m.mgr.Plan(apps.Request{
		Name:       m.form.value("name"),
		Comment:    m.form.value("comment"),
		Icon:       m.form.value("icon"),
		Categories: m.form.value("categories"),
		AppImage:   appImage,
		Edit:       m.editing,
	})
	var fe *apps.FieldError
	if errors.As(err, &fe) {
		if cmd, ok := m.form.setErr(fe.Field, fe.Msg); ok {
			return m, cmd
		}
		m.form.err = fe.Msg
		return m, nil
	}
	if err != nil {
		m.form.err = err.Error()
		return m, nil
	}
	m.plan, m.applyErr = plan, ""
	m.scr = scrReview
	return m, nil
}

func (m Model) updateReview(msg tea.Msg) (tea.Model, tea.Cmd) {
	k, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	switch k.String() {
	case "ctrl+c":
		return m, tea.Quit
	case "esc", "backspace", "n":
		m.scr = scrForm
		return m, m.form.focusField(m.form.focus)
	case "enter", "y":
		m.scr = scrWorking
		m.working = "Installing…"
		if m.editing != nil {
			m.working = "Saving…"
		}
		mgr, plan := m.mgr, m.plan
		return m, tea.Batch(m.spin.Tick, func() tea.Msg {
			a, err := mgr.Apply(plan)
			return applyMsg{a, err}
		})
	}
	return m, nil
}

func (m Model) updateDone(msg tea.Msg) (tea.Model, tea.Cmd) {
	k, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	switch k.String() {
	case "ctrl+c", "q":
		return m, tea.Quit
	case "m":
		m.openManage()
		return m, nil
	case "enter", "esc":
		if m.inManager {
			m.openManage()
			m.status = m.Summary
			m.resize()
			return m, nil
		}
		return m, tea.Quit
	}
	return m, nil
}

func (m Model) updateManage(msg tea.Msg) (tea.Model, tea.Cmd) {
	if k, ok := msg.(tea.KeyPressMsg); ok {
		if k.String() == "ctrl+c" {
			return m, tea.Quit
		}
		if m.manage.FilterState() != list.Filtering {
			sel, hasSel := m.manage.SelectedItem().(appItem)
			switch k.String() {
			case "enter", "e":
				if hasSel {
					m.status = ""
					return m, m.openEditForm(sel.app)
				}
				return m, nil
			case "x", "d", "delete":
				if hasSel {
					a := sel.app
					m.confirm = &a
					m.scr = scrConfirm
				}
				return m, nil
			case "i", "n", "tab":
				m.status = ""
				m.openBrowse()
				return m, nil
			case "c":
				if len(m.leftovers) == 0 {
					return m, nil
				}
				files := m.leftovers
				return m, tea.ExecProcess(m.mgr.CleanupCommand(files), func(err error) tea.Msg {
					return cleanupMsg{len(files), err}
				})
			case "r":
				m.openManage()
				return m, nil
			case "q":
				return m, tea.Quit
			case "esc":
				if m.manage.FilterState() == list.FilterApplied {
					m.manage.ResetFilter()
					return m, nil
				}
				return m, tea.Quit
			}
		}
	}
	var cmd tea.Cmd
	m.manage, cmd = m.manage.Update(msg)
	return m, cmd
}

func (m Model) updateConfirm(msg tea.Msg) (tea.Model, tea.Cmd) {
	k, ok := msg.(tea.KeyPressMsg)
	if !ok || m.confirm == nil {
		return m, nil
	}
	a, mgr := *m.confirm, m.mgr
	remove := func(deleteAppImage bool) tea.Cmd {
		return func() tea.Msg {
			res, err := mgr.Remove(a, deleteAppImage)
			return removeMsg{a, res, err}
		}
	}
	switch k.String() {
	case "ctrl+c":
		return m, tea.Quit
	case "y":
		return m, remove(false)
	case "a":
		if !a.Missing {
			return m, remove(true)
		}
	case "n", "esc", "q":
		m.openManage()
		return m, nil
	}
	return m, nil
}

type appItem struct{ app apps.App }

func (i appItem) FilterValue() string { return i.app.Name }
func (i appItem) Title() string {
	t := i.app.Name
	if i.app.Missing {
		t += "  ⚠ AppImage missing (hidden in GNOME)"
	}
	return t
}
func (i appItem) Description() string {
	parts := []string{i.app.ID, xdg.Tilde(i.app.AppImage)}
	switch {
	case i.app.Kind == apps.Legacy:
		parts = append(parts, "old entry in "+filepath.Dir(i.app.EntryPath))
	case len(i.app.SystemCopies) > 0:
		parts = append(parts, "replaces an old copy in "+filepath.Dir(i.app.SystemCopies[0]))
	}
	return strings.Join(parts, " · ")
}

func (m Model) View() tea.View {
	t := m.th
	header := t.title.Render("teabag") + t.subtle.Render(" · AppImage installer") + "\n\n"
	var body string
	switch m.scr {
	case scrBrowse:
		body = m.browse.view(t)
	case scrPick:
		body = m.pick.view(t)
	case scrSetup:
		body = t.label.Render("First-time setup") + "\n\n" +
			"Where should teabag keep your AppImages?\n  " + m.setup.View() + "\n"
		if m.setupErr != "" {
			body += "  " + t.bad.Render("✗ "+m.setupErr) + "\n"
		}
		body += "\n" + t.subtle.Render("enter: save · esc: back · saved to "+xdg.Tilde(m.opts.ConfigPath))
	case scrForm:
		body = m.form.view(t)
	case scrReview:
		body = m.reviewView()
	case scrWorking:
		body = m.spin.View() + " " + m.working
	case scrDone:
		body = m.doneView()
	case scrManage:
		body = m.manage.View()
		if m.status != "" {
			body += "\n" + t.warn.Render(m.status)
		}
		if n := len(m.leftovers); n > 0 {
			body += "\n" + t.subtle.Render(fmt.Sprintf("c: delete %d old system entr%s from /usr/share/applications (asks for your password)", n, plural(n, "y", "ies")))
		}
	case scrConfirm:
		body = m.confirmView()
	}
	v := tea.NewView(header + body)
	v.AltScreen = true
	v.WindowTitle = "teabag"
	return v
}

func (m Model) reviewView() string {
	t, p := m.th, m.plan
	var b strings.Builder
	title := "Review install"
	if m.editing != nil {
		title = "Review changes"
	}
	b.WriteString(t.label.Render(title) + "\n\n")
	row := func(k, v string) { b.WriteString(fmt.Sprintf("  %-13s %s\n", k, v)) }
	row("Name", p.App.Name)
	if p.App.Comment != "" {
		row("Description", p.App.Comment)
	}
	row("Categories", strings.Join(p.App.Categories, ";")+";")
	if p.MoveFrom != "" {
		row("AppImage", xdg.Tilde(p.MoveFrom)+" → "+xdg.Tilde(p.App.AppImage))
	} else {
		row("AppImage", xdg.Tilde(p.App.AppImage))
	}
	switch {
	case p.IconFrom != "":
		row("Icon", xdg.Tilde(p.IconFrom)+" (copied)")
	case p.App.Icon != "":
		row("Icon", xdg.Tilde(p.App.Icon))
	default:
		row("Icon", t.subtle.Render("none"))
	}
	row("Entry", xdg.Tilde(p.App.EntryPath))
	if len(p.Notes) > 0 {
		b.WriteString("\n")
		for _, n := range p.Notes {
			b.WriteString("  " + t.subtle.Render("• "+n) + "\n")
		}
	}
	if len(p.Warnings) > 0 {
		b.WriteString("\n")
		for _, w := range p.Warnings {
			b.WriteString("  " + t.warn.Render("⚠ "+w) + "\n")
		}
	}
	if m.applyErr != "" {
		b.WriteString("\n  " + t.bad.Render("✗ "+m.applyErr) + "\n")
	}
	verb := "install"
	if m.editing != nil {
		verb = "save"
	}
	if len(p.Warnings) > 0 {
		verb += " anyway"
	}
	b.WriteString("\n" + t.subtle.Render("enter: "+verb+" · esc: back to the form"))
	return b.String()
}

func (m Model) doneView() string {
	t, a := m.th, m.result
	var b strings.Builder
	verb := "Installed"
	if m.editing != nil {
		verb = "Saved"
	}
	b.WriteString(t.ok.Render("✓ "+verb+" "+a.Name) + "\n\n")
	b.WriteString("It shows up in GNOME and Vicinae within a few seconds; no logout needed.\n\n")
	b.WriteString(fmt.Sprintf("  %-13s %s\n", "Entry", xdg.Tilde(a.EntryPath)))
	b.WriteString(fmt.Sprintf("  %-13s %s\n", "AppImage", xdg.Tilde(a.AppImage)))
	if m.plan != nil {
		for _, n := range m.plan.Notes {
			b.WriteString("\n  " + t.subtle.Render("• "+n))
		}
	}
	b.WriteString("\n\n")
	if m.inManager {
		b.WriteString(t.subtle.Render("enter: back to the list · q: quit"))
	} else {
		b.WriteString(t.subtle.Render("enter: quit · m: manage installed apps"))
	}
	return b.String()
}

func (m Model) confirmView() string {
	t, a := m.th, m.confirm
	var b strings.Builder
	b.WriteString(t.label.Render("Remove "+a.Name+"?") + "\n\n")
	if len(a.SystemCopies) > 0 {
		b.WriteString("Its old entry in " + filepath.Dir(a.SystemCopies[0]) + " needs root to delete, so teabag hides it\n" +
			"for your user instead (no password needed). Press c in the list afterwards to delete it for good.\n\n")
	}
	b.WriteString("  y   remove it from the launcher\n")
	if !a.Missing {
		b.WriteString("  a   remove it and delete " + xdg.Tilde(a.AppImage) + "\n")
	}
	b.WriteString("  n   cancel\n")
	return b.String()
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
