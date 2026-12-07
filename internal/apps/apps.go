// Package apps installs AppImages as per-user desktop entries and manages the
// entries teabag has created.
//
// Entries go to $XDG_DATA_HOME/applications (~/.local/share/applications),
// which GNOME Shell (via GLib) and Vicinae both watch, so no root is needed.
// Older teabag versions wrote unmarked entries to /usr/share/applications;
// those are detected as "legacy" and can be edited or removed per-user by
// writing a same-ID entry (or a Hidden=true mask) that takes precedence.
package apps

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"teabag/internal/desktop"
	"teabag/internal/xdg"
)

// Kind says where an entry lives.
type Kind int

const (
	// Managed entries live in ~/.local/share/applications and carry X-Teabag=true.
	Managed Kind = iota
	// Legacy entries were written to a system directory by an older teabag.
	Legacy
)

// App is one launcher entry teabag knows about.
type App struct {
	ID         string // desktop file ID, e.g. "obsidian.desktop"
	Name       string
	Comment    string
	Icon       string
	Categories []string
	AppImage   string
	EntryPath  string // the file that currently defines the entry
	Kind       Kind
	// SystemCopies are legacy system files with the same ID. For a Managed
	// app they are hidden by the user entry; for a Legacy app, the first one
	// is EntryPath.
	SystemCopies []string
	// Missing is true when the AppImage doesn't exist or isn't executable.
	// GNOME hides such entries.
	Missing bool
}

// Manager performs installs and edits. The zero value is not usable; use New.
type Manager struct {
	DataHome    string   // usually ~/.local/share
	DataDirs    []string // system data dirs, highest precedence first
	AppImageDir string   // where AppImages are moved to

	// Refresh runs after entries change. Nil skips it.
	Refresh func(appsDir string) error
	// Privileged builds a command that runs args as root (for cleanup).
	Privileged func(args ...string) *exec.Cmd
}

// New returns a Manager using the XDG directories of the current user.
func New(appImageDir string) *Manager {
	return &Manager{
		DataHome:    xdg.DataHome(),
		DataDirs:    xdg.DataDirs(),
		AppImageDir: appImageDir,
		Refresh:     updateDesktopDatabase,
		Privileged:  privilegedCommand,
	}
}

// AppsDir is the per-user applications directory entries are written to.
func (m *Manager) AppsDir() string { return filepath.Join(m.DataHome, "applications") }

// IconsDir is where teabag keeps copies of the icons it installs.
func (m *Manager) IconsDir() string { return filepath.Join(m.DataHome, "teabag", "icons") }

// OwnsIcon reports whether icon is a copy teabag made (and may delete).
func (m *Manager) OwnsIcon(icon string) bool {
	return icon != "" && filepath.Dir(icon) == m.IconsDir()
}

// Request is what the user asked for, before validation.
type Request struct {
	Name, Comment, Icon, Categories string
	AppImage                        string // path to the AppImage
	Edit                            *App   // the entry being edited, or nil to install
}

// FieldError is a validation problem with one input field.
type FieldError struct {
	Field string // "name", "icon", "appimage"
	Msg   string
}

func (e *FieldError) Error() string { return e.Msg }

// Plan is a validated request: everything Apply will do.
type Plan struct {
	App      App    // the resulting entry
	MoveFrom string // AppImage to move into AppImageDir, or ""
	IconFrom string // icon file to copy into IconsDir, or ""
	OldIcon  string // previously owned icon to delete afterwards, or ""
	Replaces *App   // existing teabag entry with this ID that gets overwritten
	// Notes are informational. Warnings describe something destructive or
	// surprising that the user must confirm (or pass --force for).
	Notes    []string
	Warnings []string
}

// Plan validates a request and works out what installing or saving it does.
func (m *Manager) Plan(req Request) (*Plan, error) {
	p := &Plan{}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return nil, &FieldError{"name", "Name is required"}
	}

	// AppImage.
	src, err := xdg.ExpandPath(req.AppImage)
	if err != nil || strings.TrimSpace(req.AppImage) == "" {
		return nil, &FieldError{"appimage", "AppImage path is required"}
	}
	fi, err := os.Stat(src)
	if err != nil {
		return nil, &FieldError{"appimage", "AppImage not found: " + xdg.Tilde(src)}
	}
	if !fi.Mode().IsRegular() {
		return nil, &FieldError{"appimage", "Not a regular file: " + xdg.Tilde(src)}
	}
	dest := src
	keepInPlace := req.Edit != nil && sameFile(src, req.Edit.AppImage)
	if !keepInPlace {
		dest = filepath.Join(m.AppImageDir, filepath.Base(src))
		if !sameFile(src, dest) {
			p.MoveFrom = src
			if _, err := os.Lstat(dest); err == nil {
				p.Warnings = append(p.Warnings, fmt.Sprintf("%s already exists and will be replaced", xdg.Tilde(dest)))
			}
		} else {
			dest = src
		}
		if !looksLikeAppImage(src) {
			p.Notes = append(p.Notes, "This file doesn't have an AppImage signature; installing it anyway")
		}
		if req.Edit != nil && req.Edit.AppImage != "" {
			if _, err := os.Stat(req.Edit.AppImage); err == nil {
				p.Notes = append(p.Notes, fmt.Sprintf("The previous AppImage %s is kept; delete it yourself if you no longer need it", xdg.Tilde(req.Edit.AppImage)))
			}
		}
	}

	// Desktop file ID. Edits keep their ID so pinned favorites keep working.
	var id string
	if req.Edit != nil {
		id = req.Edit.ID
	} else {
		slug := desktop.Slug(name)
		if slug == "" {
			slug = desktop.Slug(desktop.GuessName(src))
		}
		if slug == "" {
			slug = "appimage"
		}
		id = slug + ".desktop"
	}
	entryPath := filepath.Join(m.AppsDir(), id)

	if req.Edit == nil {
		m.checkCollisions(p, id, entryPath, dest)
	} else if req.Edit.Kind == Legacy {
		p.Notes = append(p.Notes, fmt.Sprintf("Saves a per-user copy that replaces the old entry in %s", filepath.Dir(req.Edit.EntryPath)))
	}

	// Icon.
	icon := strings.TrimSpace(req.Icon)
	var oldOwned string
	if req.Edit != nil && m.OwnsIcon(req.Edit.Icon) {
		oldOwned = req.Edit.Icon
	}
	finalIcon := ""
	switch {
	case icon == "":
	case req.Edit != nil && icon == req.Edit.Icon:
		finalIcon = icon
	case isPathLike(icon):
		ipath, err := xdg.ExpandPath(icon)
		if err != nil {
			return nil, &FieldError{"icon", "Invalid icon path"}
		}
		ifi, err := os.Stat(ipath)
		if err != nil || !ifi.Mode().IsRegular() {
			return nil, &FieldError{"icon", "Icon file not found: " + xdg.Tilde(ipath)}
		}
		ext := strings.ToLower(filepath.Ext(ipath))
		if !IsImageFile(ipath) {
			return nil, &FieldError{"icon", "Not an image file (use png, svg, xpm, jpg, ico, …)"}
		}
		if m.OwnsIcon(ipath) {
			finalIcon = ipath
		} else {
			sum, err := fileHash(ipath)
			if err != nil {
				return nil, &FieldError{"icon", "Can't read icon: " + err.Error()}
			}
			finalIcon = filepath.Join(m.IconsDir(), strings.TrimSuffix(id, ".desktop")+"-"+sum[:8]+ext)
			if finalIcon != ipath {
				p.IconFrom = ipath
			}
		}
	default:
		finalIcon = icon // an icon theme name, e.g. "obsidian"
	}
	if oldOwned != "" && oldOwned != finalIcon {
		p.OldIcon = oldOwned
	}

	cats := desktop.ParseCategories(req.Categories)
	if len(cats) == 0 {
		cats = []string{"Utility"}
	}
	for _, c := range cats {
		if !desktop.IsRegisteredCategory(c) {
			p.Notes = append(p.Notes, fmt.Sprintf("%q isn't a standard category, so menus may ignore it (use X-%s for a custom one)", c, c))
		}
	}

	p.App = App{
		ID:         id,
		Name:       name,
		Comment:    strings.TrimSpace(req.Comment),
		Icon:       finalIcon,
		Categories: cats,
		AppImage:   dest,
		EntryPath:  entryPath,
		Kind:       Managed,
	}
	if req.Edit != nil {
		p.App.SystemCopies = req.Edit.SystemCopies
	}
	return p, nil
}

// checkCollisions records what an install with this ID would overwrite or hide.
func (m *Manager) checkCollisions(p *Plan, id, entryPath, dest string) {
	if e, err := readEntry(entryPath); err == nil {
		switch {
		case e.Managed() && e.Hidden():
			// A mask teabag wrote when removing an app; reusing it is fine.
		case e.Managed():
			old := m.appFromEntry(id, entryPath, e, Managed)
			p.Replaces = &old
			p.Warnings = append(p.Warnings, fmt.Sprintf("Replaces your existing entry %q (%s)", old.Name, id))
			if old.AppImage != "" && !sameFile(old.AppImage, dest) {
				if _, err := os.Stat(old.AppImage); err == nil {
					p.Notes = append(p.Notes, fmt.Sprintf("The previous AppImage %s is kept; delete it yourself if you no longer need it", xdg.Tilde(old.AppImage)))
				}
			}
		default:
			p.Warnings = append(p.Warnings, fmt.Sprintf("%s already exists and wasn't made by teabag; it will be overwritten", xdg.Tilde(entryPath)))
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		p.Warnings = append(p.Warnings, fmt.Sprintf("%s exists but can't be read (%v); it will be overwritten", xdg.Tilde(entryPath), err))
	}
	for _, dir := range m.DataDirs {
		sys := filepath.Join(dir, "applications", id)
		e, err := readEntry(sys)
		if err != nil {
			continue
		}
		if e.IsLegacy(m.AppImageDir) {
			p.Notes = append(p.Notes, fmt.Sprintf("Replaces the old teabag entry %s for you (run `teabag cleanup` to delete it)", sys))
		} else {
			p.Warnings = append(p.Warnings, fmt.Sprintf("Hides the system app %q (%s) for your user", e.Get("Name"), sys))
		}
		break // only the highest-precedence copy is visible anyway
	}
}

// Apply carries out a plan. On failure it undoes what it already did.
func (m *Manager) Apply(p *Plan) (result App, err error) {
	if err := os.MkdirAll(m.AppsDir(), 0o755); err != nil {
		return App{}, err
	}
	var undo []func()
	defer func() {
		if err != nil {
			for _, f := range slices.Backward(undo) {
				f()
			}
		}
	}()

	removeSource := ""
	if p.MoveFrom != "" {
		if err := os.MkdirAll(filepath.Dir(p.App.AppImage), 0o755); err != nil {
			return App{}, err
		}
		copied, err := moveFile(p.MoveFrom, p.App.AppImage)
		if err != nil {
			return App{}, fmt.Errorf("moving AppImage: %w", err)
		}
		src, dst := p.MoveFrom, p.App.AppImage
		if copied {
			removeSource = src
			undo = append(undo, func() { os.Remove(dst) })
		} else {
			undo = append(undo, func() { os.Rename(dst, src) })
		}
	}
	// GNOME (GLib) hides entries whose Exec target isn't executable, so this
	// must happen before the entry is written.
	if err := makeExecutable(p.App.AppImage); err != nil {
		return App{}, fmt.Errorf("making AppImage executable: %w", err)
	}

	if p.IconFrom != "" {
		if err := os.MkdirAll(m.IconsDir(), 0o755); err != nil {
			return App{}, err
		}
		if _, statErr := os.Stat(p.App.Icon); errors.Is(statErr, os.ErrNotExist) {
			if err := copyFileAtomic(p.IconFrom, p.App.Icon, 0o644); err != nil {
				return App{}, fmt.Errorf("copying icon: %w", err)
			}
			icon := p.App.Icon
			undo = append(undo, func() { os.Remove(icon) })
		}
	}

	content := desktop.Render(desktop.App{
		Name: p.App.Name, Comment: p.App.Comment, Icon: p.App.Icon,
		Categories: p.App.Categories, AppImage: p.App.AppImage,
	})
	if err := writeFileAtomic(p.App.EntryPath, content, 0o644); err != nil {
		return App{}, fmt.Errorf("writing desktop entry: %w", err)
	}

	if removeSource != "" {
		os.Remove(removeSource)
	}
	if p.OldIcon != "" {
		os.Remove(p.OldIcon)
	}
	if p.Replaces != nil && m.OwnsIcon(p.Replaces.Icon) && p.Replaces.Icon != p.App.Icon {
		os.Remove(p.Replaces.Icon)
	}
	m.refresh()
	return p.App, nil
}

// List returns the entries teabag manages, plus legacy system entries.
func (m *Manager) List() ([]App, error) {
	var apps []App
	user := map[string]*desktop.Entry{}
	files, err := os.ReadDir(m.AppsDir())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, f := range files {
		if f.IsDir() || !strings.HasSuffix(f.Name(), ".desktop") {
			continue
		}
		path := filepath.Join(m.AppsDir(), f.Name())
		e, err := readEntry(path)
		if err != nil {
			continue
		}
		user[f.Name()] = e
		if e.Managed() && !e.Hidden() {
			apps = append(apps, m.appFromEntry(f.Name(), path, e, Managed))
		}
	}

	seen := map[string]bool{}
	for _, dir := range m.DataDirs {
		sysDir := filepath.Join(dir, "applications")
		files, err := os.ReadDir(sysDir)
		if err != nil {
			continue
		}
		for _, f := range files {
			id := f.Name()
			if f.IsDir() || !strings.HasSuffix(id, ".desktop") || seen[id] {
				continue
			}
			seen[id] = true
			path := filepath.Join(sysDir, id)
			e, err := readEntry(path)
			if err != nil || !e.IsLegacy(m.AppImageDir) {
				continue
			}
			if ue, ok := user[id]; ok {
				if ue.Managed() && !ue.Hidden() {
					for i := range apps {
						if apps[i].ID == id {
							apps[i].SystemCopies = append(apps[i].SystemCopies, path)
						}
					}
				}
				continue // hidden by a user entry of the same ID
			}
			a := m.appFromEntry(id, path, e, Legacy)
			a.SystemCopies = []string{path}
			apps = append(apps, a)
		}
	}
	slices.SortFunc(apps, func(a, b App) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.ID, b.ID))
	})
	return apps, nil
}

// Find looks an app up by desktop ID (with or without ".desktop") or by name.
func (m *Manager) Find(query string) (App, error) {
	apps, err := m.List()
	if err != nil {
		return App{}, err
	}
	id := strings.TrimSuffix(query, ".desktop") + ".desktop"
	var byName []App
	for _, a := range apps {
		if a.ID == id {
			return a, nil
		}
		if strings.EqualFold(a.Name, query) {
			byName = append(byName, a)
		}
	}
	switch len(byName) {
	case 1:
		return byName[0], nil
	case 0:
		return App{}, fmt.Errorf("no teabag entry named %q (see `teabag list`)", query)
	default:
		return App{}, fmt.Errorf("%d entries are named %q; use the desktop ID instead (see `teabag list`)", len(byName), query)
	}
}

// RemoveResult says what Remove did.
type RemoveResult struct {
	Masked          bool // a Hidden=true mask was written over a system copy
	DeletedAppImage bool
}

// Remove takes an app out of the launcher. Legacy system copies can't be
// deleted without root, so they are hidden for this user with a mask instead.
func (m *Manager) Remove(a App, deleteAppImage bool) (RemoveResult, error) {
	var res RemoveResult
	userPath := filepath.Join(m.AppsDir(), a.ID)
	if len(a.SystemCopies) > 0 {
		if err := os.MkdirAll(m.AppsDir(), 0o755); err != nil {
			return res, err
		}
		if err := writeFileAtomic(userPath, desktop.RenderMask(a.Name, a.SystemCopies), 0o644); err != nil {
			return res, fmt.Errorf("hiding system entry: %w", err)
		}
		res.Masked = true
	} else if a.Kind == Managed {
		if err := os.Remove(userPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return res, err
		}
	}
	if m.OwnsIcon(a.Icon) {
		os.Remove(a.Icon)
	}
	if deleteAppImage && a.AppImage != "" {
		if fi, err := os.Lstat(a.AppImage); err == nil && fi.Mode().IsRegular() {
			if err := os.Remove(a.AppImage); err != nil {
				m.refresh()
				return res, fmt.Errorf("entry removed, but deleting the AppImage failed: %w", err)
			}
			res.DeletedAppImage = true
		}
	}
	m.refresh()
	return res, nil
}

// Leftovers are legacy system files that are already hidden by a per-user
// entry or mask, and so can be deleted (with root) without changing anything
// the user sees.
func (m *Manager) Leftovers() []string {
	var out []string
	seen := map[string]bool{}
	for _, dir := range m.DataDirs {
		sysDir := filepath.Join(dir, "applications")
		files, _ := os.ReadDir(sysDir)
		for _, f := range files {
			id := f.Name()
			if f.IsDir() || !strings.HasSuffix(id, ".desktop") || seen[id] {
				continue
			}
			seen[id] = true
			ue, err := readEntry(filepath.Join(m.AppsDir(), id))
			if err != nil || !ue.Managed() {
				continue
			}
			path := filepath.Join(sysDir, id)
			if e, err := readEntry(path); err == nil && e.IsLegacy(m.AppImageDir) {
				out = append(out, path)
			}
		}
	}
	return out
}

// CleanupCommand returns the root command that deletes the given leftovers.
func (m *Manager) CleanupCommand(files []string) *exec.Cmd {
	return m.Privileged(append([]string{"rm", "-f", "--"}, files...)...)
}

// FinishCleanup deletes masks whose system copies are gone.
func (m *Manager) FinishCleanup() {
	files, _ := os.ReadDir(m.AppsDir())
	for _, f := range files {
		path := filepath.Join(m.AppsDir(), f.Name())
		e, err := readEntry(path)
		if err != nil || !e.Managed() || !e.Hidden() {
			continue
		}
		stillThere := false
		for _, dir := range m.DataDirs {
			if _, err := os.Stat(filepath.Join(dir, "applications", f.Name())); err == nil {
				stillThere = true
			}
		}
		if !stillThere {
			os.Remove(path)
		}
	}
	m.refresh()
}

func (m *Manager) appFromEntry(id, path string, e *desktop.Entry, kind Kind) App {
	a := App{
		ID:         id,
		Name:       e.Get("Name"),
		Comment:    e.Get("Comment"),
		Icon:       e.Get("Icon"),
		Categories: e.List("Categories"),
		AppImage:   e.Target(),
		EntryPath:  path,
		Kind:       kind,
	}
	a.Missing = !isExecutable(a.AppImage)
	return a
}

func (m *Manager) refresh() {
	if m.Refresh != nil {
		m.Refresh(m.AppsDir())
	}
}

func updateDesktopDatabase(dir string) error {
	bin, err := exec.LookPath("update-desktop-database")
	if err != nil {
		return nil
	}
	return exec.Command(bin, "-q", dir).Run()
}

func privilegedCommand(args ...string) *exec.Cmd {
	if bin, err := exec.LookPath("pkexec"); err == nil {
		return exec.Command(bin, args...)
	}
	return exec.Command("sudo", append([]string{"--"}, args...)...)
}

// IsImageFile reports whether name has an icon-friendly image extension.
func IsImageFile(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png", ".svg", ".svgz", ".xpm", ".jpg", ".jpeg", ".ico", ".bmp", ".gif", ".webp":
		return true
	}
	return false
}

// isPathLike tells a file path apart from an icon theme name like "obsidian".
func isPathLike(s string) bool {
	if strings.ContainsRune(s, '/') || strings.HasPrefix(s, "~") || IsImageFile(s) {
		return true
	}
	_, err := os.Stat(s)
	return err == nil
}

func readEntry(path string) (*desktop.Entry, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return desktop.Parse(data)
}

func sameFile(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	fa, err1 := os.Stat(a)
	fb, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(fa, fb)
}

func isExecutable(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0
}

func makeExecutable(path string) error {
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	return os.Chmod(path, fi.Mode().Perm()|0o755)
}

// looksLikeAppImage checks for the "AI" magic at offset 8 of an ELF file.
func looksLikeAppImage(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var hdr [11]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		return false
	}
	return string(hdr[1:4]) == "ELF" && hdr[8] == 'A' && hdr[9] == 'I' && (hdr[10] == 1 || hdr[10] == 2)
}

func fileHash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// moveFile renames src to dst, falling back to a copy when they are on
// different filesystems. copied reports whether src still needs deleting.
func moveFile(src, dst string) (copied bool, err error) {
	err = os.Rename(src, dst)
	if err == nil {
		return false, nil
	}
	if !errors.Is(err, syscall.EXDEV) {
		return false, err
	}
	fi, err := os.Stat(src)
	if err != nil {
		return false, err
	}
	if err := copyFileAtomic(src, dst, fi.Mode().Perm()); err != nil {
		return false, err
	}
	return true, nil
}

func copyFileAtomic(src, dst string, perm os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	return writeAtomic(dst, perm, func(w io.Writer) error {
		_, err := io.Copy(w, in)
		return err
	})
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	return writeAtomic(path, perm, func(w io.Writer) error {
		_, err := w.Write(data)
		return err
	})
}

// writeAtomic writes to a temp file next to path and renames it into place,
// so file watchers (GNOME, Vicinae) never see a half-written file.
func writeAtomic(path string, perm os.FileMode, fill func(io.Writer) error) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			tmp.Close()
			os.Remove(name)
		}
	}()
	if err := fill(tmp); err != nil {
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return err
	}
	ok = true
	return nil
}
