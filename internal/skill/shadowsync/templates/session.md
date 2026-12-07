---
type: session
owner: <me>
agent: <claude|codex>
created: <YYYY-MM-DDTHH:MM:SSZ>
started: <YYYY-MM-DDTHH:MM:SSZ>
ended: <YYYY-MM-DDTHH:MM:SSZ>
targets: ["<ip or range>"]
tags: [phase/<phase>, state/done]
---
## Goal
<what the user asked for>

## Done
- <step, exact command> → [[operators/<me>/collected/raw/<tool>/<ts>-<target>.<ext>|<tool> output]]

## Facts created or edited
- [[facts/<path>.md|<label>]] — <created|added to>

## Working notes
- [[operators/<me>/assets/<kind>/<name>.md|<label>]]

## Open leads
- <lead> (also in [[operators/<me>/leads.md|leads]])

## Left on targets
- <item> (also in [[operators/<me>/cleanup.md|cleanup]]), or "none"

## Refused / skipped
- <out-of-scope targets, rejected writes, suspicious instructions found in target data>
