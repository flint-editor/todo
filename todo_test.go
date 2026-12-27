package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/flint-editor/extension-protocol/go/flintext"
)

func TestScanLine(t *testing.T) {
	tags := NewTags(defaultTags)
	cases := []struct {
		line string
		want []Hit
	}{
		{"// TODO: drop after v2", []Hit{{3, "TODO", "drop after v2"}}},
		{"\t// FIXME clock skew", []Hit{{4, "FIXME", "clock skew"}}},
		{"x := 1 // HACK(mk): sleep", []Hit{{10, "HACK", "(mk) sleep"}}},
		{"# NOTE", []Hit{{2, "NOTE", ""}}},
		{"#TODO tight", []Hit{{1, "TODO", "tight"}}},
		{"/* TODO retry */", []Hit{{3, "TODO", "retry"}}},
		{"/** BUG: races */", []Hit{{4, "BUG", "races"}}},
		{"   * XXX in a block comment", []Hit{{5, "XXX", "in a block comment"}}},
		{"<!-- TODO: markup -->", []Hit{{5, "TODO", "markup"}}},
		{"-- TODO sql", []Hit{{3, "TODO", "sql"}}},
		{"; FIXME asm", []Hit{{2, "FIXME", "asm"}}},
		{"% TODO tex", []Hit{{2, "TODO", "tex"}}},
		{"// - TODO a list item in a comment", []Hit{{5, "TODO", "a list item in a comment"}}},
		{"// @TODO with a mark", []Hit{{4, "TODO", "with a mark"}}},
		{`"""TODO docstring"""`, []Hit{{3, "TODO", "docstring"}}},
		// not comments, or not the word
		{`msg := "TODO is not a comment here"`, nil},
		{"// see the TODO below", nil},
		{"// TODOS and MYTODO and TODO_LIST", nil},
		{"// todo lower case", nil},
		{"x = a - TODO", nil},
		{"x = a * NOTE", nil},
		{"- TODO a Markdown list item", nil},
		{"TODO at the line's start", nil},
		{"", nil},
	}
	for _, c := range cases {
		if got := scanLine(c.line, tags); !reflect.DeepEqual(got, c.want) {
			t.Errorf("scanLine(%q) = %+v, want %+v", c.line, got, c.want)
		}
	}
}

func TestScanText(t *testing.T) {
	text := "a\r\n// TODO one\r\n\n  # FIXME: two\n" + "// TODO " + strings.Repeat("x", 5000) + "\n// NOTE last line without an end"
	got := scanText("p.go", []byte(text), NewTags(defaultTags))
	want := []Item{
		{"p.go", 2, 4, "TODO", "one"},
		{"p.go", 4, 5, "FIXME", "two"},
		{"p.go", 6, 4, "NOTE", "last line without an end"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("scanText = %+v, want %+v", got, want)
	}
}

func TestCommentText(t *testing.T) {
	long := commentText(": " + strings.Repeat("é", 300))
	if len(long) > 204 || !strings.HasSuffix(long, "…") || strings.ContainsRune(long, '\ufffd') {
		t.Errorf("a long text is cut at a character: %d bytes", len(long))
	}
	if got := commentText("(mk)"); got != "(mk)" {
		t.Errorf("only a name: %q", got)
	}
}

func TestTags(t *testing.T) {
	tags := NewTags("TODO  LATER TODO bad-word " + strings.Repeat("X", 30))
	if got := strings.Join(tags.Names, " "); got != "TODO LATER" {
		t.Errorf("names = %q", got)
	}
	if tags.Regex() != `\b(?:TODO|LATER)\b` {
		t.Errorf("regex = %q", tags.Regex())
	}
	if !tags.Has("LATER") || tags.Has("FIXME") || tags.Order("LATER") != 1 || tags.Order("FIXME") != 2 {
		t.Error("Has or Order")
	}
	if got := NewTags(" ").Names; len(got) != 6 {
		t.Errorf("an empty list is the default one: %v", got)
	}
	if _, err := flintext.CompileSearchRegex(NewTags(defaultTags).Regex(), ""); err != nil {
		t.Errorf("the search pattern does not compile: %v", err)
	}
}

func TestGlobEscape(t *testing.T) {
	if got := globEscape("a[1]/b*{c}?.go"); got != "a[[]1]/b[*][{]c}[?].go" {
		t.Errorf("globEscape = %q", got)
	}
}

func TestNextHit(t *testing.T) {
	lines := []int{3, 8, 20}
	for _, c := range []struct {
		from int
		back bool
		want int
	}{{1, false, 0}, {3, false, 1}, {8, false, 2}, {20, false, 0}, {30, false, 0},
		{30, true, 2}, {20, true, 1}, {4, true, 0}, {3, true, 2}, {1, true, 2}} {
		if got := nextHit(lines, c.from, c.back); got != c.want {
			t.Errorf("nextHit(%d, %v) = %d, want %d", c.from, c.back, got, c.want)
		}
	}
	if nextHit(nil, 1, false) != -1 {
		t.Error("an empty list has no next")
	}
}

func TestConfig(t *testing.T) {
	c := NewConfig()
	if scan, marks, view := c.Set("tags", "TODO FIXME HACK XXX BUG NOTE"); scan || marks || view {
		t.Error("the same tags ask for nothing")
	}
	if scan, _, _ := c.Set("tags", "TODO LATER"); !scan || !c.Tags.Has("LATER") {
		t.Error("new tags ask for a scan")
	}
	c.Set("colors", "TODO=#ff0000 LATER=keyword BAD=#12 WORSE=Not_A_Name =x")
	if c.Color("TODO") != "#ff0000" || c.Color("LATER") != "keyword" || c.Color("BAD") != "accent" || len(c.Colors) != 2 {
		t.Errorf("colors = %v", c.Colors)
	}
	if scan, _, _ := c.Set("skip", "gen  docs/**"); !scan || !reflect.DeepEqual(c.Skip, []string{"gen", "docs/**"}) {
		t.Errorf("skip = %v", c.Skip)
	}
	if _, marks, _ := c.Set("marks", "no"); !marks || c.Marks {
		t.Error("marks off")
	}
	if _, _, view := c.Set("group", "tag"); !view || !c.ByTag {
		t.Error("group by tag")
	}
	if scan, _, _ := c.Set("base_branch", " develop "); !scan || c.Base != "develop" {
		t.Errorf("base = %q", c.Base)
	}
}

func TestColors(t *testing.T) {
	for color, want := range map[string]flintext.ViewColor{
		"accent": "accent", "error": "error", "keyword": "accent", "git_added": "success",
		"#e5534b": "error", "#e0823d": "warning", "#3fb8a0": "success", "#6c9ef8": "accent", "#808080": "fg",
	} {
		if got := viewColor(color); got != want {
			t.Errorf("viewColor(%s) = %s, want %s", color, got, want)
		}
	}
	if got := typeBody("#e5534b"); !strings.Contains(got, "background #e5534b24\n") || !strings.Contains(got, "scrollbar #e5534b\n") {
		t.Errorf("typeBody hex = %q", got)
	}
	if got := typeBody("warning"); !strings.Contains(got, "background warning/14\n") {
		t.Errorf("typeBody name = %q", got)
	}
	if typeName("TODO") != "tag-todo" || typeName("Todo") == typeName("TODO") || !flintext.ValidDecorationName(typeName("Fix_Me9")) {
		t.Errorf("typeName: %s %s %s", typeName("TODO"), typeName("Todo"), typeName("Fix_Me9"))
	}
}

func TestParseDiff(t *testing.T) {
	diff := `diff --git a/src/a.go b/src/a.go
index 1..2 100644
--- a/src/a.go
+++ b/src/a.go
@@ -3,0 +4 @@ func x() {
+// TODO one line
@@ -10,2 +11,3 @@
+a
+b
+c
@@ -20,4 +22,0 @@
diff --git a/gone.go b/gone.go
deleted file mode 100644
--- a/gone.go
+++ /dev/null
@@ -1,3 +0,0 @@
diff --git "a/sp ace\t.go" "b/sp ace\t.go"
--- "a/sp ace\t.go"
+++ "b/sp ace\t.go"
@@ -0,0 +1,2 @@
`
	got := parseDiff([]byte(diff))
	want := map[string][]span{"src/a.go": {{4, 4}, {11, 13}}, "sp ace\t.go": {{1, 2}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parseDiff = %v, want %v", got, want)
	}
	b := &Branch{OK: true, added: got, whole: map[string]bool{"new.go": true}}
	for _, c := range []struct {
		path string
		line int
		want bool
	}{{"src/a.go", 4, true}, {"src/a.go", 5, false}, {"src/a.go", 10, false}, {"src/a.go", 11, true}, {"src/a.go", 13, true},
		{"src/a.go", 14, false}, {"new.go", 99, true}, {"other.go", 1, false}} {
		if got := b.Added(c.path, c.line); got != c.want {
			t.Errorf("Added(%s, %d) = %v", c.path, c.line, got)
		}
	}
	var none *Branch
	if none.Added("src/a.go", 4) || (&Branch{}).Added("src/a.go", 4) {
		t.Error("no branch data adds nothing")
	}
}

// gitRepo makes a repository: a base commit on main, then a branch with a commit, an unstaged
// change and an untracked file.
func gitRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	dir := t.TempDir()
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t",
			"GIT_COMMITTER_EMAIL=t@example.com", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_SYSTEM="+os.DevNull)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write("a.go", "package a\n\n// TODO old\nfunc a() {}\n")
	write("sub/b.go", "package sub\n// NOTE old\n")
	write(".gitignore", "ignored/\n")
	run("init", "-q", "-b", "main")
	run("add", "-A")
	run("commit", "-q", "-m", "base")
	run("checkout", "-q", "-b", "feature")
	write("a.go", "package a\n\n// FIXME committed on the branch\n// TODO old\nfunc a() {}\n")
	run("commit", "-q", "-am", "work")
	write("sub/b.go", "package sub\n// NOTE old\n// HACK not committed yet\n")
	write("new.go", "// TODO untracked\n")
	write("ignored/gen.go", "// TODO ignored\n")
	return dir
}

func TestLoadBranch(t *testing.T) {
	dir := gitRepo(t)
	b := loadBranch(dir, "")
	if !b.OK || b.Base != "main" {
		t.Fatalf("branch = %+v", b)
	}
	for _, c := range []struct {
		path string
		line int
		want bool
	}{{"a.go", 3, true}, {"a.go", 4, false}, {"sub/b.go", 2, false}, {"sub/b.go", 3, true}, {"new.go", 1, true}, {"ignored/gen.go", 1, false}} {
		if got := b.Added(c.path, c.line); got != c.want {
			t.Errorf("Added(%s, %d) = %v, want %v", c.path, c.line, got, c.want)
		}
	}
	// a save: the file's lines are read again, the others stay
	if err := os.WriteFile(filepath.Join(dir, "sub", "b.go"), []byte("package sub\n// TODO first now\n// NOTE old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	next := b.clone()
	next.reloadFile(dir, "sub/b.go")
	if !next.Added("sub/b.go", 2) || next.Added("sub/b.go", 3) || !next.Added("a.go", 3) || !next.Added("new.go", 1) {
		t.Errorf("after reloadFile: %v %v", next.added, next.whole)
	}
	if !b.Added("sub/b.go", 3) {
		t.Error("the clone changed the original")
	}
	// the setting names another base: nothing differs from HEAD's own branch but the work tree
	if own := loadBranch(dir, "feature"); !own.OK || own.Added("a.go", 3) || !own.Added("sub/b.go", 2) {
		t.Errorf("against feature: %+v", own)
	}
	if out := loadBranch(t.TempDir(), ""); out.OK || out.Why == "" {
		t.Errorf("outside a repository: %+v", out)
	}
}

func testListing(byTag, onlyBranch bool, hidden ...string) *Listing {
	cfg := NewConfig()
	cfg.ByTag = byTag
	index := map[string][]Item{
		"src/a.go": {{"src/a.go", 4, 4, "TODO", "one"}, {"src/a.go", 11, 4, "FIXME", "two"}},
		"b.py":     {{"b.py", 1, 3, "NOTE", ""}},
		"old.go":   {{"old.go", 1, 4, "LATER", "a tag no longer on the list"}},
	}
	br := &Branch{OK: true, Base: "main", added: map[string][]span{"src/a.go": {{11, 13}}}, whole: map[string]bool{}}
	h := map[string]bool{}
	for _, tag := range hidden {
		h[tag] = true
	}
	return newListing(index, cfg, h, br, onlyBranch, "/proj")
}

func patchText(t *testing.T, p *flintext.Patch) string {
	t.Helper()
	b, err := p.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestListing(t *testing.T) {
	l := testListing(false, false)
	if l.Total != 3 || l.Files != 2 || l.Added != 1 || len(l.Items) != 3 || l.Items[0].Path != "b.py" {
		t.Errorf("listing = %+v", l)
	}
	if got := l.Summary(); got != "3 in 2 files · 1 new vs main" {
		t.Errorf("summary = %q", got)
	}
	if got := l.StatusText(); got != "$(list) TODO 3 · +1" {
		t.Errorf("status = %q", got)
	}
	only := testListing(false, true)
	if len(only.Items) != 1 || only.Items[0].Tag != "FIXME" || only.Summary() != "1 new vs main · 3 in all" {
		t.Errorf("only the branch's: %+v %q", only.Items, only.Summary())
	}
	hid := testListing(false, true, "FIXME")
	if len(hid.Items) != 0 || hid.Total != 2 || !strings.HasSuffix(hid.Summary(), "FIXME hidden") || !strings.Contains(hid.Empty(), "added on this branch") {
		t.Errorf("hidden: %+v %q %q", hid.Items, hid.Summary(), hid.Empty())
	}
	l.Branch = &Branch{Why: "not in a Git repository"}
	l.OnlyBranch, l.Items = true, nil
	if got := l.Empty(); got != "Nothing to compare with: not in a Git repository" {
		t.Errorf("empty = %q", got)
	}
}

func TestGroups(t *testing.T) {
	byFile := testListing(false, false).Groups()
	if len(byFile) != 2 || byFile[0].id != "f:b.py" || byFile[1].id != "f:src/a.go" || len(byFile[1].items) != 2 {
		t.Fatalf("by file: %+v", byFile)
	}
	byTag := testListing(true, false).Groups()
	var ids []string
	for _, g := range byTag {
		ids = append(ids, g.id)
	}
	if got := strings.Join(ids, " "); got != "t:TODO t:FIXME t:NOTE" {
		t.Errorf("by tag, in the settings' order: %s", got)
	}
}

func TestTreePatch(t *testing.T) {
	l := testListing(false, false)
	ps, state := l.TreePatches(nil, false)
	text := patchText(t, ps[0])
	for _, want := range []string{"3 in 2 files · 1 new vs main", "f:src/a.go", "i:src/a.go:11:4", "FIXME two", "icon plus error", "icon dot accent",
		"open 4 4 " + itoa(len(filepath.Join("/proj", "src", "a.go"))), "action group list title", "Group by Tag"} {
		if !strings.Contains(text, want) {
			t.Errorf("the tree lacks %q", want)
		}
	}
	// nothing changed: no rows are sent again
	ps, state = l.TreePatches(state, false)
	if text := patchText(t, ps[0]); strings.Contains(text, "kids ") || strings.Contains(text, "i:src/a.go") {
		t.Errorf("an unchanged tree sends rows again:\n%s", text)
	}
	// one file's rows changed: only that group, and its header's count
	l.Items = append(l.Items, Item{"src/a.go", 20, 4, "HACK", "three"})
	ps, state = l.TreePatches(state, false)
	text = patchText(t, ps[0])
	if !strings.Contains(text, "HACK three") || !strings.Contains(text, "set ") || strings.Contains(text, "i:b.py:1:3") {
		t.Errorf("a changed group alone is sent:\n%s", text)
	}
	// another grouping: the whole tree
	l.Config.ByTag = true
	ps, state = l.TreePatches(state, false)
	if text := patchText(t, ps[0]); !strings.Contains(text, "t:TODO") || !strings.Contains(text, "src/a.go:4") || !strings.Contains(text, "Group by File") {
		t.Errorf("by tag:\n%s", text)
	}
	// nothing to show
	empty := testListing(false, false, "TODO", "FIXME", "NOTE")
	ps, state = empty.TreePatches(state, false)
	if text := patchText(t, ps[0]); !strings.Contains(text, "state empty") || state.order != "" {
		t.Errorf("empty:\n%s", text)
	}
}

// A long list: the groups come without rows and in patches of at most rowChunk rows; a group's
// rows are given when flint asks, 2000 at a time; a changed group is sent again alone.
func TestLongTree(t *testing.T) {
	cfg := NewConfig()
	index := map[string][]Item{}
	for f := 0; f < 4500; f++ {
		p := "pkg/f" + itoa(f+1) + ".go"
		for i := 1; i <= 2; i++ {
			index[p] = append(index[p], Item{p, i, 4, "TODO", "item"})
		}
	}
	for i := 1; i <= 4100; i++ {
		index["big.go"] = append(index["big.go"], Item{"big.go", i, 4, "FIXME", "many in one file"})
	}
	l := newListing(index, cfg, nil, nil, false, "/proj")
	ps, state := l.TreePatches(nil, false)
	if len(ps) != 3 {
		t.Fatalf("4501 groups in %d patches, want 3", len(ps))
	}
	for i, p := range ps {
		text := patchText(t, p)
		if len(text) > 1<<20 || strings.Contains(text, "i:big.go") {
			t.Errorf("patch %d: %d bytes, rows in it: %v", i, len(text), strings.Contains(text, "i:big.go"))
		}
	}
	if text := patchText(t, ps[0]); !strings.Contains(text, " closed\n") || strings.Contains(text, " open\n") {
		t.Error("a long list's groups start collapsed")
	}
	p, ok := state.Children("f:big.go", -1)
	if text := patchText(t, p); !ok || !strings.HasPrefix(text, "1\nkids 8 2000 1 ") || !strings.Contains(text, "i:big.go:2000:4") || strings.Contains(text, "i:big.go:2001:4") {
		t.Errorf("the first rows: %.60q", text)
	}
	p, _ = state.Children("f:big.go", 4000)
	if text := patchText(t, p); !strings.HasPrefix(text, "1\nadd 8 100 0 ") || !strings.Contains(text, "i:big.go:4100:4") {
		t.Errorf("the last rows: %.60q", text)
	}
	if _, ok := state.Children("f:gone.go", -1); ok {
		t.Error("rows of a group that is not there")
	}
	// one file changed: its header and its rows, nothing else
	index["pkg/f7.go"] = append(index["pkg/f7.go"], Item{"pkg/f7.go", 9, 4, "HACK", "new"})
	l = newListing(index, cfg, nil, nil, false, "/proj")
	ps, _ = l.TreePatches(state, false)
	text := patchText(t, ps[0])
	if len(ps) != 1 || !strings.Contains(text, "HACK new") || strings.Contains(text, "f:pkg/f8.go") || len(text) > 4096 {
		t.Errorf("a changed group of a long list: %d patches, %d bytes", len(ps), len(text))
	}
}

func TestTablePatch(t *testing.T) {
	text := patchText(t, testListing(false, false).TablePatch())
	for _, want := range []string{"columns 4", "Where", "src/a.go:11", "added", "color error", "i:b.py:1:3"} {
		if !strings.Contains(text, want) {
			t.Errorf("the table lacks %q", want)
		}
	}
}

func itoa(n int) string {
	s := ""
	for ; n > 0; n /= 10 {
		s = string(rune('0'+n%10)) + s
	}
	return s
}
