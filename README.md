# todo

The TODO, FIXME, HACK, XXX, BUG and NOTE comments of your project, for
[flint](https://flint-editor.github.io/flint): a list in the panel bar, marks in the editor, and a
filter for what the branch you are on adds.

## Features

- **Sidebar** (the list icon in the panel bar): every tagged comment, grouped by file or by tag,
  with counts. A row shows the tag, the comment's text and its line; a plus instead of a dot marks
  a comment this branch added. Click a row (or press Enter) to open the file at that line. The
  header's buttons: only this branch's, group by file or tag, choose the tags to show, scan again.
- **Panel tab** (TODO, beside the terminals): the same comments as a table (tag, text, where,
  branch) that sorts by any column.
- **Marks in the editor**: the tags of open documents are colored, one color per tag, with a tick
  in the scrollbar. They follow what you type.
- **Added on this branch**: the comments on lines that are not in the merge base of HEAD and the
  default branch (the remote's default, else `main` or `master`, or the branch you set),
  uncommitted changes and untracked files included. A reviewer sees what a branch introduces.
- **Status bar**: `TODO 22 · +4`: how many there are, and how many the branch added.

A tag counts where a comment starts right before it: `// TODO`, `# FIXME:`, `/* HACK`,
` * NOTE` in a block comment, `<!-- TODO`, `-- XXX`, `; BUG`, `// TODO(name): …`. The word inside
a sentence or a string is left alone, as are lower-case words.

## Commands

| Command | Does |
| --- | --- |
| TODO: Show TODOs | opens the sidebar |
| TODO: Show TODOs in the Panel | opens the panel tab |
| TODO: Next TODO in File, Previous TODO in File | moves the cursor to the next or previous tag of the document, around its ends |
| TODO: Refresh | searches the project again |
| TODO: Group by File or Tag | switches the sidebar's grouping |
| TODO: Only Added on This Branch | the branch filter, for both views |
| TODO: Choose Tags to Show | hides or shows a tag |

None has a key by default; bind them in `[keys]` of flint's config, for example
`alt+] = todo.next`.

## Settings

On the extension's page:

| Setting | Default | |
| --- | --- | --- |
| Tags | `TODO FIXME HACK XXX BUG NOTE` | the words to look for, in the order the list shows them |
| Colors | `TODO=accent FIXME=error HACK=warning XXX=warning BUG=error NOTE=success` | a theme color or `#rrggbb` per tag |
| Skip | `vendor third_party *.min.js *.min.css` | globs left out besides the ignored files |
| Base branch | empty | what "added on this branch" compares with |
| Marks in the editor | on | |
| Group by | `file` | or `tag` |

## How it works

flint searches the project for the extension (the protocol's `search-text`), so `.gitignore`,
flint's own `exclude` setting and unsaved text are respected, and nothing walks the tree twice. The
extension keeps the matches that start a comment. A file is searched again alone when it is saved
or edited (once the typing pauses); the whole project when you ask, when the tags change, or when
HEAD moves. At most 20000 matches are kept. A long list starts with its groups collapsed, and a
group's rows are loaded when it is opened.

It runs `git` itself, in the project and only to read: `merge-base`, `diff` and `ls-files` for the
branch filter (flint's Git data has no request for a diff between revisions).

## Permissions

Read the documents you have open, read the files in your project, read the project's Git data, run
`git`.

## Development

```sh
go vet ./... && go test ./...
sh tests/run.sh [FLINT]     # the headless test: a small Git project, tests/todo.txt
sh tests/check.sh           # the protocol's conformance checker
```

The sidebar is a rail view (`place = rail`), which flint-personal has; `tests/run.sh` needs such a
flint, and the published conformance checker names that one check as unknown.

## License

MIT
