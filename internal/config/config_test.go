package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSaveLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "conf", "teabag.conf")
	if _, exists, err := Load(path); exists || err != nil {
		t.Fatalf("missing file: exists=%v err=%v", exists, err)
	}
	want := Config{AppImageDir: `/home/u/My "Apps"`}
	if err := Save(path, want); err != nil {
		t.Fatal(err)
	}
	got, exists, err := Load(path)
	if err != nil || !exists || got != want {
		t.Fatalf("got %+v exists=%v err=%v", got, exists, err)
	}
}

func TestLoadOldFormatAndTilde(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := t.TempDir()
	for content, want := range map[string]string{
		"APPIMAGE_DIR=\"/home/u/Applications\"\n": "/home/u/Applications",
		"APPIMAGE_DIR=~/Apps\n":                   filepath.Join(home, "Apps"),
	} {
		path := filepath.Join(dir, "teabag.conf")
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		got, _, err := Load(path)
		if err != nil || got.AppImageDir != want {
			t.Errorf("%q: got %q err=%v, want %q", content, got.AppImageDir, err, want)
		}
	}
}
