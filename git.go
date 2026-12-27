package main

// "Added on this branch": the lines of the work tree that are not in the merge base of HEAD and
// the default branch. flint's git-data has no request for a diff between revisions, so the
// extension runs git itself (the manifest's run = git): merge-base once, then one diff with no
// context for the whole project (or one file after a save) and the untracked files.

import (
	"bytes"
	"context"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"
)

// span is the lines From to To, 1-based and inclusive.
type span struct{ From, To int }

// Branch is what the branch added, by path relative to the project.
type Branch struct {
	OK    bool   // git answered: the project is in a repository with a base to compare with
	Base  string // the base's name, as shown ("main", "origin/main")
	Why   string // without OK: what is missing, for the view's message
	base  string // the merge base's commit
	added map[string][]span
	whole map[string]bool // untracked files: every line is new
}

// Added reports whether the branch added that line of path.
func (b *Branch) Added(path string, line int) bool {
	if b == nil || !b.OK {
		return false
	}
	if b.whole[path] {
		return true
	}
	spans := b.added[path]
	i := sort.Search(len(spans), func(i int) bool { return spans[i].To >= line })
	return i < len(spans) && spans[i].From <= line
}

// clone is a copy whose files can be read again while the views read the old one.
func (b *Branch) clone() *Branch {
	c := *b
	c.added, c.whole = make(map[string][]span, len(b.added)), make(map[string]bool, len(b.whole))
	for k, v := range b.added {
		c.added[k] = v
	}
	for k := range b.whole {
		c.whole[k] = true
	}
	return &c
}

// git runs git in dir and returns its output; 15 seconds at most.
func git(dir string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.quotepath=off"}, args...)...)
	cmd.Dir = dir
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	return out.Bytes(), err
}

// baseBranch is what to compare with: the setting, else the remote's default branch, else the
// first of origin/main, origin/master, main and master that exists.
func baseBranch(dir, setting string) string {
	if setting = strings.TrimSpace(setting); setting != "" && !strings.HasPrefix(setting, "-") {
		return setting
	}
	if out, err := git(dir, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); err == nil {
		if name := strings.TrimSpace(string(out)); name != "" {
			return name
		}
	}
	for _, name := range []string{"origin/main", "origin/master", "main", "master"} {
		if _, err := git(dir, "rev-parse", "--verify", "--quiet", name+"^{commit}"); err == nil {
			return name
		}
	}
	return ""
}

// diffArgs asks for the added lines only: no context, no renames (a moved file's lines are its
// new path's), paths relative to the project.
var diffArgs = []string{"diff", "--no-color", "--no-ext-diff", "--no-renames", "--relative", "-U0"}

// loadBranch reads what the branch added in the whole project.
func loadBranch(dir, setting string) *Branch {
	b := &Branch{added: map[string][]span{}, whole: map[string]bool{}}
	if _, err := git(dir, "rev-parse", "--is-inside-work-tree"); err != nil {
		b.Why = "not in a Git repository"
		return b
	}
	name := baseBranch(dir, setting)
	if name == "" {
		b.Why = "no main or master branch to compare with"
		return b
	}
	out, err := git(dir, "merge-base", "HEAD", name)
	if err != nil {
		b.Why = "no common commit with " + name
		return b
	}
	b.base, b.Base = strings.TrimSpace(string(out)), strings.TrimPrefix(name, "origin/")
	diff, err := git(dir, append(diffArgs, b.base, "--")...)
	if err != nil {
		b.Why = "git diff failed"
		return b
	}
	b.added = parseDiff(diff)
	if out, err := git(dir, "ls-files", "--others", "--exclude-standard", "-z"); err == nil {
		for _, p := range strings.Split(string(out), "\x00") {
			if p != "" {
				b.whole[p] = true
			}
		}
	}
	b.OK = true
	return b
}

// reloadFile reads one file's added lines again (after it was saved).
func (b *Branch) reloadFile(dir, path string) {
	if b == nil || !b.OK {
		return
	}
	delete(b.added, path)
	delete(b.whole, path)
	if out, err := git(dir, "ls-files", "--others", "--exclude-standard", "-z", "--", path); err == nil && len(out) > 0 {
		b.whole[path] = true
		return
	}
	if diff, err := git(dir, append(diffArgs, b.base, "--", path)...); err == nil {
		for p, spans := range parseDiff(diff) {
			b.added[p] = spans
		}
	}
}

// parseDiff reads a unified diff: per new path, the line ranges its hunks add, in order.
func parseDiff(diff []byte) map[string][]span {
	added := map[string][]span{}
	path := ""
	for _, raw := range bytes.Split(diff, []byte("\n")) {
		line := string(raw)
		switch {
		case strings.HasPrefix(line, "+++ "):
			path = diffPath(line[4:])
		case strings.HasPrefix(line, "@@ ") && path != "":
			if s, ok := hunkAdds(line); ok {
				added[path] = append(added[path], s)
			}
		case strings.HasPrefix(line, "diff --git "):
			path = ""
		}
	}
	return added
}

// diffPath is the path of a "+++ " line: "b/PATH", quoted when it has special characters;
// /dev/null (a deleted file) is none.
func diffPath(s string) string {
	s = strings.TrimRight(s, "\t\r")
	if strings.HasPrefix(s, `"`) {
		if u, err := strconv.Unquote(s); err == nil {
			s = u
		}
	}
	if s == "/dev/null" || !strings.HasPrefix(s, "b/") {
		return ""
	}
	return s[2:]
}

// hunkAdds reads "@@ -A[,B] +C[,D] @@": the lines C to C+D-1, when D is not 0.
func hunkAdds(line string) (span, bool) {
	f := strings.Fields(line)
	if len(f) < 3 || !strings.HasPrefix(f[2], "+") {
		return span{}, false
	}
	start, count := f[2][1:], "1"
	if i := strings.IndexByte(start, ','); i >= 0 {
		start, count = start[:i], start[i+1:]
	}
	c, err1 := strconv.Atoi(start)
	d, err2 := strconv.Atoi(count)
	if err1 != nil || err2 != nil || d <= 0 || c <= 0 {
		return span{}, false
	}
	return span{c, c + d - 1}, true
}
