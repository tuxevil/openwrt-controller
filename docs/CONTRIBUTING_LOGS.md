# Log message convention
> This file documents the language convention for log messages, audit
> log entries, and commit messages. Adopted 2026-06-16 to close
> https://github.com/tuxevil/openwrt-controller/issues P3 d5m.

## TL;DR

| Surface | Language |
|---|---|
| Go `log.Printf` / backend stdout | **English** |
| `database.InsertAuditLog` payload | **English** |
| `services/...` user-facing alerts (Telegram etc.) | **English** (with optional emoji) |
| Frontend `console.log/error` | **English** |
| Frontend `t()` strings / i18n | **English** keys; user-visible text may be Spanglish for now, with a future i18n layer |
| Comments inside Go/Vue source | **English** (or Spanglish if mirroring the original; consistency > grammar) |
| Commit messages | **English** |
| PR / Issue bodies | **English or Spanglish**, your call |

## Why

A single consistent log language is dramatically easier to grep, alert
on, and pipe into log aggregators. The previous codebase mixed Spanish
and English at random ("Ha subido el script", "Per-Site Agent
Deployment…"), which made `grep -i "error"` miss Spanish variants and
forced the maintainer to remember which log lines were in which language.

## Migration strategy

Existing Spanish log lines will be migrated opportunistically as files
are touched. We do **not** rewrite history; the rename happens in a
follow-up PR per file.

## Exceptions

* The product itself is marketed in Spanglish (Nerve Center / Oráculo /
  Panóptico). Marketing copy on user-facing UI surfaces is fine to keep
  in Spanglish; this convention applies to **logs and audit only**.
* Hard-coded system strings (e.g. "ALERT:", "ERROR:") stay as-is.
