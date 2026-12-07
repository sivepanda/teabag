package ui

import (
	"image/color"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"teabag/internal/apps"
)

func testManager(t *testing.T) (*apps.Manager, string) {
	t.Helper()
	root := t.TempDir()
	m := &apps.Manager{
		DataHome:    filepath.Join(root, "share"),
		DataDirs:    []string{filepath.Join(root, "sys")},
		AppImageDir: filepath.Join(root, "Applications"),
		Privileged:  func(args ...string) *exec.Cmd { return exec.Command("true") },
	}
	return m, root
}

func send(t *testing.T, m tea.Model, msgs ...tea.Msg) Model {
	t.Helper()
	for _, msg := range msgs {
		m, _ = m.Update(msg)
	}
	return m.(Model)
}

func typed(s string) []tea.Msg {
	var out []tea.Msg
	for _, r := range s {
		out = append(out, tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	return out
}

var (
	enter     = tea.KeyPressMsg{Code: tea.KeyEnter}
	backspace = tea.KeyPressMsg{Code: tea.KeyBackspace}
	ctrlU     = tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}
	left      = tea.KeyPressMsg{Code: tea.KeyLeft}
	tab       = tea.KeyPressMsg{Code: tea.KeyTab}
)

// run executes a command (flattening batches) and returns the messages.
func run(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		var out []tea.Msg
		for _, c := range batch {
			out = append(out, run(c)...)
		}
		return out
	}
	return []tea.Msg{msg}
}

func TestInstallFlow(t *testing.T) {
	mgr, root := testManager(t)
	src := filepath.Join(root, "Downloads", "Tool-1.2.3-x86_64.AppImage")
	os.MkdirAll(filepath.Dir(src), 0o755)
	os.WriteFile(src, []byte("\x7fELF\x02\x01\x01\x00AI\x02"), 0o644)
	icon := filepath.Join(root, "Downloads", "My Icon.png")
	os.WriteFile(icon, []byte("png"), 0o644)

	m := send(t, New(Options{Start: StartFile, File: src, HaveConfig: true, Manager: mgr}),
		tea.WindowSizeMsg{Width: 100, Height: 30})
	if m.scr != scrForm || m.form.value("name") != "Tool" {
		t.Fatalf("screen=%v name=%q", m.scr, m.form.value("name"))
	}

	// Arrow keys and unicode backspace edit text instead of inserting key names.
	m = send(t, m, append(append([]tea.Msg{ctrlU}, typed("Café Toolé")...), backspace, left, left)...)
	if got := m.form.value("name"); got != "Café Tool" {
		t.Fatalf("name = %q", got)
	}
	m = send(t, m, enter)
	m = send(t, m, append(typed("Does stuff"), enter)...)

	// Pasting a path keeps it as-is (Bubble Tea v1 wrapped pastes in [brackets]).
	m = send(t, m, tea.PasteMsg{Content: icon})
	if got := m.form.value("icon"); got != icon {
		t.Fatalf("pasted icon = %q", got)
	}
	m = send(t, m, enter, enter) // icon → categories → submit
	if m.scr != scrReview || m.plan == nil || m.plan.App.ID != "café-tool.desktop" {
		t.Fatalf("screen=%v plan=%+v formErr=%q", m.scr, m.plan, m.form.err)
	}
	if !strings.Contains(m.View().Content, "Review install") {
		t.Error("review screen not shown")
	}

	next, cmd := m.Update(enter)
	m = next.(Model)
	if m.scr != scrWorking {
		t.Fatalf("screen = %v", m.scr)
	}
	for _, msg := range run(cmd) {
		if _, ok := msg.(applyMsg); ok {
			m = send(t, m, msg)
		}
	}
	if m.scr != scrDone {
		t.Fatalf("screen = %v, applyErr=%q", m.scr, m.applyErr)
	}
	if _, err := os.Stat(filepath.Join(mgr.AppsDir(), "café-tool.desktop")); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(m.Summary, "Installed Café Tool") {
		t.Errorf("summary = %q", m.Summary)
	}
	_, cmd = m.Update(enter)
	if msgs := run(cmd); len(msgs) != 1 {
		t.Errorf("enter on the done screen should quit, got %v", msgs)
	} else if _, ok := msgs[0].(tea.QuitMsg); !ok {
		t.Errorf("enter on the done screen should quit, got %T", msgs[0])
	}
}

func TestFieldErrorFocusesField(t *testing.T) {
	mgr, root := testManager(t)
	src := filepath.Join(root, "A.AppImage")
	os.WriteFile(src, []byte("x"), 0o755)
	m := send(t, New(Options{Start: StartFile, File: src, HaveConfig: true, Manager: mgr}), tea.WindowSizeMsg{Width: 80, Height: 24})
	m = send(t, m, tab, tab) // to the icon field
	m = send(t, m, append(typed("~/does/not/exist.png"), tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})...)
	if m.scr != scrForm || m.form.focusedKey() != "icon" || !strings.Contains(m.form.fields[2].err, "not found") {
		t.Fatalf("screen=%v focus=%s err=%q", m.scr, m.form.focusedKey(), m.form.fields[2].err)
	}
}

func TestManageRemoveLegacy(t *testing.T) {
	mgr, root := testManager(t)
	img := filepath.Join(mgr.AppImageDir, "Obsidian.AppImage")
	os.MkdirAll(mgr.AppImageDir, 0o755)
	os.WriteFile(img, []byte("x"), 0o755)
	sys := filepath.Join(root, "sys", "applications", "obsidian.desktop")
	os.MkdirAll(filepath.Dir(sys), 0o755)
	os.WriteFile(sys, []byte("[Desktop Entry]\nName=Obsidian\nExec="+img+"\nType=Application\nCategories=Office;\n"), 0o644)

	m := send(t, New(Options{Start: StartManage, HaveConfig: true, Manager: mgr}), tea.WindowSizeMsg{Width: 120, Height: 30})
	if v := m.View().Content; !strings.Contains(v, "Obsidian") || !strings.Contains(v, "old entry in") {
		t.Fatalf("manage view:\n%s", v)
	}
	m = send(t, m, tea.KeyPressMsg{Code: 'x', Text: "x"})
	if m.scr != scrConfirm || !strings.Contains(m.View().Content, "hides it") {
		t.Fatalf("confirm screen:\n%s", m.View().Content)
	}
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
	for _, msg := range run(cmd) {
		m = send(t, m, msg)
	}
	if m.scr != scrManage || !strings.Contains(m.status, "Removed Obsidian") || len(m.leftovers) != 1 {
		t.Fatalf("screen=%v status=%q leftovers=%q", m.scr, m.status, m.leftovers)
	}
	if !strings.Contains(m.View().Content, "c: delete 1 old system entry") {
		t.Errorf("cleanup hint missing:\n%s", m.View().Content)
	}
	if _, err := os.Stat(img); err != nil {
		t.Error("AppImage should be kept")
	}
}

func TestBackgroundColorOnEveryStartScreen(t *testing.T) {
	mgr, root := testManager(t)
	src := filepath.Join(root, "A.AppImage")
	os.WriteFile(src, []byte("x"), 0o755)
	for _, opts := range []Options{
		{Start: StartBrowse, StartDir: root, HaveConfig: true, Manager: mgr},
		{Start: StartFile, File: src, HaveConfig: false, Manager: mgr},
		{Start: StartManage, HaveConfig: true, Manager: mgr},
	} {
		m := send(t, New(opts), tea.WindowSizeMsg{Width: 80, Height: 24},
			tea.BackgroundColorMsg{Color: color.White}, tea.BackgroundColorMsg{Color: color.Black})
		if m.isDark != true || m.View().Content == "" {
			t.Errorf("start %v: isDark=%v", opts.Start, m.isDark)
		}
	}
}

func TestManagerReloadClearsFilterAndKeepsSelection(t *testing.T) {
	mgr, root := testManager(t)
	for _, name := range []string{"Alpha", "Beta Live", "Gamma"} {
		src := filepath.Join(root, name+".AppImage")
		os.WriteFile(src, []byte("x"), 0o755)
		p, err := mgr.Plan(apps.Request{Name: name, AppImage: src})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := mgr.Apply(p); err != nil {
			t.Fatal(err)
		}
	}
	m := send(t, New(Options{Start: StartManage, HaveConfig: true, Manager: mgr}), tea.WindowSizeMsg{Width: 100, Height: 30})
	m = send(t, m, tea.KeyPressMsg{Code: '/', Text: "/"})
	for _, msg := range typed("live") {
		next, cmd := m.Update(msg)
		m = next.(Model)
		for _, out := range run(cmd) {
			m = send(t, m, out)
		}
	}
	m = send(t, m, enter)
	if it, ok := m.manage.SelectedItem().(appItem); !ok || it.app.Name != "Beta Live" {
		t.Fatalf("filtered selection = %+v", m.manage.SelectedItem())
	}
	m.openManage()
	if n := len(m.manage.VisibleItems()); n != 3 {
		t.Errorf("after reload %d visible, want 3", n)
	}
	if it, ok := m.manage.SelectedItem().(appItem); !ok || it.app.Name != "Beta Live" {
		t.Errorf("selection after reload = %+v", m.manage.SelectedItem())
	}
}

func TestBrowserStartsOnFirstMatch(t *testing.T) {
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, "sub"), 0o755)
	os.WriteFile(filepath.Join(dir, "Zed.AppImage"), []byte("x"), 0o755)
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o644)
	b := newBrowser(pickAppImage, dir, true)
	if it := b.list.SelectedItem().(fileItem); it.name != "Zed.AppImage" {
		t.Errorf("selected %q", it.name)
	}
	if n := len(b.list.Items()); n != 3 { // .., Zed.AppImage, sub/
		t.Errorf("%d items, want 3 (non-AppImages hidden)", n)
	}
}

func TestSetupErrorSurvivesBlink(t *testing.T) {
	mgr, root := testManager(t)
	src := filepath.Join(root, "A.AppImage")
	os.WriteFile(src, []byte("x"), 0o755)
	blocker := filepath.Join(root, "file")
	os.WriteFile(blocker, []byte("x"), 0o644)
	m := send(t, New(Options{Start: StartFile, File: src, ConfigPath: filepath.Join(root, "cfg", "teabag.conf"), Manager: mgr}),
		tea.WindowSizeMsg{Width: 80, Height: 24}, ctrlU)
	m = send(t, m, append(typed(filepath.Join(blocker, "sub")), enter)...)
	if m.scr != scrSetup || m.setupErr == "" {
		t.Fatalf("screen=%v err=%q", m.scr, m.setupErr)
	}
	m = send(t, m, tea.WindowSizeMsg{Width: 81, Height: 24}, tea.KeyPressMsg{Code: tea.KeyRight})
	if m.setupErr == "" {
		t.Error("setup error was cleared by a non-editing message")
	}
}
