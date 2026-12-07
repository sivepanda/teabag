// Package desktop reads and writes freedesktop.org desktop entry files.
//
// Only the parts of the spec teabag needs are implemented: the
// [Desktop Entry] group, string escaping, Exec quoting and Categories.
package desktop

import (
	"errors"
	"path/filepath"
	"strings"
	"unicode"
)

const (
	mainGroup = "Desktop Entry"

	// KeyManaged marks entries teabag created ("X-Teabag=true").
	KeyManaged = "X-Teabag"
	// KeyAppImage records the AppImage an entry launches.
	KeyAppImage = "X-Teabag-AppImage"
	// KeyMasks lists the system entries a Hidden=true mask hides.
	KeyMasks = "X-Teabag-Masks"
)

// Entry is a parsed desktop entry. Values are stored raw (still escaped).
type Entry struct {
	keys        map[string]string
	order       []string
	otherGroups bool
}

// Parse reads the [Desktop Entry] group of a desktop file.
func Parse(data []byte) (*Entry, error) {
	e := &Entry{keys: map[string]string{}}
	group := ""
	sawMain := false
	for line := range strings.SplitSeq(string(data), "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
			group = t[1 : len(t)-1]
			if group == mainGroup {
				sawMain = true
			} else {
				e.otherGroups = true
			}
			continue
		}
		if group != mainGroup {
			continue
		}
		k, v, ok := strings.Cut(t, "=")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if _, dup := e.keys[k]; !dup {
			e.order = append(e.order, k)
		}
		e.keys[k] = v
	}
	if !sawMain {
		return nil, errors.New("no [Desktop Entry] group")
	}
	return e, nil
}

// Get returns the unescaped value of key, or "".
func (e *Entry) Get(key string) string { return UnescapeString(e.keys[key]) }

// Has reports whether key is present.
func (e *Entry) Has(key string) bool { _, ok := e.keys[key]; return ok }

// Bool reports whether key is set to "true".
func (e *Entry) Bool(key string) bool { return strings.TrimSpace(e.keys[key]) == "true" }

// Keys returns the keys in file order.
func (e *Entry) Keys() []string { return append([]string(nil), e.order...) }

// List returns the values of a semicolon-separated list key.
func (e *Entry) List(key string) []string { return splitList(e.keys[key]) }

// Managed reports whether teabag created this entry.
func (e *Entry) Managed() bool { return e.Bool(KeyManaged) }

// Hidden reports whether the entry is a Hidden=true mask (treated as deleted).
func (e *Entry) Hidden() bool { return e.Bool("Hidden") }

// Target returns the AppImage path the entry launches: X-Teabag-AppImage if
// present, otherwise the program in Exec.
func (e *Entry) Target() string {
	if p := e.Get(KeyAppImage); p != "" {
		return p
	}
	args, err := SplitExec(e.Get("Exec"))
	if err != nil || len(args) == 0 {
		return ""
	}
	return args[0]
}

// legacyKeys are the only keys teabag ≤ v0.0.7 ever wrote.
var legacyKeys = map[string]bool{
	"Name": true, "Exec": true, "Type": true, "Categories": true, "Comment": true, "Icon": true,
}

// IsLegacy reports whether this looks like an entry written by an older
// teabag (before entries were marked): exactly the keys it used to write, an
// Exec that is a bare absolute path to an AppImage, and nothing else.
func (e *Entry) IsLegacy(appImageDir string) bool {
	if e.otherGroups || e.Managed() || e.Get("Type") != "Application" || e.Get("Name") == "" {
		return false
	}
	for _, k := range e.order {
		if !legacyKeys[k] {
			return false
		}
	}
	args, err := SplitExec(e.Get("Exec"))
	if err != nil || len(args) != 1 || !filepath.IsAbs(args[0]) {
		return false
	}
	target := args[0]
	if strings.HasSuffix(strings.ToLower(target), ".appimage") {
		return true
	}
	if appImageDir == "" {
		return false
	}
	rel, err := filepath.Rel(appImageDir, target)
	return err == nil && !strings.HasPrefix(rel, "..")
}

// App describes the entry teabag writes for an AppImage.
type App struct {
	Name       string
	Comment    string
	Icon       string
	Categories []string
	AppImage   string
}

// Render produces the desktop file teabag installs.
func Render(a App) []byte {
	var b strings.Builder
	w := func(k, v string) { b.WriteString(k + "=" + v + "\n") }
	b.WriteString("[Desktop Entry]\n")
	w("Type", "Application")
	w("Version", "1.5")
	w("Name", EscapeString(oneLine(a.Name)))
	if c := oneLine(a.Comment); c != "" {
		w("Comment", EscapeString(c))
	}
	w("Exec", EscapeString(QuoteExecArg(a.AppImage)+" %U"))
	if a.Icon != "" {
		w("Icon", EscapeString(a.Icon))
	}
	w("Terminal", "false")
	if len(a.Categories) > 0 {
		w("Categories", strings.Join(a.Categories, ";")+";")
	}
	w(KeyManaged, "true")
	w(KeyAppImage, EscapeString(a.AppImage))
	return []byte(b.String())
}

// RenderMask produces a Hidden=true entry that hides same-ID entries in
// lower-precedence directories (e.g. /usr/share/applications) for this user.
func RenderMask(name string, masks []string) []byte {
	var b strings.Builder
	b.WriteString("[Desktop Entry]\n")
	b.WriteString("Type=Application\n")
	b.WriteString("Name=" + EscapeString(oneLine(name)) + "\n")
	b.WriteString("Exec=true\n")
	b.WriteString("Hidden=true\n")
	b.WriteString(KeyManaged + "=true\n")
	if len(masks) > 0 {
		esc := make([]string, len(masks))
		for i, m := range masks {
			esc[i] = strings.ReplaceAll(EscapeString(m), ";", `\;`)
		}
		b.WriteString(KeyMasks + "=" + strings.Join(esc, ";") + ";\n")
	}
	return []byte(b.String())
}

func oneLine(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s))
}

// EscapeString applies the spec's escapes for string values.
func EscapeString(s string) string {
	var b strings.Builder
	for i, r := range s {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\t':
			b.WriteString(`\t`)
		case '\r':
			b.WriteString(`\r`)
		case ' ':
			if i == 0 {
				b.WriteString(`\s`)
			} else {
				b.WriteRune(r)
			}
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// UnescapeString reverses EscapeString. Unknown escapes are kept verbatim.
func UnescapeString(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i == len(s)-1 {
			b.WriteByte(s[i])
			continue
		}
		i++
		switch s[i] {
		case 's':
			b.WriteByte(' ')
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case 'r':
			b.WriteByte('\r')
		case '\\':
			b.WriteByte('\\')
		default:
			b.WriteByte('\\')
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// splitList splits a raw list value on unescaped semicolons.
func splitList(raw string) []string {
	var out []string
	var cur strings.Builder
	flush := func() {
		if v := strings.TrimSpace(UnescapeString(cur.String())); v != "" {
			out = append(out, v)
		}
		cur.Reset()
	}
	for i := 0; i < len(raw); i++ {
		switch {
		case raw[i] == '\\' && i+1 < len(raw) && raw[i+1] == ';':
			cur.WriteByte(';')
			i++
		case raw[i] == ';':
			flush()
		default:
			cur.WriteByte(raw[i])
		}
	}
	flush()
	return out
}

// QuoteExecArg quotes one Exec argument per the spec: double quotes, with
// ", `, $ and \ backslash-escaped, and % doubled so it isn't a field code.
// The result still needs EscapeString before being written to a file.
func QuoteExecArg(arg string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range arg {
		switch r {
		case '"', '`', '$', '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case '%':
			b.WriteString("%%")
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// SplitExec splits an (already string-unescaped) Exec value into arguments,
// dropping field codes such as %U.
func SplitExec(exec string) ([]string, error) {
	var args []string
	var cur strings.Builder
	inArg, inQuote := false, false
	push := func() {
		if inArg {
			a := cur.String()
			if !isFieldCode(a) {
				args = append(args, strings.ReplaceAll(a, "%%", "%"))
			}
		}
		cur.Reset()
		inArg = false
	}
	for i := 0; i < len(exec); i++ {
		c := exec[i]
		switch {
		case inQuote && c == '\\' && i+1 < len(exec):
			i++
			cur.WriteByte(exec[i])
		case inQuote && c == '"':
			inQuote = false
		case inQuote:
			cur.WriteByte(c)
		case c == '"':
			inQuote, inArg = true, true
		case c == ' ' || c == '\t' || c == '\n':
			push()
		default:
			inArg = true
			cur.WriteByte(c)
		}
	}
	if inQuote {
		return nil, errors.New("unterminated quote in Exec")
	}
	push()
	return args, nil
}

func isFieldCode(s string) bool {
	return len(s) == 2 && s[0] == '%' && strings.ContainsRune("fFuUdDnNickvm", rune(s[1]))
}

// Slug turns a display name into a desktop file ID stem: lower case, with
// runs of anything other than letters, digits, '.' and '_' replaced by '-'.
// "KiCad 10" becomes "kicad-10", the same ID older teabag versions used.
func Slug(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '_' {
			b.WriteRune(r)
			dash = false
		} else if b.Len() > 0 && !dash {
			b.WriteByte('-')
			dash = true
		}
	}
	return strings.Trim(b.String(), "-.")
}

var archTokens = []string{"x86_64", "x86-64", "amd64", "aarch64", "arm64", "armhf", "armv7", "i386", "i686", "linux"}

// GuessName derives a display name from an AppImage filename by dropping the
// extension and anything from the version or architecture onwards:
// "Obsidian-1.9.14.AppImage" → "Obsidian".
func GuessName(filename string) string {
	base := filepath.Base(filename)
	if strings.HasSuffix(strings.ToLower(base), ".appimage") {
		base = base[:len(base)-len(".appimage")]
	}
	for i := 1; i < len(base); i++ {
		if !strings.ContainsRune("-_. ", rune(base[i])) {
			continue
		}
		rest := strings.ToLower(base[i+1:])
		versionish := rest != "" && (unicode.IsDigit(rune(rest[0])) ||
			(rest[0] == 'v' && len(rest) > 1 && unicode.IsDigit(rune(rest[1]))))
		arch := false
		for _, a := range archTokens {
			if strings.HasPrefix(rest, a) {
				arch = true
				break
			}
		}
		if versionish || arch {
			base = base[:i]
			break
		}
	}
	return strings.TrimSpace(strings.NewReplacer("_", " ").Replace(base))
}

// ParseCategories splits user input on ';' or ',' and drops blanks/duplicates.
func ParseCategories(s string) []string {
	var out []string
	seen := map[string]bool{}
	for c := range strings.FieldsFuncSeq(s, func(r rune) bool { return r == ';' || r == ',' }) {
		c = strings.TrimSpace(c)
		if c != "" && !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	return out
}

// MainCategories are the spec's main categories, shown as suggestions.
var MainCategories = []string{
	"AudioVideo", "Audio", "Video", "Development", "Education", "Game", "Graphics",
	"Network", "Office", "Science", "Settings", "System", "Utility",
}

var additionalCategories = strings.Fields(`
Building Debugger IDE GUIDesigner Profiling RevisionControl Translation Calendar
ContactManagement Database Dictionary Chart Email Finance FlowChart PDA
ProjectManagement Presentation Spreadsheet WordProcessor 2DGraphics
VectorGraphics RasterGraphics 3DGraphics Scanning OCR Photography Publishing
Viewer TextTools DesktopSettings HardwareSettings Printing PackageManager Dialup
InstantMessaging Chat IRCClient Feed FileTransfer HamRadio News P2P RemoteAccess
Telephony TelephonyTools VideoConference WebBrowser WebDevelopment Midi Mixer
Sequencer Tuner TV AudioVideoEditing Player Recorder DiscBurning ActionGame
AdventureGame ArcadeGame BoardGame BlocksGame CardGame KidsGame LogicGame
RolePlaying Shooter Simulation SportsGame StrategyGame Art Construction Music
Languages ArtificialIntelligence Astronomy Biology Chemistry ComputerScience
DataVisualization Economy Electricity Geography Geology Geoscience History
Humanities ImageProcessing Literature Maps Math NumericalAnalysis
MedicalSoftware Physics Robotics Spirituality Sports ParallelComputing Amusement
Archiving Compression Electronics Emulator Engineering FileTools FileManager
TerminalEmulator Filesystem Monitor Security Accessibility Calculator Clock
TextEditor Documentation Adult Core KDE GNOME XFCE DDE GTK Qt Motif Java
ConsoleOnly`)

var registered = func() map[string]bool {
	m := map[string]bool{}
	for _, c := range append(append([]string{}, MainCategories...), additionalCategories...) {
		m[c] = true
	}
	return m
}()

// IsRegisteredCategory reports whether c is a registered category or an X- extension.
func IsRegisteredCategory(c string) bool {
	return registered[c] || strings.HasPrefix(c, "X-")
}
