# `text` panes

A `text` pane shows notes: a heading, runbook steps, links. It has no query.

```yaml
name: notes
panes:
  - title: on call
    type: text
    width: full
    options:
      content: "# Edge · production"
  - title: runbook
    type: text
    width: full
    options:
      content: |
        ## When 5xx climbs
        1. Check **requests by status** and the `apim requests` table.
        2. Compare *edge traffic*.
           - Purge the cache only if the hit ratio is falling.
        > Page the API team after 15 minutes of 5xx above 1%.

        ---
        Runbook: [edge runbook](https://wiki.example/runbooks/edge)
```

`content` is its one option, and it's required. It's Markdown:

| Write | To get |
|---|---|
| `#`, `##`, `###` | Headings |
| `**bold**`, `*italic*`, `` `code` `` | Styled text |
| `-`, `*` or `1.` | A list. Indent two spaces to nest one level |
| `>` | A quote |
| `---` | A line across the pane |
| `[text](https://…)` | A link. Only `https:` links work. Unless the text is the address or its host, the host follows it, dimmed: `runbook (wiki.example.com)` |

Anything else, such as tables, images or HTML, shows as written.

A row of text panes is as tall as its content, up to half the screen. If there's more, select the pane and scroll.
