package apps

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"teabag/internal/desktop"
)

type env struct {
	root, downloads, sysApps string
	m                        *Manager
}

func newEnv(t *testing.T) *env {
	t.Helper()
	root := t.TempDir()
	e := &env{
		root:      root,
		downloads: filepath.Join(root, "home", "Downloads"),
		sysApps:   filepath.Join(root, "usr", "share", "applications"),
		m: &Manager{
			DataHome:    filepath.Join(root, "home", ".local", "share"),
			DataDirs:    []string{filepath.Join(root, "usr", "local", "share"), filepath.Join(root, "usr", "share")},
			AppImageDir: filepath.Join(root, "home", "Applications"),
			Privileged:  func(args ...string) *exec.Cmd { return exec.Command("echo", args...) },
		},
	}
	for _, d := range []string{e.downloads, e.sysApps, e.m.AppImageDir} {
		must(t, os.MkdirAll(d, 0o755))
	}
	return e
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// fakeAppImage writes a file with an ELF + AppImage type 2 header.
func fakeAppImage(t *testing.T, path string, mode os.FileMode) string {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	must(t, os.WriteFile(path, []byte("\x7fELF\x02\x01\x01\x00AI\x02rest of the file"), mode))
	return path
}

func writeFile(t *testing.T, path, content string) string {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	must(t, os.WriteFile(path, []byte(content), 0o644))
	return path
}

func readEntryT(t *testing.T, path string) *desktop.Entry {
	t.Helper()
	e, err := readEntry(path)
	must(t, err)
	return e
}

func TestInstall(t *testing.T) {
	e := newEnv(t)
	src := fakeAppImage(t, filepath.Join(e.downloads, "Obsidian-1.9.14.AppImage"), 0o644)
	icon := writeFile(t, filepath.Join(e.downloads, "obsidian.png"), "png")

	p, err := e.m.Plan(Request{Name: "Obsidian", Comment: "Notes", Icon: icon, Categories: "Office;", AppImage: src})
	must(t, err)
	if p.App.ID != "obsidian.desktop" || p.MoveFrom != src || len(p.Warnings) != 0 {
		t.Fatalf("plan: id=%s move=%s warnings=%q", p.App.ID, p.MoveFrom, p.Warnings)
	}
	a, err := e.m.Apply(p)
	must(t, err)

	dest := filepath.Join(e.m.AppImageDir, "Obsidian-1.9.14.AppImage")
	if _, err := os.Stat(src); !errors.Is(err, os.ErrNotExist) {
		t.Error("source AppImage should have been moved")
	}
	if !isExecutable(dest) {
		t.Error("AppImage should be executable")
	}
	if filepath.Dir(a.Icon) != e.m.IconsDir() {
		t.Errorf("icon not copied into IconsDir: %s", a.Icon)
	}
	if _, err := os.Stat(icon); err != nil {
		t.Error("original icon should be left alone")
	}
	entry := readEntryT(t, filepath.Join(e.m.AppsDir(), "obsidian.desktop"))
	if !entry.Managed() || entry.Target() != dest || entry.Get("Icon") != a.Icon || entry.Get("Name") != "Obsidian" {
		t.Errorf("entry: managed=%v target=%s icon=%s", entry.Managed(), entry.Target(), entry.Get("Icon"))
	}

	list, err := e.m.List()
	must(t, err)
	if len(list) != 1 || list[0].Kind != Managed || list[0].Missing || list[0].AppImage != dest {
		t.Fatalf("list = %+v", list)
	}
}

func TestInstallCollisions(t *testing.T) {
	e := newEnv(t)
	src := fakeAppImage(t, filepath.Join(e.downloads, "Tool.AppImage"), 0o755)

	// Someone else's entry in the user dir with the same ID.
	writeFile(t, filepath.Join(e.m.AppsDir(), "tool.desktop"), "[Desktop Entry]\nType=Application\nName=Tool\nExec=/usr/bin/tool\n")
	// A package-owned system entry with the same ID.
	writeFile(t, filepath.Join(e.sysApps, "tool.desktop"), "[Desktop Entry]\nType=Application\nName=Tool (package)\nExec=/usr/bin/tool\nTerminal=false\n")
	// An AppImage with the same file name already in the AppImage dir.
	fakeAppImage(t, filepath.Join(e.m.AppImageDir, "Tool.AppImage"), 0o755)

	p, err := e.m.Plan(Request{Name: "Tool", AppImage: src})
	must(t, err)
	joined := strings.Join(p.Warnings, "\n")
	for _, want := range []string{"wasn't made by teabag", "Hides the system app", "already exists and will be replaced"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing warning %q in:\n%s", want, joined)
		}
	}
}

func TestReinstallReplacesManagedEntry(t *testing.T) {
	e := newEnv(t)
	icon1 := writeFile(t, filepath.Join(e.downloads, "a.png"), "one")
	p, err := e.m.Plan(Request{Name: "Beeper", Icon: icon1, AppImage: fakeAppImage(t, filepath.Join(e.downloads, "Beeper-1.AppImage"), 0o755)})
	must(t, err)
	first, err := e.m.Apply(p)
	must(t, err)

	icon2 := writeFile(t, filepath.Join(e.downloads, "b.png"), "two")
	p, err = e.m.Plan(Request{Name: "Beeper", Icon: icon2, AppImage: fakeAppImage(t, filepath.Join(e.downloads, "Beeper-2.AppImage"), 0o755)})
	must(t, err)
	if p.Replaces == nil || len(p.Warnings) != 1 || !strings.Contains(strings.Join(p.Notes, " "), "previous AppImage") {
		t.Fatalf("replaces=%v warnings=%q notes=%q", p.Replaces, p.Warnings, p.Notes)
	}
	second, err := e.m.Apply(p)
	must(t, err)
	if _, err := os.Stat(first.Icon); !errors.Is(err, os.ErrNotExist) {
		t.Error("the old owned icon should be deleted")
	}
	if _, err := os.Stat(first.AppImage); err != nil {
		t.Error("the old AppImage should be kept")
	}
	if list, _ := e.m.List(); len(list) != 1 || list[0].AppImage != second.AppImage {
		t.Errorf("list = %+v", list)
	}
}

func TestLegacyEditRemoveAndCleanup(t *testing.T) {
	e := newEnv(t)
	img := fakeAppImage(t, filepath.Join(e.m.AppImageDir, "Obsidian-1.9.14.AppImage"), 0o755)
	sys := writeFile(t, filepath.Join(e.sysApps, "obsidian.desktop"),
		"[Desktop Entry]\nName=Obsidian\nExec="+img+"\nType=Application\nCategories=Utility;Office;\nComment=Markdown Notes Editor\nIcon=/somewhere/obsidian.ico\n")

	list, err := e.m.List()
	must(t, err)
	if len(list) != 1 || list[0].Kind != Legacy || list[0].EntryPath != sys || !slices.Equal(list[0].SystemCopies, []string{sys}) {
		t.Fatalf("legacy list = %+v", list)
	}
	if got := e.m.Leftovers(); len(got) != 0 {
		t.Errorf("no leftovers before migrating, got %q", got)
	}

	// Editing writes a same-ID per-user entry; no root needed.
	old := list[0]
	p, err := e.m.Plan(Request{Name: "Obsidian Notes", Comment: old.Comment, Icon: old.Icon, Categories: "Office;", AppImage: old.AppImage, Edit: &old})
	must(t, err)
	if p.App.ID != "obsidian.desktop" || p.MoveFrom != "" || p.IconFrom != "" {
		t.Fatalf("edit plan: %+v", p)
	}
	_, err = e.m.Apply(p)
	must(t, err)
	list, _ = e.m.List()
	if len(list) != 1 || list[0].Kind != Managed || list[0].Name != "Obsidian Notes" || len(list[0].SystemCopies) != 1 {
		t.Fatalf("after edit: %+v", list)
	}
	if got := e.m.Leftovers(); !slices.Equal(got, []string{sys}) {
		t.Errorf("leftovers = %q", got)
	}

	// Removing writes a Hidden=true mask over the system copy.
	res, err := e.m.Remove(list[0], false)
	must(t, err)
	if !res.Masked {
		t.Error("expected a mask")
	}
	if !readEntryT(t, filepath.Join(e.m.AppsDir(), "obsidian.desktop")).Hidden() {
		t.Error("user entry should be a Hidden mask")
	}
	if list, _ := e.m.List(); len(list) != 0 {
		t.Errorf("masked app still listed: %+v", list)
	}
	if _, err := os.Stat(img); err != nil {
		t.Error("AppImage should be kept")
	}

	cmd := e.m.CleanupCommand(e.m.Leftovers())
	if got := cmd.Args[1:]; !slices.Equal(got, []string{"rm", "-f", "--", sys}) {
		t.Errorf("cleanup args = %q", got)
	}
	must(t, os.Remove(sys)) // what the root command would do
	e.m.FinishCleanup()
	if _, err := os.Stat(filepath.Join(e.m.AppsDir(), "obsidian.desktop")); !errors.Is(err, os.ErrNotExist) {
		t.Error("mask should be deleted once the system copy is gone")
	}
}

func TestRemoveDeletesAppImageAndIcon(t *testing.T) {
	e := newEnv(t)
	icon := writeFile(t, filepath.Join(e.downloads, "i.svg"), "<svg/>")
	p, err := e.m.Plan(Request{Name: "Thing", Icon: icon, AppImage: fakeAppImage(t, filepath.Join(e.downloads, "Thing.AppImage"), 0o755)})
	must(t, err)
	a, err := e.m.Apply(p)
	must(t, err)
	res, err := e.m.Remove(a, true)
	must(t, err)
	if !res.DeletedAppImage || res.Masked {
		t.Errorf("res = %+v", res)
	}
	for _, f := range []string{a.AppImage, a.Icon, a.EntryPath} {
		if _, err := os.Stat(f); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s should be gone", f)
		}
	}
}

func TestMissingAppImage(t *testing.T) {
	e := newEnv(t)
	gone := filepath.Join(e.m.AppImageDir, "Beeper-4.2.692-x86_64.AppImage")
	writeFile(t, filepath.Join(e.sysApps, "beeper.desktop"), "[Desktop Entry]\nName=Beeper\nExec="+gone+"\nType=Application\nCategories=Utility;\n")
	list, _ := e.m.List()
	if len(list) != 1 || !list[0].Missing {
		t.Fatalf("list = %+v", list)
	}
	_, err := e.m.Plan(Request{Name: "Beeper", AppImage: gone, Edit: &list[0]})
	var fe *FieldError
	if !errors.As(err, &fe) || fe.Field != "appimage" {
		t.Errorf("err = %v", err)
	}
}

func TestThemeIconAndValidation(t *testing.T) {
	e := newEnv(t)
	src := fakeAppImage(t, filepath.Join(e.downloads, "App.AppImage"), 0o755)
	p, err := e.m.Plan(Request{Name: "App", Icon: "obsidian", AppImage: src})
	must(t, err)
	if p.App.Icon != "obsidian" || p.IconFrom != "" {
		t.Errorf("theme icon: %+v", p)
	}
	var fe *FieldError
	if _, err := e.m.Plan(Request{Name: "  ", AppImage: src}); !errors.As(err, &fe) || fe.Field != "name" {
		t.Errorf("empty name: %v", err)
	}
	if _, err := e.m.Plan(Request{Name: "App", Icon: "~/nope.png", AppImage: src}); !errors.As(err, &fe) || fe.Field != "icon" {
		t.Errorf("missing icon: %v", err)
	}
	if p, _ := e.m.Plan(Request{Name: "App", Categories: "Messaging", AppImage: src}); !strings.Contains(strings.Join(p.Notes, " "), "isn't a standard category") {
		t.Errorf("notes = %q", p.Notes)
	}
}

func TestApplyRollsBackOnFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	e := newEnv(t)
	src := fakeAppImage(t, filepath.Join(e.downloads, "App.AppImage"), 0o755)
	p, err := e.m.Plan(Request{Name: "App", AppImage: src})
	must(t, err)
	must(t, os.MkdirAll(e.m.AppsDir(), 0o755))
	must(t, os.Chmod(e.m.AppsDir(), 0o555))
	t.Cleanup(func() { os.Chmod(e.m.AppsDir(), 0o755) })
	if _, err := e.m.Apply(p); err == nil {
		t.Fatal("expected an error writing into a read-only dir")
	}
	if _, err := os.Stat(src); err != nil {
		t.Error("AppImage should be moved back after a failed install")
	}
}

func TestMoveAcrossFilesystems(t *testing.T) {
	other := "/dev/shm"
	dir := t.TempDir()
	var a, b syscall.Stat_t
	if syscall.Stat(dir, &a) != nil || syscall.Stat(other, &b) != nil || a.Dev == b.Dev {
		t.Skip("no second filesystem to test against")
	}
	srcDir, err := os.MkdirTemp(other, "teabag-test-")
	must(t, err)
	t.Cleanup(func() { os.RemoveAll(srcDir) })
	src := fakeAppImage(t, filepath.Join(srcDir, "X.AppImage"), 0o755)
	if err := os.Rename(src, filepath.Join(dir, "probe")); !errors.Is(err, syscall.EXDEV) {
		t.Skipf("rename didn't fail with EXDEV (%v)", err)
	}
	dst := filepath.Join(dir, "X.AppImage")
	copied, err := moveFile(src, dst)
	must(t, err)
	if !copied || !isExecutable(dst) {
		t.Errorf("copied=%v executable=%v", copied, isExecutable(dst))
	}
}

func TestFind(t *testing.T) {
	e := newEnv(t)
	p, err := e.m.Plan(Request{Name: "KiCad 10", AppImage: fakeAppImage(t, filepath.Join(e.downloads, "kicad.AppImage"), 0o755)})
	must(t, err)
	_, err = e.m.Apply(p)
	must(t, err)
	for _, q := range []string{"kicad-10", "kicad-10.desktop", "kicad 10"} {
		if a, err := e.m.Find(q); err != nil || a.ID != "kicad-10.desktop" {
			t.Errorf("Find(%q) = %v, %v", q, a.ID, err)
		}
	}
	if _, err := e.m.Find("nope"); err == nil {
		t.Error("expected not found")
	}
}
