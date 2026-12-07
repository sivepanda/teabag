# Teabag

A Terminal User Interface (TUI) built with [Bubble Tea](https://github.com/charmbracelet/bubbletea) for installing AppImages. It moves AppImages to one folder and adds them to your app launcher (GNOME, KDE, Vicinae and anything else that reads freedesktop desktop entries), and lets you edit or remove them later.

## Features

- **Interactive file browser** with fuzzy search (`/`) for picking AppImages and icons
- **Centralized storage**: AppImages are moved to one folder (default: `~/Applications`) and made executable
- **Per-user launcher entries** in `~/.local/share/applications`: no root needed, and they show up within seconds without logging out
- **Manage installed apps**: edit the name, description, icon, categories or AppImage (for example, point it at a newer version), or remove an app, optionally deleting its AppImage
- **Icons are copied** to `~/.local/share/teabag/icons`, so deleting the original from Downloads doesn't break the launcher
- **Safe by default**: shows a review screen and warns before overwriting or hiding an existing entry
- **Scriptable**: `install`, `list` and `remove` work without the TUI

## Requirements

- Go 1.26 or later (for building from source)
- `pkexec` or `sudo` only for `teabag cleanup` (see [Upgrading from older versions](#upgrading-from-older-versions))

## Installation

### From AUR
This package is available on the AUR as [teabag-bin](https://aur.archlinux.org/packages/teabag-bin). Use an AUR helper like [yay](https://github.com/Jguer/yay) to install it:

```bash
yay -S teabag-bin
```

### From source

```bash
git clone https://github.com/sivepanda/teabag.git
cd teabag
go build -o teabag
```

Optionally install it system-wide:

```bash
sudo mv teabag /usr/local/bin/
```

## Usage

```
teabag                      browse for an AppImage to install
teabag <file.AppImage>      install an AppImage (interactive)
teabag manage               edit or remove apps installed with teabag
teabag list                 list apps installed with teabag
teabag install --name NAME [--comment TEXT] [--icon PATH|NAME]
               [--categories LIST] [--force] <file.AppImage>
teabag remove [--delete-appimage] <name|id>
teabag cleanup              delete old system-wide entries from older versions
```

### File browser

- `↑/↓` or `j/k`: move
- `Enter`: open a folder or pick a file
- `Backspace` or `←`: parent folder
- `/`: fuzzy search; `Esc` clears it
- `.`: show hidden files
- `Tab`: switch to installed apps
- `q` or `Ctrl+C`: quit

### Installing

1. **First-time setup** asks where AppImages should be kept (default `~/Applications`).
2. **Details**: the name is pre-filled from the file name. The description, icon (`Ctrl+O` to browse, or type an icon theme name like `obsidian`) and categories (default `Utility;`) are optional. Use `Tab` or arrows to move between fields and `Ctrl+S` to continue.
3. **Review** shows exactly what will happen, including any warnings.
4. **Install** moves the AppImage, makes it executable, copies the icon and writes `~/.local/share/applications/<name>.desktop`.

### Managing installed apps

Run `teabag manage` (or press `Tab` in the browser):

- `Enter`: edit an app. Its desktop file ID never changes, so pinned favorites keep working.
- `x`: remove an app, optionally deleting its AppImage
- `i`: install another AppImage
- `c`: clean up old system entries (only shown when there are some)

## Upgrading from older versions

Teabag v0.0.7 and earlier wrote entries to `/usr/share/applications`, which needed root. `teabag manage` and `teabag list` still find those entries and label them "old entry".

- **Editing** an old entry saves a per-user copy with the same ID, which takes precedence over the system one. No password is needed.
- **Removing** one hides it for your user with a `Hidden=true` entry. No password is needed.
- **`teabag cleanup`** (or `c` in the manager) deletes the system files that are already replaced this way. It asks for your password once.

Entries whose AppImage no longer exists are flagged, because GNOME silently hides them.

## Configuration

Configuration is stored in `~/.config/teabag.conf` (or `$XDG_CONFIG_HOME/teabag.conf`):

```
APPIMAGE_DIR="/home/user/Applications"
```

## Example

```bash
$ teabag install --name "My App" --icon ~/Downloads/myapp.png ~/Downloads/MyApp-1.2.0-x86_64.AppImage
Installed My App → ~/.local/share/applications/my-app.desktop
```
