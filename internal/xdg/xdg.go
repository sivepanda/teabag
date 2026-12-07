// Package xdg resolves the XDG base directories teabag reads and writes.
package xdg

import (
	"os"
	"path/filepath"
	"strings"
)

// Home returns the user's home directory, or "/" if it cannot be determined.
func Home() string {
	if h, err := os.UserHomeDir(); err == nil && h != "" {
		return h
	}
	return "/"
}

// DataHome is $XDG_DATA_HOME, defaulting to ~/.local/share.
func DataHome() string {
	if v := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(v) {
		return filepath.Clean(v)
	}
	return filepath.Join(Home(), ".local", "share")
}

// ConfigHome is $XDG_CONFIG_HOME, defaulting to ~/.config.
func ConfigHome() string {
	if v := os.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(v) {
		return filepath.Clean(v)
	}
	return filepath.Join(Home(), ".config")
}

// DataDirs is $XDG_DATA_DIRS, defaulting to /usr/local/share:/usr/share.
// Relative entries are ignored, as the spec requires.
func DataDirs() []string {
	var dirs []string
	for d := range strings.SplitSeq(os.Getenv("XDG_DATA_DIRS"), ":") {
		if filepath.IsAbs(d) {
			dirs = append(dirs, filepath.Clean(d))
		}
	}
	if len(dirs) == 0 {
		dirs = []string{"/usr/local/share", "/usr/share"}
	}
	return dirs
}

// ExpandPath expands a leading ~ and returns a clean absolute path.
func ExpandPath(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "~" {
		p = Home()
	} else if rest, ok := strings.CutPrefix(p, "~/"); ok {
		p = filepath.Join(Home(), rest)
	}
	return filepath.Abs(p)
}

// Tilde shortens paths under the home directory to ~/... for display.
func Tilde(p string) string {
	home := Home()
	if home == "/" {
		return p
	}
	if p == home {
		return "~"
	}
	if rest, ok := strings.CutPrefix(p, home+"/"); ok {
		return "~/" + rest
	}
	return p
}
