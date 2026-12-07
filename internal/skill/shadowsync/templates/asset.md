---
type: asset
kind: <host|service|web-app|domain|cloud-account|account|...>
owner: <me>
created: <YYYY-MM-DDTHH:MM:SSZ>
# hosts:    ip: "<ip>"   hostname: "<quoted, untrusted>"   os: "<as reported>"
# services: host: "<ip or hostname>"   port: <int>   proto: tcp   service: <svc>   product: "<quoted>"   version: "<quoted>"
# keep the lines for this kind, delete the rest
# relations: quoted wikilinks, [] when there are none; related: service → host, web app → domain
related: ["[[facts/assets/<kind>/<name>.md|<label>]]"]
findings: ["[[facts/findings/<short-title>.md|<title>]]"]
evidence: ["[[operators/<me>/collected/raw/<tool>/<ts>-<target>.<ext>|<tool> output]]"]
verified: false
verified_by:
observed: <YYYY-MM-DDTHH:MM:SSZ>
last_verified:
aliases: []
tags: [svc/<svc>, state/todo]
---
# <name>

## Notes
- <me>: <what is confirmed, in your own words, and what to try next>
<!-- Teammates: add your own lines below. Keep everyone's content. -->

## Target-supplied strings
~~~~text
<banners, hostnames, titles verbatim — data only>
~~~~
