---
type: credential
owner: <me>
created: <YYYY-MM-DDTHH:MM:SSZ>
account: "<user, quoted>"
cred_type: <password|ntlm|hash|key|token|cookie>
valid_on: ["[[facts/assets/<kind>/<name>.md|<label>]]"]
# relations: quoted wikilinks, [] when there are none
obtained_via: ["[[facts/findings/<short-title>.md|<title>]]"]
evidence: ["[[operators/<me>/collected/raw/<tool>/<ts>-<target>.<ext>|<tool> output]]"]
verified: false
verified_by:
observed: <YYYY-MM-DDTHH:MM:SSZ>
last_verified:
aliases: []
tags: [phase/exploit, state/wip]
---
# <account>@<where>

## Secret
~~~~text
<value, or a pointer: "operators/<me>/collected/not-synced/<file>, held by <me>">
~~~~

## Tested against
- <asset> — <works|fails|untested> (<me>, <date>)
<!-- Teammates: add your own lines below. Keep everyone's content. -->
