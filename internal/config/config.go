// Package config loads and saves ~/.config/teabag.conf.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"teabag/internal/xdg"
)

// Config holds teabag's persistent settings.
type Config struct {
	// AppImageDir is where installed AppImages are moved to.
	AppImageDir string
}

// Path returns the config file location ($XDG_CONFIG_HOME/teabag.conf).
func Path() string {
	return filepath.Join(xdg.ConfigHome(), "teabag.conf")
}

// DefaultAppImageDir is ~/Applications.
func DefaultAppImageDir() string {
	return filepath.Join(xdg.Home(), "Applications")
}

// Load reads the config file. exists is false (with a nil error) when the
// file does not exist yet.
func Load(path string) (cfg Config, exists bool, err error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Config{}, false, nil
	}
	if err != nil {
		return Config{}, false, err
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		value, found := strings.CutPrefix(strings.TrimSpace(line), "APPIMAGE_DIR=")
		if !found {
			continue
		}
		if unq, err := strconv.Unquote(value); err == nil {
			value = unq
		} else {
			value = strings.Trim(value, `"`)
		}
		dir, err := xdg.ExpandPath(value)
		if err != nil || value == "" {
			return Config{}, true, fmt.Errorf("invalid APPIMAGE_DIR in %s", path)
		}
		return Config{AppImageDir: dir}, true, nil
	}
	return Config{}, true, fmt.Errorf("APPIMAGE_DIR not found in %s", path)
}

// Save writes the config file, creating its directory if needed.
func Save(path string, cfg Config) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	content := "APPIMAGE_DIR=" + strconv.Quote(cfg.AppImageDir) + "\n"
	return os.WriteFile(path, []byte(content), 0o644)
}
