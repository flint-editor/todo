package main

// The settings ([settings] in extension.ini) and what they turn into: the tag list, a color per
// tag for the editor's marks (a decoration type) and for the list (a view color), the globs to
// skip.

import (
	"strconv"
	"strings"

	"github.com/flint-editor/extension-protocol/go/flintext"
)

const defaultColors = "TODO=accent FIXME=error HACK=warning XXX=warning BUG=error NOTE=success"
const defaultSkip = "vendor third_party *.min.js *.min.css"

// Config is the settings as the extension uses them.
type Config struct {
	Tags   Tags
	Colors map[string]string // tag: a theme color name or #rrggbb
	Skip   []string          // globs left out of the search
	Base   string            // the base branch; "" finds it
	Marks  bool
	ByTag  bool
}

// NewConfig is the settings' defaults.
func NewConfig() *Config {
	return &Config{Tags: NewTags(defaultTags), Colors: parseColors(defaultColors), Skip: strings.Fields(defaultSkip), Marks: true}
}

// Set takes one setting event. scan reports that the project must be searched again, marks that
// the editor's marks changed, view that only the list did.
func (c *Config) Set(key, value string) (scan, marks, view bool) {
	switch key {
	case "tags":
		t := NewTags(value)
		if strings.Join(t.Names, " ") == strings.Join(c.Tags.Names, " ") {
			return
		}
		c.Tags = t
		return true, true, true
	case "colors":
		c.Colors = parseColors(value)
		return false, true, true
	case "skip":
		skip := parseSkip(value)
		if strings.Join(skip, "\n") == strings.Join(c.Skip, "\n") {
			return
		}
		c.Skip = skip
		return true, false, false
	case "base_branch":
		if c.Base == strings.TrimSpace(value) {
			return
		}
		c.Base = strings.TrimSpace(value)
		return true, false, false
	case "marks":
		on := value == "yes"
		if on == c.Marks {
			return
		}
		c.Marks = on
		return false, true, false
	case "group":
		c.ByTag = value == "tag"
		return false, false, true
	}
	return
}

// parseColors reads "TAG=COLOR ..." pairs; a color that is neither #rrggbb nor a name is left out.
func parseColors(s string) map[string]string {
	m := map[string]string{}
	for _, pair := range strings.Fields(s) {
		tag, color, ok := strings.Cut(pair, "=")
		if !ok || !isWord(tag) || !validColor(color) {
			continue
		}
		m[tag] = color
	}
	return m
}

func validColor(c string) bool {
	if strings.HasPrefix(c, "#") {
		if len(c) != 7 {
			return false
		}
		_, err := strconv.ParseUint(c[1:], 16, 32)
		return err == nil
	}
	if c == "" || len(c) > 40 {
		return false
	}
	for i := 0; i < len(c); i++ {
		if !(c[i] == '_' || c[i] >= 'a' && c[i] <= 'z' || c[i] >= '0' && c[i] <= '9') {
			return false
		}
	}
	return true
}

// parseSkip reads the globs to leave out: at most 48, none with a line break.
func parseSkip(s string) []string {
	var out []string
	for _, g := range strings.Fields(s) {
		if len(g) <= 512 && len(out) < 48 {
			out = append(out, g)
		}
	}
	return out
}

// Color is the tag's color: the setting's, else the accent.
func (c *Config) Color(tag string) string {
	if v, ok := c.Colors[tag]; ok {
		return v
	}
	return "accent"
}

// typeName is the tag's decoration type: tag-todo. Names are a-z, 0-9, _ and -, so other bytes
// are written as their hex.
func typeName(tag string) string {
	var b strings.Builder
	b.WriteString("tag-")
	for i := 0; i < len(tag); i++ {
		switch ch := tag[i]; {
		case ch >= 'A' && ch <= 'Z':
			b.WriteByte(ch + 'a' - 'A')
		case ch >= 'a' && ch <= 'z':
			// a lower-case tag must not share TAG's type
			b.WriteByte('_')
			b.WriteByte(ch)
		case ch >= '0' && ch <= '9', ch == '_':
			b.WriteByte(ch)
		default:
			b.WriteString(strconv.FormatUint(uint64(ch), 16))
		}
	}
	if b.Len() > 40 {
		return b.String()[:40]
	}
	return b.String()
}

// typeBody is a tag's decoration style: the word in its color on a tint of it, and a tick in
// the scrollbar.
func typeBody(color string) string {
	tint := color + "/14"
	if strings.HasPrefix(color, "#") {
		tint = color + "24"
	}
	return "color " + color + "\nbackground " + tint + "\nscrollbar " + color + "\ngrow none\npriority 60\n"
}

// viewColor is the color's name for a list row: a view color as it is, a theme color by what it
// is for, #rrggbb by its hue (reds error, yellows warning, greens success, the rest accent).
func viewColor(color string) flintext.ViewColor {
	switch color {
	case "fg", "muted", "accent", "error", "warning", "success":
		return flintext.ViewColor(color)
	case "git_added", "inserted", "string":
		return flintext.ViewSuccess
	case "git_deleted", "deleted":
		return flintext.ViewError
	case "git_modified", "number", "constant":
		return flintext.ViewWarning
	}
	if !strings.HasPrefix(color, "#") || len(color) != 7 {
		return flintext.ViewAccent
	}
	v, _ := strconv.ParseUint(color[1:], 16, 32)
	r, g, b := int(v>>16&255), int(v>>8&255), int(v&255)
	max, min := r, r
	for _, x := range []int{g, b} {
		if x > max {
			max = x
		}
		if x < min {
			min = x
		}
	}
	if max-min < 24 {
		return flintext.ViewFg
	}
	var hue int
	switch max {
	case r:
		hue = (60*(g-b)/(max-min) + 360) % 360
	case g:
		hue = 60*(b-r)/(max-min) + 120
	default:
		hue = 60*(r-g)/(max-min) + 240
	}
	switch {
	case hue < 20 || hue >= 330:
		return flintext.ViewError
	case hue < 70:
		return flintext.ViewWarning
	case hue < 190:
		return flintext.ViewSuccess
	}
	return flintext.ViewAccent
}
