#!/bin/sh
# Builds the extension for this machine, lays it out as flint installs it, makes a small project
# (a Git repository: a base commit on main, then a branch with a commit and an untracked file, an
# ignored folder and a vendored one) and runs tests/todo.txt headlessly against a flint binary.
# usage: tests/run.sh [FLINT]; FLINT_EXT_SDK=DIR builds against an SDK checkout
# (flint-editor/extension-protocol), UPDATE=1 writes tests/todo.expected.
# The sidebar is a rail view (place = rail), which flint-personal has: another flint leaves the view
# out and the test fails at its first print-view.
set -e
cd "$(dirname "$0")/.."
FLINT=${1:-$(command -v flint || echo "$HOME/.local/bin/flint")}
name=$(sed -n 's/^name *= *//p' extension.ini | head -1)
owner=$(sed -n 's/^owner *= *//p' extension.ini | head -1)
case "$(uname -s)-$(uname -m)" in
    Linux-x86_64) target=linux-x86_64 ;;
    Darwin-arm64) target=macos-arm64 ;;
    *) echo "no target for $(uname -s)-$(uname -m)"; exit 77 ;;
esac
command -v git > /dev/null || { echo "no git"; exit 77; }
work=$(mktemp -d)
work=$(cd "$work" && pwd -P)
trap 'rm -rf "$work"' EXIT
if [ -n "$FLINT_EXT_SDK" ]; then
    printf 'go 1.25\n\nuse (\n\t%s\n\t%s\n)\n' "$PWD" "$FLINT_EXT_SDK" > "$work/go.work"
    export GOWORK="$work/go.work"
fi
dir=$work/exts/$owner/$name
proj=$work/proj
mkdir -p "$dir/bin" "$proj/src" "$proj/web" "$proj/ignored" "$proj/vendor" "$work/config/flint" "$work/state"
sh tests/layout.sh "$dir"
CGO_ENABLED=0 go build -o "$dir/bin/$name-$target" .

# the project: what main has
cat > "$proj/src/bucket.go" <<'GO'
package limit

// Take takes n tokens.
func (b *Bucket) Take(n int) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	// TODO: drop after v2 clients are gone
	now := time.Now()
	msg := "TODO is not a comment here"
	// HACK sleep until the store is ready
	return true
}
GO
cat > "$proj/src/store.py" <<'PY'
# NOTE(mk): batch the writes
def put(key):
    pass  # TODO metrics for evictions
PY
printf '// TODO in an ignored file\n' > "$proj/ignored/gen.go"
printf '// TODO in a vendored file\n' > "$proj/vendor/lib.go"
printf 'ignored/\n' > "$proj/.gitignore"
g() {
    GIT_AUTHOR_NAME=test GIT_AUTHOR_EMAIL=test@example.com GIT_COMMITTER_NAME=test GIT_COMMITTER_EMAIL=test@example.com \
        GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null git -C "$proj" "$@"
}
g init -q -b main
g add -A
g commit -q -m base
# what the branch adds: a committed line, and a file that is not tracked yet
g checkout -q -b feat/limit
sed -i.bak 's|^	now := time.Now()$|	// FIXME: clock skew when the node restarts\
	now := time.Now()|' "$proj/src/bucket.go"
rm "$proj/src/bucket.go.bak"
g commit -q -am "clock skew"
printf 'export function get() {\n  /* TODO retry with backoff on 429 */\n  /**\n   * BUG: token refresh races\n   */\n}\n' > "$proj/web/client.ts"

printf '[files]\nrestore_session = false\nrestore_project = false\n[updates]\ncheck = false\n[ui]\nagents_panel = false\n[editor]\ncursor_blink = false\n' > "$work/config/flint/config"
sed -e "s|proj/|$proj/|" tests/todo.txt > "$work/todo.txt"
# positions, sizes and icon numbers depend on the font and the flint; confined=2 is a Linux
# without unprivileged user namespaces (as the template's test says)
HOME=$work XDG_CONFIG_HOME=$work/config XDG_STATE_HOME=$work/state \
    "$FLINT" "$proj" --headless 1200x760 --scale 1 --extensions "$work/exts" --script "$work/todo.txt" 2>&1 |
    sed -E -e 's/pid=[1-9][0-9]*/pid=PID/' -e 's/ confined=2/ confined=1/' \
        -e 's/ (at|size|y|x|w|icon|scroll|rowh)=[0-9x,-]*//g' -e 's/^(at|size)=[0-9x,-]* *//' \
        -e '/^columns=/s/:(sort|-):[0-9]+:[0-9]+/:\1/g' \
        -e 's/^tabs=.* active=([^ ]*) line=([0-9]+) .*/active=\1 line=\2/' > "$work/out.txt"
[ -z "$UPDATE" ] || cp "$work/out.txt" tests/todo.expected
if cmp -s "$work/out.txt" tests/todo.expected; then
    echo "ok   todo"
else
    echo "FAIL todo"; diff tests/todo.expected "$work/out.txt" || true
    cat "$work/state/flint/extensions/$owner--$name.log" 2> /dev/null || true
    exit 1
fi
