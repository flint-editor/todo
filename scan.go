package main

// Finding the tags: which words count (Tags), where one stands in a line (scanLine, scanText) and
// what the comment says after it. A tag counts only where a comment starts right before it
// ("// TODO", "# FIXME:", " * NOTE", "<!-- HACK"), so a TODO inside a sentence or a string is left
// alone.

import (
	"sort"
	"strings"
)

// Item is one tagged comment. Path is relative to the project, with /; Line and Col are 1-based,
// Col the byte column of the tag.
type Item struct {
	Path string
	Line int
	Col  int
	Tag  string
	Text string
}

// Tags is the tag list in the user's order.
type Tags struct {
	Names []string
	index map[string]int
}

// defaultTags is the list without settings.
const defaultTags = "TODO FIXME HACK XXX BUG NOTE"

// NewTags reads a space separated list: words of letters, digits and _, at most 32 of 24 bytes,
// each once. An empty list is the default one.
func NewTags(list string) Tags {
	t := Tags{index: map[string]int{}}
	for _, w := range strings.Fields(list) {
		if len(w) > 24 || len(t.Names) == 32 || !isWord(w) {
			continue
		}
		if _, dup := t.index[w]; dup {
			continue
		}
		t.index[w] = len(t.Names)
		t.Names = append(t.Names, w)
	}
	if len(t.Names) == 0 {
		return NewTags(defaultTags)
	}
	return t
}

// Order is the tag's place in the list, or a place after every listed tag.
func (t Tags) Order(tag string) int {
	if i, ok := t.index[tag]; ok {
		return i
	}
	return len(t.Names)
}

// Has reports whether tag is on the list.
func (t Tags) Has(tag string) bool {
	_, ok := t.index[tag]
	return ok
}

// Regex is the search pattern: any of the tags as a whole word.
func (t Tags) Regex() string {
	return `\b(?:` + strings.Join(t.Names, "|") + `)\b`
}

func isWord(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !wordByte(s[i]) {
			return false
		}
	}
	return true
}

func wordByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= 0x80
}

// commentLeaders start a comment in some language.
var commentLeaders = []string{"<!--", `"""`, "'''", "//", "/*", "--", "{-", "(*", "#", ";", "%"}

func endsInLeader(s string) bool {
	for _, l := range commentLeaders {
		if strings.HasSuffix(s, l) {
			return true
		}
	}
	return false
}

// afterLeader reports whether before, the line up to a tag, ends in a comment's start: a leader,
// then nothing but spaces and the marks people put before a tag ("// TODO", "#!FIXME", "/** NOTE",
// "// - TODO", "-- @todo"). A line that holds only a * before the tag is a block comment's.
func afterLeader(before string) bool {
	s := strings.TrimRight(before, " \t!@:")
	if endsInLeader(s) {
		return true
	}
	s2 := strings.TrimRight(s, " \t*-")
	marks := s[len(s2):]
	if marks == "" {
		return false
	}
	if endsInLeader(s2) || strings.HasSuffix(s2, "/") && strings.HasPrefix(marks, "*") {
		return true
	}
	return s2 == "" && strings.Contains(marks, "*")
}

// commentText is what the comment says after its tag: "(name)" kept, the colon or dash after the
// tag and a block comment's end dropped, at most 200 bytes.
func commentText(rest string) string {
	s := strings.TrimLeft(rest, " \t")
	who := ""
	if strings.HasPrefix(s, "(") {
		if end := strings.IndexByte(s, ')'); end > 0 && end < 40 {
			who, s = s[:end+1], s[end+1:]
		}
	}
	s = strings.TrimLeft(s, " \t:-")
	for _, end := range []string{"*/", "-->", "*)", "-}", `"""`, "'''"} {
		if i := strings.Index(s, end); i >= 0 {
			s = s[:i]
		}
	}
	s = strings.TrimSpace(s)
	if who != "" {
		if s == "" {
			s = who
		} else {
			s = who + " " + s
		}
	}
	if len(s) > 200 {
		cut := 200
		for cut > 0 && s[cut]&0xc0 == 0x80 {
			cut--
		}
		s = s[:cut] + "…"
	}
	return s
}

// Hit is a tag found in a line: its 0-based byte offset, the tag and the comment's text.
type Hit struct {
	At   int
	Tag  string
	Text string
}

// scanLine finds the tags of one line, left to right.
func scanLine(line string, tags Tags) []Hit {
	var hits []Hit
	for i := 0; i < len(line); {
		if !(line[i] >= 'A' && line[i] <= 'Z' || line[i] >= 'a' && line[i] <= 'z' || line[i] == '_') || i > 0 && wordByte(line[i-1]) {
			i++
			continue
		}
		j := i
		for j < len(line) && wordByte(line[j]) {
			j++
		}
		if w := line[i:j]; tags.Has(w) && afterLeader(line[:i]) {
			hits = append(hits, Hit{At: i, Tag: w, Text: commentText(line[j:])})
		}
		i = j
	}
	return hits
}

// scanText finds the tags of a whole text as items of path. Lines over 4096 bytes are not read
// (generated or minified text).
func scanText(path string, text []byte, tags Tags) []Item {
	var items []Item
	line := 1
	for len(text) > 0 {
		end := 0
		for end < len(text) && text[end] != '\n' {
			end++
		}
		l := text[:end]
		if end < len(text) {
			text = text[end+1:]
		} else {
			text = nil
		}
		if n := len(l); n > 0 && l[n-1] == '\r' {
			l = l[:n-1]
		}
		if len(l) <= 4096 {
			for _, h := range scanLine(string(l), tags) {
				items = append(items, Item{Path: path, Line: line, Col: h.At + 1, Tag: h.Tag, Text: h.Text})
			}
		}
		line++
	}
	return items
}

// sortItems orders items by path, line and column.
func sortItems(items []Item) {
	sort.Slice(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Col < b.Col
	})
}

// globEscape makes a path a glob that matches only it: the glob characters as one-byte sets.
func globEscape(path string) string {
	var b strings.Builder
	for i := 0; i < len(path); i++ {
		switch c := path[i]; c {
		case '*', '?', '[', '{':
			b.WriteByte('[')
			b.WriteByte(c)
			b.WriteByte(']')
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// nextHit is the index in lines (sorted) of the first line after from, or before it when back;
// it wraps around. -1 for an empty list.
func nextHit(lines []int, from int, back bool) int {
	if len(lines) == 0 {
		return -1
	}
	if back {
		for i := len(lines) - 1; i >= 0; i-- {
			if lines[i] < from {
				return i
			}
		}
		return len(lines) - 1
	}
	for i, l := range lines {
		if l > from {
			return i
		}
	}
	return 0
}
