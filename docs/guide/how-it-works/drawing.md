# How charts draw

## Images or text

termetry draws charts in one of two ways, and picks the best one your terminal supports:

| | Where |
|---|---|
| Smooth images, through the Kitty graphics protocol | Ghostty, Kitty, WezTerm and Rex (a terminal built on libghostty, Ghostty's core) |
| Text blocks (`▁▂▃▄▅▆▇█`) | Everywhere else, such as VS Code, Terminal.app, iTerm2, Windows Terminal and tmux |

`-pixels off` forces text, and `-pixels on` forces images. Either way, the terminal must support truecolor.

## Themes and colors

A theme sets the background and the color gradient. Status colors and chart palettes are the same in every theme.

## Layout

- A row ends when the next pane doesn't fit, and then stretches to fill the width. `2/3` followed by `1/2` is two rows.
- A pane narrower than its minimum widens a step at a time (`1/4`, `1/3`, `1/2`, `2/3`, `full`). Lines and tables need 48 columns, so on a screen under 100 they each take a row.
- A row of only small panes keeps its own height: 9 rows for stats; 13 for gauges; 12 for bars, pies and heatmaps. Text takes what it needs, up to half the screen.
- A small pane beside a taller one keeps its height and is centered.
- Every pane has a blank row under its title and above its caption.
- A pane without `subtitle` shows its source's name: the resource, component or workspace. Notes such as `(truncated)` and `slow (43s)` show even with the caption hidden.

## Table columns

Without [field settings](../fields.md), a column's look comes from its type and name:

| Column | Shows as |
|---|---|
| Date and time | Your local time |
| Named like `responseCode`, `statusCode` or `resultCode` | Colored by HTTP status |
| Named like `…duration…` or `…ms` | A value with a meter |
| Any other number | Right-aligned |
| Text | Left-aligned. A URL shows only its path |

- Without `unit` or `decimals`, whole numbers show as they are, and others to one decimal.
- A text value that reads as a number takes `unit` and `decimals` when the column is drawn as a `number` or `meter`.
- `unit` does nothing on a text column, nor `thresholds` on a time column.
- Each meter column has its own scale. A value at or below `min` draws an empty meter.
- When the columns leave room in the pane, the meters widen to fill it. Resizing a column stops that.

## Threshold lines

They sit behind the lines, with the value in the right margin. They never stretch the axis: one that's above it shows as `↑` at the top edge.

## Stats

- The change compares with the period just before, of the same length. It reads `new` when that was 0 or missing.
- With thresholds, the change turns amber when it goes the wrong way.
- With images, the number is drawn in a square display face sized to its tile, with the small chart under it as a smooth line. A number shows as text when it isn't a number the face can draw, such as `+Inf`.
- With text blocks, under 11 rows the number is one bold line instead of big digits.
- Tiles that don't fit are counted in the bottom border: `+2 more`.
- Filled tiles without a color spread evenly along the theme's gradient, in file order.

## Bars

The scale starts at 0, and negative values grow to the left.

## Pies

- A slice under 1% still gets a thin wedge.
- The legend goes below the circle in a tall, narrow pane. Under 40 columns, it drops its labels.
- A pane too short for a circle (under 6 rows) shows one stacked bar.

## Heatmaps

- Number buckets go up from the bottom. Text buckets are ordered by total, with the largest at the bottom.
- A missing bucket or time counts as 0.
- When there isn't room, neighboring cells are added together.
- Under 40 columns, the labels are dropped.
