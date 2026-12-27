package main

// What the two views show, made from the items: the sidebar's tree (by file or by tag) and the
// panel's table. Both are retained views: the extension describes rows, flint draws them, keeps
// the expansion and opens a row's file itself (the node's open record).

import (
	"fmt"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/flint-editor/extension-protocol/go/flintext"
)

const (
	// openUpTo is how many rows the tree shows expanded; past it the groups start collapsed
	openUpTo = 400
	// tableRows is the most rows the panel's table gets
	tableRows = 5000
	// rowChunk is the most rows one patch carries: far under the protocol's 4 MB a patch
	rowChunk = 2000
)

// Listing is what the views show: the items that pass the filters, and the counts.
type Listing struct {
	Items      []Item // sorted by path, line, column
	Total      int    // every item of the shown tags
	Files      int    // the files those are in
	Added      int    // how many of them the branch added
	Hidden     []string
	OnlyBranch bool
	Limit      bool // the search stopped at its cap
	Branch     *Branch
	Project    string
	Config     *Config
}

// newListing filters the index: tags the user hid, and with onlyBranch what the branch did not add.
func newListing(index map[string][]Item, cfg *Config, hidden map[string]bool, br *Branch, onlyBranch bool, project string) *Listing {
	l := &Listing{OnlyBranch: onlyBranch, Branch: br, Project: project, Config: cfg}
	for _, t := range cfg.Tags.Names {
		if hidden[t] {
			l.Hidden = append(l.Hidden, t)
		}
	}
	for _, items := range index {
		in := false
		for _, it := range items {
			if hidden[it.Tag] || !cfg.Tags.Has(it.Tag) {
				continue
			}
			l.Total++
			in = true
			added := br.Added(it.Path, it.Line)
			if added {
				l.Added++
			}
			if !onlyBranch || added {
				l.Items = append(l.Items, it)
			}
		}
		if in {
			l.Files++
		}
	}
	sortItems(l.Items)
	return l
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// Summary is the line above the rows, short for a narrow sidebar: "22 in 9 files · 4 new vs main"
// (new: added on this branch, compared with the base branch).
func (l *Listing) Summary() string {
	var parts []string
	all := fmt.Sprintf("%d in %s", l.Total, plural(l.Files, "file", "files"))
	branch := ""
	if l.Branch != nil && l.Branch.OK {
		branch = fmt.Sprintf("%d new vs %s", l.Added, l.Branch.Base)
	}
	switch {
	case l.OnlyBranch && branch != "":
		parts = append(parts, branch, strconv.Itoa(l.Total)+" in all")
	case branch != "":
		parts = append(parts, all, branch)
	default:
		parts = append(parts, all)
	}
	if len(l.Hidden) > 0 {
		parts = append(parts, strings.Join(l.Hidden, ", ")+" hidden")
	}
	if l.Limit {
		parts = append(parts, "the first 20000 matches")
	}
	return strings.Join(parts, " · ")
}

// Empty is what to say when there are no rows, or "".
func (l *Listing) Empty() string {
	if len(l.Items) > 0 {
		return ""
	}
	if l.OnlyBranch {
		if l.Branch == nil || !l.Branch.OK {
			why := "git has not answered yet"
			if l.Branch != nil && l.Branch.Why != "" {
				why = l.Branch.Why
			}
			return "Nothing to compare with: " + why
		}
		return "No " + strings.Join(l.Config.Tags.Names, ", ") + " added on this branch (against " + l.Branch.Base + ")"
	}
	return "No " + strings.Join(l.Config.Tags.Names, ", ") + " comments in this project"
}

// Tooltip says the same in full, for the status item.
func (l *Listing) Tooltip() string {
	s := fmt.Sprintf("%s in %s", plural(l.Total, "tagged comment", "tagged comments"), plural(l.Files, "file", "files"))
	if l.Branch != nil && l.Branch.OK {
		s += fmt.Sprintf("\n%d added on this branch (against %s)", l.Added, l.Branch.Base)
	}
	return s + "\nClick to show the list"
}

// StatusText is the status bar item: "TODO 22 · +4".
func (l *Listing) StatusText() string {
	s := "$(list) TODO " + strconv.Itoa(l.Total)
	if l.Branch != nil && l.Branch.OK && l.Added > 0 {
		s += " · +" + strconv.Itoa(l.Added)
	}
	return s
}

func itemID(it Item) string {
	return "i:" + it.Path + ":" + strconv.Itoa(it.Line) + ":" + strconv.Itoa(it.Col)
}

func (l *Listing) abs(rel string) string {
	return filepath.Join(l.Project, filepath.FromSlash(rel))
}

// group is one expandable row of the tree and the items under it.
type group struct {
	id    string
	head  *flintext.Node
	items []Item
	byTag bool
	// what the header and the rows show, to send only the groups that changed
	headSig, kidsSig string
}

// itemNode is an item's row. In a file's group: a dot in the tag's color (a plus when the branch
// added it), "TAG text", the line. In a tag's group: the text, then "path:line".
func (l *Listing) itemNode(it Item, byTag bool) *flintext.Node {
	color := viewColor(l.Config.Color(it.Tag))
	icon := "dot"
	added := l.Branch.Added(it.Path, it.Line)
	if added {
		icon = "plus"
	}
	label, desc := it.Tag, strconv.Itoa(it.Line)
	if it.Text != "" {
		label += " " + it.Text
	}
	if byTag {
		label, desc = it.Text, it.Path+":"+strconv.Itoa(it.Line)
		if label == "" {
			label = it.Tag
		}
	}
	n := flintext.NewNode(itemID(it), label).Icon(icon, color).Desc(desc).Open(l.abs(it.Path), it.Line, it.Col)
	if !byTag {
		n.Highlight(0, len(it.Tag))
	}
	tip := it.Tag + "  " + it.Path + ":" + strconv.Itoa(it.Line)
	if added {
		tip += "\nadded on this branch"
	}
	return n.Tip(tip)
}

// itemSig is what an item's row shows, short.
func (l *Listing) itemSig(it Item) string {
	added := "."
	if l.Branch.Added(it.Path, it.Line) {
		added = "+"
	}
	return itemID(it) + "|" + it.Tag + "|" + it.Text + "|" + added + "|" + l.Config.Color(it.Tag) + "\n"
}

// Rows is the group's rows from the from-th on, at most rowChunk of them, and whether more follow.
func (l *Listing) Rows(g group, from int) ([]*flintext.Node, bool) {
	if from < 0 || from > len(g.items) {
		from = len(g.items)
	}
	to := from + rowChunk
	if to > len(g.items) {
		to = len(g.items)
	}
	nodes := make([]*flintext.Node, 0, to-from)
	for _, it := range g.items[from:to] {
		nodes = append(nodes, l.itemNode(it, g.byTag))
	}
	return nodes, to < len(g.items)
}

// Lazy reports a long list: its groups start collapsed and get their rows when one is expanded
// (flint asks: vkids), so a patch stays far under the protocol's 4 MB.
func (l *Listing) Lazy() bool { return len(l.Items) > openUpTo }

// Groups is the tree: a group per file in path order, or per tag in the settings' order.
func (l *Listing) Groups() []group {
	kids := flintext.KidsOpen
	if l.Lazy() {
		kids = flintext.KidsClosed
	}
	var groups []group
	add := func(g group) {
		var sig strings.Builder
		for _, it := range g.items {
			sig.WriteString(l.itemSig(it))
		}
		g.head.Badge(len(g.items)).WithKids(kids)
		g.headSig = fmt.Sprintf("%d|%d", len(g.items), kids)
		g.kidsSig = sig.String()
		groups = append(groups, g)
	}
	if l.Config.ByTag {
		by := map[string][]Item{}
		for _, it := range l.Items {
			by[it.Tag] = append(by[it.Tag], it)
		}
		for _, tag := range l.Config.Tags.Names {
			if items := by[tag]; len(items) > 0 {
				head := flintext.NewNode("t:"+tag, tag).Color(viewColor(l.Config.Color(tag)))
				add(group{id: "t:" + tag, head: head, items: items, byTag: true})
			}
		}
		return groups
	}
	for i := 0; i < len(l.Items); {
		j := i
		for j < len(l.Items) && l.Items[j].Path == l.Items[i].Path {
			j++
		}
		p := l.Items[i].Path
		head := flintext.NewNode("f:"+p, path.Base(p)).Icon(flintext.IconFile(path.Base(p)), "").Open(l.abs(p), 0, 0).Tip(p)
		if dir := path.Dir(p); dir != "." {
			head.Desc(dir)
		}
		add(group{id: "f:" + p, head: head, items: l.Items[i:j]})
		i = j
	}
	return groups
}

// treeState is what the tree was last given, by group.
type treeState struct {
	order  string            // the groups' ids, in order
	head   map[string]string // id: headSig
	kids   map[string]string // id: kidsSig
	groups map[string]group  // to answer flint's requests for a group's rows
	of     *Listing
}

// TreePatches describes the tree, as patches to apply in order (a long list takes several: none
// carries more than rowChunk rows). When the groups are the ones last sent (prev), only those
// whose rows changed are sent again; otherwise the groups anew. A long list's groups are sent
// without their rows, which flint asks for when one is expanded. It returns what to remember.
func (l *Listing) TreePatches(prev *treeState, busy bool) ([]*flintext.Patch, *treeState) {
	p := flintext.NewPatch().Badge(len(l.Items)).Message(l.Summary()).Busy(busy)
	groupTitle, branchTitle := "Group by Tag", "Only Added on This Branch"
	if l.Config.ByTag {
		groupTitle = "Group by File"
	}
	if l.OnlyBranch {
		branchTitle = "Show All, Not Only This Branch's"
	}
	p.Action("branch", "branch", flintext.WhereTitle, branchTitle)
	p.Action("group", "list", flintext.WhereTitle, groupTitle)
	p.Action("tags", "check", flintext.WhereTitle, "Choose Tags to Show")
	p.Action("refresh", "refresh", flintext.WhereTitle, "Scan Again")
	if empty := l.Empty(); empty != "" {
		p.Kids(nil, nil, false).State("empty", empty)
		return []*flintext.Patch{p}, &treeState{}
	}
	patches := []*flintext.Patch{p}
	rows := 0
	// room makes sure the patch being written can take n more rows, starting a new one if not
	room := func(n int) {
		if rows > 0 && rows+n > rowChunk {
			p, rows = flintext.NewPatch(), 0
			patches = append(patches, p)
		}
		rows += n
	}
	groups := l.Groups()
	next := &treeState{head: map[string]string{}, kids: map[string]string{}, groups: map[string]group{}, of: l}
	var order strings.Builder
	heads := make([]*flintext.Node, len(groups))
	for i, g := range groups {
		order.WriteString(g.id + "\n")
		heads[i] = g.head
		next.head[g.id], next.kids[g.id], next.groups[g.id] = g.headSig, g.kidsSig, g
	}
	next.order = order.String()
	same := prev != nil && prev.order == next.order
	if !same {
		for from := 0; from < len(heads); from += rowChunk {
			to := from + rowChunk
			if to > len(heads) {
				to = len(heads)
			}
			room(to - from)
			if from == 0 {
				p.Kids(nil, heads[:to], false)
			} else {
				p.Add(nil, heads[from:to], false)
			}
		}
	}
	lazy := l.Lazy()
	for _, g := range groups {
		was, had := "", false
		if prev != nil {
			was, had = prev.kids[g.id]
		}
		if same && prev.head[g.id] != g.headSig {
			room(1)
			p.Set(g.head)
		}
		// a short list: every group that is new or changed. A long one: only a group flint may
		// hold rows of (it had it before) whose rows changed; the others are asked for
		if lazy && !had || had && same && was == g.kidsSig || had && !same && lazy && was == g.kidsSig {
			continue
		}
		nodes, more := l.Rows(g, 0)
		room(len(nodes))
		p.Kids([]byte(g.id), nodes, more)
	}
	return patches, next
}

// Children answers flint asking for a group's rows (have -1), or for more of them after the
// first have.
func (s *treeState) Children(id string, have int) (*flintext.Patch, bool) {
	if s == nil || s.of == nil {
		return nil, false
	}
	g, ok := s.groups[id]
	if !ok {
		return nil, false
	}
	if have < 0 {
		nodes, more := s.of.Rows(g, 0)
		return flintext.NewPatch().Kids([]byte(id), nodes, more), true
	}
	nodes, more := s.of.Rows(g, have)
	return flintext.NewPatch().Add([]byte(id), nodes, more), true
}

// TablePatch describes the panel's table: a row per item, at most tableRows.
func (l *Listing) TablePatch() *flintext.Patch {
	p := flintext.NewPatch().Badge(len(l.Items)).Busy(false)
	msg := l.Summary()
	if len(l.Items) > tableRows {
		msg += fmt.Sprintf(" · showing %d", tableRows)
	}
	p.Message(msg)
	p.Columns(
		flintext.Column{Title: "Tag", Align: "left", Min: 9, Sort: true},
		flintext.Column{Title: "Text", Align: "left", Min: 0, Sort: true},
		flintext.Column{Title: "Where", Align: "left", Min: 30, Sort: true},
		flintext.Column{Title: "Branch", Align: "left", Min: 8, Sort: true},
	)
	branchTitle := "Only Added on This Branch"
	if l.OnlyBranch {
		branchTitle = "Show All, Not Only This Branch's"
	}
	p.Action("branch", "branch", flintext.WhereTitle, branchTitle)
	p.Action("refresh", "refresh", flintext.WhereTitle, "Scan Again")
	if empty := l.Empty(); empty != "" {
		p.Kids(nil, nil, false).State("empty", empty)
		return p
	}
	items := l.Items
	if len(items) > tableRows {
		items = items[:tableRows]
	}
	rows := make([]*flintext.Node, len(items))
	for i, it := range items {
		added := ""
		if l.Branch.Added(it.Path, it.Line) {
			added = "added"
		}
		rows[i] = flintext.NewNode(itemID(it), it.Tag).Color(viewColor(l.Config.Color(it.Tag))).
			Cell(it.Text).Cell(it.Path+":"+strconv.Itoa(it.Line)).Cell(added).
			Open(l.abs(it.Path), it.Line, it.Col)
	}
	return p.Kids(nil, rows, false)
}
