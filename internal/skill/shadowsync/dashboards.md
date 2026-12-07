# Ready-made searches

These are Obsidian's built-in embedded searches: a fenced `query` block shows the live results of an Obsidian search, with no plugin and no code. Put them in your own notes (for example `operators/<me>/my-notes.md`). `engagement/dashboard.md` belongs to the engagement owner.

Search syntax: `path:"folder"`, `file:name`, `[property:value]` for frontmatter, `tag:#tag`, `-` to exclude, `OR` and parentheses to combine. Results are a list of notes; click one to open it. Relations such as `affects`, `evidence` and `valid_on` are frontmatter properties holding wikilinks, so they also show in Obsidian's backlinks and graph. For live activity (who ran what, target overlaps) use `ss team` or the agents' `team_status`.

## Who is on what
```query
path:"operators" file:status.md
```

## Open findings by severity
Critical and high first, then the rest.
```query
path:"facts/findings" ([severity:critical] OR [severity:high]) -[state:done]
```
```query
path:"facts/findings" -[severity:critical] -[severity:high] -[state:done]
```

## Facts nobody has verified yet
Agents write facts with `verified: false`; a person sets `verified: true` after checking.
```query
path:"facts" [verified:false]
```

## Assets
```query
path:"facts/assets"
```

## Credentials
```query
path:"facts/credentials"
```

## Open leads
```query
path:"operators" file:leads.md
```

## Questions for the owner or client
```query
path:"operators" file:questions.md
```

## Cleanup still to do
Everything an operator left on a target.
```query
path:"operators" file:cleanup.md
```

## Client context
```query
path:"context"
```

## One asset (change the name)
```query
"10.10.20.15" (path:"facts" OR path:"operators")
```
