# Keys

Press `?` in termetry to see every key. In a terminal that shows images (Ghostty, Kitty, WezTerm and Rex, a terminal built on libghostty; see [How charts draw](how-it-works/drawing.md#images-or-text)) they open as one card with every group at once. Elsewhere a panel slides in from the right and scrolls.

A few rules cover most of them:
- `esc` backs out one step and never quits. `q` quits.
- `[` and `]` step through the panes.
- Shift reverses: `o` sorts, `O` reverses the sort.

## Time

| Key | What it does |
|---|---|
| `1`–`6`, click a range tab | Show 15m, 1h, 4h, 1d, 7d or 30d |
| `←` `→`, click `◂` `▸` | Previous or next range |
| drag across a chart | Zoom every pane to that window |
| `esc` | Zoom back out one step |
| `r` | Refresh now |

## Panes

| Key | What it does |
|---|---|
| `]` `[`, click | Select a pane. In full screen, go to the next or previous one |
| `enter`, double-click | Open the selected pane full screen |
| `esc` | Go back |
| `↑` `↓`, `j` `k`, wheel | Scroll |
| `pgup` `pgdn`, `space` | Scroll a page |
| `g` `G`, `home` `end` | Go to the top or bottom |

When a table, bar or text pane is selected, the scroll keys move its own rows.

## Query editor

Select a pane and press `e` to edit its YAML, with a live preview above it. With no pane selected, `e` edits the [whole file](#the-whole-file).

| Key | What it does |
|---|---|
| `e` | Open the editor: on the selected pane, or with none selected on the whole file |
| `ctrl+r` | Run it, without saving |
| `ctrl+s` | Save this pane |
| `ctrl+p`, click the preview | Move between the text and the preview |
| `esc` | Close. With unsaved changes, `y` discards them and `n` keeps editing |
| arrows, `home` `end` (`ctrl+a` `ctrl+e`), `pgup` `pgdn` | Move |
| `enter` | New line, indented for you |
| `tab`, `shift+tab` | Indent or dedent |
| `ctrl+/` | Comment a line out, or back in |
| `ctrl+k` | Delete to the end of the line |

- It opens panes written a key per line, as in these guides, but not ones written inside `{ }`.
- Saving changes only this pane's lines and keeps your comments. `u` undoes it.
- If the pane changed in the file while you were editing, the save is refused.
- While the preview has the keys, they work as on the dashboard: sort a table, scroll its rows and columns. A table keeps its sort, widths and scroll when you run again.
- Inside a `kql: |` block, comments start with `//`, not `#`. `ctrl+/` picks the right one.
- A stat pane's change from the previous window isn't shown in the preview.

### The whole file

With no pane selected (`esc` clears a selection), press `e` to edit the whole dashboard file in the same editor, as written, comments and all. There's no preview: `ctrl+r` checks that the file loads, and `ctrl+s` saves it and redraws the dashboard. If the file changed while you were editing, the save is refused. `u` undoes a save.

Connections from your `settings.yaml` ([shared connections](connections/README.md)) aren't shown, because they aren't in the dashboard file.

## Export

Press `x` to make a picture of the selected pane, or with no pane selected the whole dashboard. It shows what's on screen (theme, zoom, sort), and charts are drawn as images even when your terminal draws them as text.

| Key | What it does |
|---|---|
| `x` | Open the export menu |
| `c` | Copy a PNG to the clipboard |
| `p` | Save a PNG in your Downloads folder |
| `s` | Save an SVG in your Downloads folder |
| `esc` | Close the menu |

Files are named for the dashboard, the pane and the time, and never replace another file. Copying uses your system's clipboard tool. See [Export pictures](export.md), including how to take snapshots from a script.

## Coding agent

Press `a` to open your coding agent beside the dashboard, with a prompt about it; press `a` again to go back to it. If the agent doesn't have the termetry skill yet, termetry asks first. See [With an AI agent](agent.md#open-it-from-a-dashboard), including how to pick the agent and where it opens.

| Key | What it does |
|---|---|
| `a` | Open your coding agent, or go back to it |
| `y` `n` | Answer the question about installing the skill: install it, or open the agent without it |
| `esc` | Cancel the question and go back to the dashboard |

## Line chart

| Key | What it does |
|---|---|
| click a legend name | Show only that series. Click again to show all |
| shift-click or ctrl-click a legend name | Add or remove that series (if shift-click selects text in your terminal, use ctrl-click) |
| `f` | With the chart selected, show each series in turn |
| `esc` | Show all series |

## Table (while a table is selected)

| Key | What it does |
|---|---|
| `o` `O` | Sort by the next column; reverse the sort |
| click a header | Sort by that column. Click again to reverse |
| double-click a header | Widen a cut-off column to its longest value, or put it back. On a column that already fits, it's two sorts |
| drag the line after a header | Resize that column |
| double-click the line after a header | Fit that column to its longest value |
| `shift+←` `shift+→`, sideways swipe, shift+wheel | Scroll the columns, when they don't all fit |

After the last column, `o` returns to the query's own order. Column widths last until you quit.

## Text (while a text pane is selected)

| Key | What it does |
|---|---|
| cmd-click or ctrl-click a link | Open it. Some terminals need shift too |

## History

| Key | What it does |
|---|---|
| `u` `U` | Undo or redo a change |
| `h` | Go back to any earlier version |

termetry keeps each dashboard's last 200 versions. If you delete the file, its history goes 30 days later.

## View

| Key | What it does |
|---|---|
| `t` | Next theme (the file doesn't change) |
| hover over a chart | Crosshair and exact values |
| `i` | Turn the crosshair on or off |
| `.` | Show or hide the key hints in the header |

## App

| Key | What it does |
|---|---|
| `p`, click a parameter under the header | Pick the dashboard's [parameters](parameters.md) |
| `l`, click the dashboard's name | Switch dashboards. Type to filter |
| `?` | Show every key |
| `q`, `ctrl+c` | Quit, closing the [coding agent](agent.md) termetry opened beside the dashboard in Rex |

In a parameter's choices, type to filter, `↑` `↓` move, `pgup` `pgdn` move a page, `home` `end` go to the first or last, `enter` picks and `esc` backs out. For a parameter that takes several values, `space` ticks or unticks a choice and `enter` applies them.

In the dashboard list, type to filter. `↑` `↓` (also `tab` `shift+tab` and `ctrl+n` `ctrl+p`) move, `pgup` `pgdn` move ten, `home` `end` go to the first or last, and `enter` opens.

Switching dashboards keeps the time range, and any parameter both dashboards have. Zoom, selection and the `t` theme reset.
