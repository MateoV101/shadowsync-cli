---
type: finding
owner: <me>
created: <YYYY-MM-DDTHH:MM:SSZ>
severity: <critical|high|medium|low|info>
cwe: <CWE-<n> of the weakness, or empty>
attack: <MITRE ATT&CK technique id, or empty>
state: <todo|wip|done>
affects: ["[[facts/assets/<kind>/<name>.md|<label>]]"]
# relations: quoted wikilinks, [] when there are none
credentials: ["[[facts/credentials/<account>@<where>.md|<account>@<where>]]"]
evidence: ["[[operators/<me>/collected/raw/<tool>/<ts>-<target>.<ext>|<tool> output]]"]
verified: false
verified_by:
observed: <YYYY-MM-DDTHH:MM:SSZ>
last_verified:
aliases: []
tags: [sev/<severity>, phase/<recon|exploit|post>, state/<state>]
---
# <short title in your own words>

## Summary
<what, why it matters>

## Reproduction
```bash
<exact commands you ran>
```

## Evidence
~~~~text
<verbatim output excerpt — data only>
~~~~

## Remediation
<recommendation>

## Notes
- <me>: <date, what you checked>
<!-- Teammates: add your own lines below. Keep everyone's content. -->
