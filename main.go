// TODO for flint: lists the TODO, FIXME, HACK, XXX, BUG and NOTE comments of the open project.
//
// flint searches the project for the tags (feature files, search-text), so ignored files stay
// out and unsaved text counts; this program keeps only the lines where a tag starts a comment
// (scan.go). A saved or edited file is searched again alone. The list is two retained views
// (view.go): a tree in the panel bar's sidebar, by file or by tag, and a table in the bottom
// panel. Tags in open documents are decorations (a type per tag). "Added on this branch" comes
// from git, which the program runs itself (git.go).
//
// Protocol: https://github.com/flint-editor/extension-protocol (v1 and v1.1).
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/flint-editor/extension-protocol/go/flintext"
)

const (
	maxMatches = 20000   // search-text's cap
	maxDocSize = 4 << 20 // a document over this gets no marks
	editPause  = 600 * time.Millisecond
)

// docState is an open document: where it is, and the tags its text has.
type docState struct {
	path  string            // absolute; "" for an untitled one
	rel   string            // relative to the project with /; "" outside it
	lines []int             // the lines with a tag, sorted (Next and Previous)
	cols  []int             // their columns
	sent  map[string]string // decoration type: what its ranges were last
	timer *time.Timer
	known bool // scanned at least once
}

type todo struct {
	ext     *flintext.Ext
	project string

	mu         sync.Mutex
	cfg        *Config
	started    bool
	index      map[string][]Item // by path
	limit      bool
	scanned    bool
	branch     *Branch
	head       string // HEAD when the branch was last read
	onlyBranch bool
	hidden     map[string]bool
	docs       map[flintext.Doc]*docState
	active     flintext.Doc
	cursor     flintext.Pos
	tree, list flintext.View
	treeSent   *treeState
	status     string
	types      map[string]string // registered decoration types: their bodies

	// work waiting for the worker
	wantScan  bool
	wantFiles map[string]bool
	wantGit   bool
	gitFiles  map[string]bool
	working   bool
	scanning  bool
	kick      chan struct{}

	renderMu sync.Mutex // one render at a time, in order
	typeMu   sync.Mutex
}

func newTodo() *todo {
	return &todo{cfg: NewConfig(), index: map[string][]Item{}, hidden: map[string]bool{}, docs: map[flintext.Doc]*docState{},
		types: map[string]string{}, wantFiles: map[string]bool{}, gitFiles: map[string]bool{}, kick: make(chan struct{}, 1)}
}

// Ready: the settings follow, then the open documents and the views. The first scan waits a
// moment so it runs once, with the settings in.
func (t *todo) Ready(ext *flintext.Ext, project string) {
	t.ext, t.project = ext, project
	go t.worker()
	time.AfterFunc(150*time.Millisecond, t.start)
}

func (t *todo) start() {
	t.mu.Lock()
	t.started = true
	t.wantScan, t.wantGit = true, true
	docs := t.docIDs()
	t.mu.Unlock()
	t.wake()
	for _, d := range docs {
		t.markDoc(d)
	}
}

func (t *todo) docIDs() []flintext.Doc {
	ids := make([]flintext.Doc, 0, len(t.docs))
	for d := range t.docs {
		ids = append(ids, d)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func (t *todo) wake() {
	select {
	case t.kick <- struct{}{}:
	default:
	}
}

// ---------------------------------------------------------------- commands

func (t *todo) Invoke(ext *flintext.Ext, inv flintext.Invocation) {
	switch inv.Name() {
	case "show":
		t.show("todo")
	case "list":
		t.show("list")
	case "next":
		go t.step(inv.Doc, false)
	case "previous":
		go t.step(inv.Doc, true)
	case "refresh":
		t.refresh()
	case "toggle_group":
		t.mu.Lock()
		t.cfg.ByTag = !t.cfg.ByTag
		t.mu.Unlock()
		go t.render()
	case "toggle_branch":
		t.mu.Lock()
		t.onlyBranch = !t.onlyBranch
		t.mu.Unlock()
		go t.render()
	case "choose_tags":
		go t.chooseTags()
	}
}

// Run is how a flint without command-args runs commands.
func (t *todo) Run(ext *flintext.Ext, command string, doc flintext.Doc) {
	t.Invoke(ext, flintext.Invocation{Command: command, Doc: doc})
}

func (t *todo) show(name string) {
	if _, err := t.ext.ShowView(name, true); err != nil {
		t.ext.Logf("show %s: %v", name, err)
	}
}

func (t *todo) refresh() {
	t.mu.Lock()
	t.wantScan, t.wantGit = true, true
	t.mu.Unlock()
	t.wake()
	go t.render() // the busy bar
}

// chooseTags asks which tag to show or hide, in the palette.
func (t *todo) chooseTags() {
	t.mu.Lock()
	tags := append([]string(nil), t.cfg.Tags.Names...)
	count := map[string]int{}
	for _, items := range t.index {
		for _, it := range items {
			count[it.Tag]++
		}
	}
	rows := make([]string, len(tags))
	for i, tag := range tags {
		state := "shown"
		if t.hidden[tag] {
			state = "hidden"
		}
		rows[i] = fmt.Sprintf("%s  (%d, %s)", tag, count[tag], state)
	}
	t.mu.Unlock()
	n, err := t.ext.Choose("Show or hide a tag", rows)
	if err != nil || n < 0 || n >= len(tags) {
		return
	}
	t.mu.Lock()
	t.hidden[tags[n]] = !t.hidden[tags[n]]
	t.mu.Unlock()
	t.render()
}

// step moves the cursor to the next or previous tag of the document, around its ends.
func (t *todo) step(doc flintext.Doc, back bool) {
	t.mu.Lock()
	if doc == 0 {
		doc = t.active
	}
	d := t.docs[doc]
	known := d != nil && d.known
	t.mu.Unlock()
	if d == nil {
		t.ext.Toast("No document")
		return
	}
	if !known {
		t.markDoc(doc)
	}
	t.mu.Lock()
	from := 0
	if t.active == doc {
		from = t.cursor.Line
	}
	i := nextHit(d.lines, from, back)
	var at flintext.Pos
	if i >= 0 {
		at = flintext.Pos{Line: d.lines[i], Col: d.cols[i]}
	}
	t.mu.Unlock()
	if i < 0 {
		t.ext.Toast("No " + strings.Join(t.tagNames(), ", ") + " in this file")
		return
	}
	if err := t.ext.Select(doc, flintext.Range{Start: at, End: at}); err != nil {
		t.ext.Logf("select: %v", err)
		return
	}
	if t.ext.Has(flintext.FeatureReveal) {
		t.ext.Reveal(doc, at, flintext.RevealCenterIfOutside)
	}
}

func (t *todo) tagNames() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]string(nil), t.cfg.Tags.Names...)
}

// ---------------------------------------------------------------- events

func argInt(ev flintext.Event, i int) int64 {
	if i >= len(ev.Args) {
		return 0
	}
	v, _ := strconv.ParseInt(ev.Args[i], 10, 64)
	return v
}

func (t *todo) Event(ext *flintext.Ext, ev flintext.Event) {
	switch ev.Name {
	case "setting":
		if key, value, ok := flintext.ParseSetting(ev); ok {
			t.setting(key, value)
		}
	case "opened":
		if o, ok := flintext.ParseOpened(ev); ok {
			t.mu.Lock()
			t.docs[o.Doc] = &docState{path: o.Path, rel: t.relative(o.Path), sent: map[string]string{}}
			started := t.started
			t.mu.Unlock()
			if started {
				go t.markDoc(o.Doc)
			}
		}
	case "changed":
		// while typing: one look at the text once the typing pauses
		doc := flintext.Doc(argInt(ev, 0))
		t.mu.Lock()
		if d := t.docs[doc]; d != nil {
			if d.timer != nil {
				d.timer.Stop()
			}
			d.timer = time.AfterFunc(editPause, func() { t.docChanged(doc, false) })
		}
		t.mu.Unlock()
	case "saved":
		go t.docChanged(flintext.Doc(argInt(ev, 0)), true)
	case "closed":
		doc := flintext.Doc(argInt(ev, 0))
		t.mu.Lock()
		d := t.docs[doc]
		delete(t.docs, doc)
		if d != nil {
			if d.timer != nil {
				d.timer.Stop()
			}
			if d.rel != "" && t.started {
				// unsaved text that was searched is gone: the file's own text again
				t.wantFiles[d.rel] = true
			}
		}
		t.mu.Unlock()
		t.wake()
	case "active":
		t.mu.Lock()
		t.active = flintext.Doc(argInt(ev, 0))
		t.mu.Unlock()
	case "cursor":
		if doc, pos, ok := flintext.ParseCursor(ev); ok {
			t.mu.Lock()
			t.active, t.cursor = doc, pos
			t.mu.Unlock()
		}
	case "git":
		if flintext.IsGitChanged(ev) {
			t.mu.Lock()
			t.wantGit = true
			t.mu.Unlock()
			t.wake()
		}
	}
}

// relative is path inside the project, with /; "" for a path outside it or none.
func (t *todo) relative(path string) string {
	if path == "" || t.project == "" {
		return ""
	}
	rel, err := filepath.Rel(t.project, path)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	return filepath.ToSlash(rel)
}

func (t *todo) setting(key, value string) {
	t.mu.Lock()
	scan, marks, view := t.cfg.Set(key, value)
	started := t.started
	if scan && started {
		t.wantScan, t.wantGit = true, true
	}
	var docs []flintext.Doc
	if marks && started {
		docs = t.docIDs()
	}
	t.mu.Unlock()
	if !started {
		return
	}
	if scan {
		t.wake()
	}
	go func() {
		for _, d := range docs {
			t.markDoc(d)
		}
		if view || marks {
			t.render()
		}
	}()
}

// docChanged looks at an open document again: its marks, and its file in the list. A save also
// changes what the branch added.
func (t *todo) docChanged(doc flintext.Doc, saved bool) {
	t.markDoc(doc)
	t.mu.Lock()
	d := t.docs[doc]
	if d == nil || d.rel == "" || !t.started {
		t.mu.Unlock()
		return
	}
	t.wantFiles[d.rel] = true
	if saved {
		t.gitFiles[d.rel] = true
	}
	t.mu.Unlock()
	t.wake()
}

// ---------------------------------------------------------------- marks in the editor

// ensureTypes registers a decoration type per tag, again when its color changed.
func (t *todo) ensureTypes() {
	t.typeMu.Lock()
	defer t.typeMu.Unlock()
	t.mu.Lock()
	want := map[string]string{}
	for _, tag := range t.cfg.Tags.Names {
		want[typeName(tag)] = typeBody(t.cfg.Color(tag))
	}
	t.mu.Unlock()
	for name, body := range want {
		if t.types[name] == body {
			continue
		}
		if err := t.ext.DecorationType(name, body); err != nil {
			t.ext.Logf("decoration type %s: %v", name, err)
			// a color the theme does not have: the accent instead
			if err := t.ext.DecorationType(name, typeBody("accent")); err != nil {
				continue
			}
		}
		t.types[name] = body
	}
}

// markDoc reads a document's text, remembers where its tags are and decorates them.
func (t *todo) markDoc(doc flintext.Doc) {
	text, version, err := t.ext.Text(doc)
	if err != nil {
		return
	}
	t.mu.Lock()
	d := t.docs[doc]
	tags, marks := t.cfg.Tags, t.cfg.Marks && t.ext.Has(flintext.FeatureDecorations)
	t.mu.Unlock()
	if d == nil {
		return
	}
	var items []Item
	if len(text) <= maxDocSize {
		items = scanText("", text, tags)
	}
	if marks {
		t.ensureTypes()
	}
	byTag := map[string][]flintext.DecorationRange{}
	sig := map[string]string{}
	lines, cols := make([]int, len(items)), make([]int, len(items))
	for i, it := range items {
		lines[i], cols[i] = it.Line, it.Col
		if !marks {
			continue
		}
		name := typeName(it.Tag)
		start := flintext.Pos{Line: it.Line, Col: it.Col}
		byTag[name] = append(byTag[name], flintext.DecorationRange{
			Range: flintext.Range{Start: start, End: flintext.Pos{Line: it.Line, Col: it.Col + len(it.Tag)}}})
		sig[name] += fmt.Sprintf("%d:%d ", it.Line, it.Col)
	}
	t.mu.Lock()
	d.lines, d.cols, d.known = lines, cols, true
	var send []string
	for _, tag := range tags.Names {
		if name := typeName(tag); d.sent[name] != sig[name] {
			send = append(send, name)
		}
	}
	// types of tags that are no longer on the list
	for name, was := range d.sent {
		if _, ok := sig[name]; !ok && was != "" && !contains(send, name) {
			send = append(send, name)
		}
	}
	t.mu.Unlock()
	for _, name := range send {
		if err := t.ext.Decorate(doc, version, name, 0, 0, byTag[name]); err != nil {
			var fe *flintext.Error
			if !errors.As(err, &fe) || fe.Code != "stale" && fe.Code != "nodoc" {
				t.ext.Logf("decorate %s: %v", name, err)
			}
			continue // a later change marks it again
		}
		t.mu.Lock()
		d.sent[name] = sig[name]
		t.mu.Unlock()
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------- the worker: searches and git

// worker does what is asked for, one thing at a time, then shows the result: a whole scan, single
// files, what the branch added.
func (t *todo) worker() {
	for range t.kick {
		for {
			t.mu.Lock()
			scan, git := t.wantScan, t.wantGit
			var files, gitFiles []string
			if scan {
				t.wantFiles = map[string]bool{}
			} else {
				for f := range t.wantFiles {
					files = append(files, f)
				}
				t.wantFiles = map[string]bool{}
			}
			if !git {
				for f := range t.gitFiles {
					gitFiles = append(gitFiles, f)
				}
			}
			t.gitFiles = map[string]bool{}
			t.wantScan, t.wantGit = false, false
			if !scan && !git && len(files) == 0 && len(gitFiles) == 0 {
				t.working = false
				t.mu.Unlock()
				break
			}
			t.working = true
			cfg := *t.cfg
			branch := t.branch
			t.mu.Unlock()

			if git {
				// a checkout or a commit moved HEAD: the files changed with it
				b := loadBranch(t.project, cfg.Base)
				head, _ := gitHead(t.project)
				t.mu.Lock()
				if t.head != "" && head != t.head && !scan {
					t.wantScan = true
				}
				t.branch, t.head = b, head
				t.mu.Unlock()
			} else if len(gitFiles) > 0 && branch != nil {
				next := branch.clone()
				for _, f := range gitFiles {
					next.reloadFile(t.project, f)
				}
				t.mu.Lock()
				t.branch = next
				t.mu.Unlock()
			}
			if scan {
				t.mu.Lock()
				t.scanning = true
				t.mu.Unlock()
				t.render() // the busy bar while a long search runs
				found, limit, err := t.search(&cfg, nil)
				if err != nil {
					t.ext.Logf("search: %v", err)
				}
				t.mu.Lock()
				if err == nil {
					t.index, t.limit = found, limit
				}
				t.scanning, t.scanned = false, true
				t.mu.Unlock()
			}
			sort.Strings(files)
			for _, f := range files {
				found, _, err := t.search(&cfg, []string{globEscape(f)})
				if err != nil {
					t.ext.Logf("search %s: %v", f, err)
					continue
				}
				t.mu.Lock()
				if items := found[f]; len(items) > 0 {
					t.index[f] = items
				} else {
					delete(t.index, f)
				}
				t.mu.Unlock()
			}
		}
		t.render()
	}
}

func gitHead(dir string) (string, error) {
	out, err := git(dir, "rev-parse", "--symbolic-full-name", "HEAD", "HEAD")
	return strings.TrimSpace(string(out)), err
}

// search asks flint for the tags' lines (in the files include names, or everywhere) and keeps
// the ones in comments. limit says the search stopped at its cap.
func (t *todo) search(cfg *Config, include []string) (map[string][]Item, bool, error) {
	if !t.ext.Has(flintext.FeatureFiles) {
		return nil, false, errors.New("this flint has no search-text (feature files)")
	}
	found := map[string][]Item{}
	seen := map[string]bool{}
	onBatch := func(files []flintext.FoundFile) bool {
		for _, f := range files {
			for _, m := range f.Matches {
				at := m.Col - m.Pre
				for _, h := range scanLine(m.Text, cfg.Tags) {
					if h.At != at {
						continue
					}
					it := Item{Path: f.Path, Line: m.Line, Col: m.Col, Tag: h.Tag, Text: h.Text}
					if id := itemID(it); !seen[id] {
						seen[id] = true
						found[f.Path] = append(found[f.Path], it)
					}
				}
			}
		}
		return true
	}
	q := flintext.FileQuery{Folder: 1, Max: maxMatches, Include: include, Exclude: cfg.Skip}
	limit := false
	run := func(p flintext.Pattern, flags int) error {
		q.Flags = flags
		for try := 0; ; try++ {
			done, err := t.ext.SearchTextContext(context.Background(), p, q, onBatch)
			var fe *flintext.Error
			if errors.As(err, &fe) && fe.Code == "busy" && try < 20 {
				time.Sleep(150 * time.Millisecond) // another search of ours or of others is running
				continue
			}
			if err == nil && done.Status == "limit" {
				limit = true
			}
			return err
		}
	}
	program, err := flintext.CompileSearchRegex(cfg.Tags.Regex(), "")
	if err == nil {
		err = run(flintext.Pattern{Program: program}, 0)
	}
	if err != nil {
		// no regex here: each tag as a whole word
		t.ext.Logf("regex search: %v; searching each tag", err)
		for _, tag := range cfg.Tags.Names {
			if err = run(flintext.Pattern{Literal: tag}, flintext.SearchWholeWord); err != nil {
				return nil, false, err
			}
		}
	}
	for _, items := range found {
		sortItems(items)
	}
	return found, limit, nil
}

// ---------------------------------------------------------------- the views

func (t *todo) ViewOpen(ext *flintext.Ext, open flintext.ViewOpen) {
	t.mu.Lock()
	switch open.Name {
	case "todo":
		t.tree, t.treeSent = open.View, nil
	case "list":
		t.list = open.View
	}
	scanned := t.scanned
	t.mu.Unlock()
	if scanned {
		go t.render()
	}
}

func (t *todo) ViewEvent(ext *flintext.Ext, view flintext.View, ev flintext.RetainedEvent) {
	if ev.Kind != "action" {
		return // a row's click opens its file: flint does that from the open record
	}
	switch ev.Key {
	case "group":
		t.Invoke(ext, flintext.Invocation{Command: "todo.toggle_group"})
	case "branch":
		t.Invoke(ext, flintext.Invocation{Command: "todo.toggle_branch"})
	case "tags":
		t.Invoke(ext, flintext.Invocation{Command: "todo.choose_tags"})
	case "refresh":
		t.refresh()
	}
}

// ViewChildren answers flint asking for the rows of a group of a long list, when it is expanded.
func (t *todo) ViewChildren(ext *flintext.Ext, req flintext.ChildrenRequest) (*flintext.Patch, error) {
	return t.children(req, -1)
}

// ViewMore answers its "Load more" row.
func (t *todo) ViewMore(ext *flintext.Ext, req flintext.ChildrenRequest) (*flintext.Patch, error) {
	return t.children(req, int(req.Have))
}

func (t *todo) children(req flintext.ChildrenRequest, have int) (*flintext.Patch, error) {
	t.mu.Lock()
	state, tree := t.treeSent, t.tree
	t.mu.Unlock()
	if req.View == tree {
		if p, ok := state.Children(string(req.Node), have); ok {
			return p, nil
		}
	}
	// a group that is gone meanwhile: no rows
	if have < 0 {
		return flintext.NewPatch().Kids(req.Node, nil, false), nil
	}
	return flintext.NewPatch().Add(req.Node, nil, false), nil
}

// render sends the views and the status item what the index holds now.
func (t *todo) render() {
	t.renderMu.Lock()
	defer t.renderMu.Unlock()
	t.mu.Lock()
	if !t.scanned {
		tree, list := t.tree, t.list
		t.mu.Unlock()
		for _, v := range []flintext.View{tree, list} {
			if v != 0 {
				t.ext.PatchView(v, flintext.NewPatch().State("loading", "").Busy(true))
			}
		}
		return
	}
	cfg := *t.cfg
	l := newListing(t.index, &cfg, t.hidden, t.branch, t.onlyBranch, t.project)
	l.Limit = t.limit
	tree, list, prev, busy := t.tree, t.list, t.treeSent, t.scanning || t.wantScan
	t.mu.Unlock()

	if tree != 0 {
		patches, next := l.TreePatches(prev, busy)
		for _, p := range patches {
			if _, err := t.ext.PatchView(tree, p); err != nil {
				t.ext.Logf("tree: %v", err)
				next = nil // send it whole next time
				break
			}
		}
		t.mu.Lock()
		t.treeSent = next
		t.mu.Unlock()
	}
	if list != 0 {
		if _, err := t.ext.PatchView(list, l.TablePatch()); err != nil {
			t.ext.Logf("table: %v", err)
		}
	}
	if text := l.StatusText(); text != t.status && t.ext.Has(flintext.FeatureStatusItems) {
		err := t.ext.SetStatusItem(flintext.StatusItem{Name: "count", Align: "right", Priority: 10, Text: text, Tooltip: l.Tooltip(), Command: "show"})
		if err == nil {
			t.status = text
		}
	}
}

func main() {
	features := []string{
		flintext.FeatureCommandArgs, flintext.FeatureViewTree, flintext.FeatureViewTable, flintext.FeatureFiles,
		flintext.FeatureDecorations, flintext.FeatureGitData, flintext.FeatureStatusItems, flintext.FeatureReveal,
	}
	if err := flintext.RunWith(features, newTodo()); err != nil {
		os.Exit(1)
	}
}
