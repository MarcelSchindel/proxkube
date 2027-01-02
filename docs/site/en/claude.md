# With Claude
Claude on your computer can look after the cluster.

Claude can read the state, the logs and the backups, and if you want, also install apps. It uses the Model Context Protocol (MCP). It is off until you switch it on.

## Connect it

In the Windows app or in the terminal interface: **Settings → Claude**. There you choose what it may do and get the command for the connection.

| Level | What Claude can do |
|---|---|
| **Look only** | state, checks, logs, backups |
| **Install and back up too** | apps, add-ons, backups, more workers |
| **Dangerous actions too** | resets, upgrades, failure tests, deletions. You confirm each one |

It acts only while the Windows app or the terminal interface is open.

## What it does not get

- Passwords. proxkube hides them in what Claude reads, as far as it recognizes them.
- It cannot order or cancel anything at Hetzner.

What Claude reads goes to Anthropic.
