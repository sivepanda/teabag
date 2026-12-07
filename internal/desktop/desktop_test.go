package desktop

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

func TestExecQuotingRoundTrip(t *testing.T) {
	paths := []string{
		"/home/u/Applications/Obsidian-1.9.14.AppImage",
		"/home/u/My Apps/Some App.AppImage",
		`/tmp/we"ird $HOME ` + "`x`" + ` back\slash.AppImage`,
		"/tmp/100%/a.AppImage",
		"/tmp/ünïcödé/アプリ.AppImage",
	}
	for _, p := range paths {
		raw := EscapeString(QuoteExecArg(p) + " %U")
		args, err := SplitExec(UnescapeString(raw))
		if err != nil {
			t.Fatalf("%q: %v", p, err)
		}
		if len(args) != 1 || args[0] != p {
			t.Errorf("round trip of %q gave %q (raw %q)", p, args, raw)
		}
	}
}

func TestRenderParse(t *testing.T) {
	a := App{
		Name:       "  My App ",
		Comment:    "line one\nline two",
		Icon:       "/home/u/.local/share/teabag/icons/my-app-1234abcd.png",
		Categories: []string{"Development", "IDE"},
		AppImage:   "/home/u/My Apps/My App.AppImage",
	}
	e, err := Parse(Render(a))
	if err != nil {
		t.Fatal(err)
	}
	if got := e.Get("Name"); got != "My App" {
		t.Errorf("Name = %q", got)
	}
	if got := e.Get("Comment"); got != "line one line two" {
		t.Errorf("Comment = %q", got)
	}
	if got := e.Target(); got != a.AppImage {
		t.Errorf("Target = %q", got)
	}
	if args, _ := SplitExec(e.Get("Exec")); len(args) != 1 || args[0] != a.AppImage {
		t.Errorf("Exec args = %q", args)
	}
	if !e.Managed() || e.Hidden() {
		t.Errorf("Managed=%v Hidden=%v", e.Managed(), e.Hidden())
	}
	if got := e.List("Categories"); !slices.Equal(got, a.Categories) {
		t.Errorf("Categories = %q", got)
	}
	if e.IsLegacy("/home/u/Applications") {
		t.Error("a managed entry must not look legacy")
	}
}

func TestRenderPassesDesktopFileValidate(t *testing.T) {
	bin, err := exec.LookPath("desktop-file-validate")
	if err != nil {
		t.Skip("desktop-file-validate not installed")
	}
	dir := t.TempDir()
	for name, data := range map[string][]byte{
		"my-app.desktop": Render(App{
			Name: "My App", Comment: "Does things", Icon: "/tmp/x.png",
			Categories: []string{"Utility"}, AppImage: "/home/u/My Apps/My App.AppImage",
		}),
		"minimal.desktop": Render(App{Name: "Minimal", Categories: []string{"Utility"}, AppImage: "/tmp/a.AppImage"}),
	} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command(bin, path).CombinedOutput(); err != nil || len(out) > 0 {
			t.Errorf("%s: desktop-file-validate: %v\n%s\n--- file ---\n%s", name, err, out, data)
		}
	}
}

func TestMask(t *testing.T) {
	e, err := Parse(RenderMask("Obsidian", []string{"/usr/share/applications/obsidian.desktop"}))
	if err != nil {
		t.Fatal(err)
	}
	if !e.Hidden() || !e.Managed() {
		t.Errorf("mask: Hidden=%v Managed=%v", e.Hidden(), e.Managed())
	}
	if got := e.List(KeyMasks); len(got) != 1 || got[0] != "/usr/share/applications/obsidian.desktop" {
		t.Errorf("masks = %q", got)
	}
}

func TestIsLegacy(t *testing.T) {
	const dir = "/home/u/Applications"
	cases := map[string]struct {
		content string
		want    bool
	}{
		"old teabag format": {
			"[Desktop Entry]\nName=Obsidian\nExec=/home/u/Applications/Obsidian-1.9.14.AppImage\nType=Application\nCategories=Utility;Office;\nComment=Markdown Notes Editor\nIcon=/home/u/Applications/ico/obsidian-icon.ico\n",
			true,
		},
		"old format, minimal": {
			"[Desktop Entry]\nName=KiCad 10\nExec=/home/u/Applications/kicad-10.0.5-x86_64.AppImage\nType=Application\nCategories=Utility;\n",
			true,
		},
		"AppImage self-integration (extra keys)": {
			"[Desktop Entry]\nName=Beeper\nExec=/home/u/Applications/Beeper.AppImage %u\nType=Application\nTerminal=false\nMimeType=x-scheme-handler/beeper;\n",
			false,
		},
		"exec has arguments": {
			"[Desktop Entry]\nName=X\nExec=/home/u/Applications/X.AppImage --flag\nType=Application\n",
			false,
		},
		"package entry": {
			"[Desktop Entry]\nName=Firefox\nExec=/usr/lib/firefox/firefox\nType=Application\nCategories=Network;\n",
			false,
		},
		"extra action group": {
			"[Desktop Entry]\nName=X\nExec=/home/u/Applications/X.AppImage\nType=Application\n[Desktop Action new]\nName=New\nExec=x\n",
			false,
		},
		"in AppImage dir without extension": {
			"[Desktop Entry]\nName=Geekbench\nExec=/home/u/Applications/Geekbench-6.6.0-Linux/geekbench6\nType=Application\nCategories=Utility;\n",
			true,
		},
	}
	for name, c := range cases {
		e, err := Parse([]byte(c.content))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := e.IsLegacy(dir); got != c.want {
			t.Errorf("%s: IsLegacy = %v, want %v", name, got, c.want)
		}
	}
}

func TestSlugMatchesOldIDs(t *testing.T) {
	cases := map[string]string{
		"KiCad 10":            "kicad-10",
		"Signal Desktop":      "signal-desktop",
		"Raspberry Pi Imager": "raspberry-pi-imager",
		"Obsidian":            "obsidian",
		"  Weird/Name!! ":     "weird-name",
		"日本語":                 "日本語",
		"!!!":                 "",
	}
	for in, want := range cases {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestGuessName(t *testing.T) {
	cases := map[string]string{
		"Obsidian-1.9.14.AppImage":               "Obsidian",
		"Beeper-4.2.808-x86_64.AppImage":         "Beeper",
		"kicad-10.0.5-x86_64.AppImage":           "kicad",
		"imager_2.0.11.1_amd64.AppImage":         "imager",
		"signal-desktop.AppImage":                "signal-desktop",
		"arduino-ide_2.3.6_Linux_64bit.AppImage": "arduino-ide",
		"/some/dir/MyApp.appimage":               "MyApp",
		"Tool-v2.1-aarch64.AppImage":             "Tool",
	}
	for in, want := range cases {
		if got := GuessName(in); got != want {
			t.Errorf("GuessName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseCategories(t *testing.T) {
	got := ParseCategories(" Development; IDE ;;Development, Office")
	if want := []string{"Development", "IDE", "Office"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if IsRegisteredCategory("Messaging") || !IsRegisteredCategory("InstantMessaging") || !IsRegisteredCategory("X-Custom") {
		t.Error("category registry is wrong")
	}
}
