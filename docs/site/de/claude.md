# Mit Claude
Claude auf deinem Computer kann sich um den Cluster kümmern.

Claude kann Zustand, Logs und Sicherungen lesen und, wenn du willst, auch Apps installieren. Dafür nutzt es das Model Context Protocol (MCP). Es ist aus, bis du es einschaltest.

## Verbinden

In der Windows-App oder in der Oberfläche im Terminal: **Einstellungen → Claude**. Dort wählst du, was es darf, und bekommst den Befehl zum Verbinden.

| Stufe | Was Claude kann |
|---|---|
| **Nur ansehen** | Zustand, Prüfungen, Logs, Sicherungen |
| **Auch installieren und sichern** | Apps, Add-ons, Sicherungen, weitere Worker |
| **Auch Gefährliches** | Zurücksetzen, Upgrades, Ausfalltests, Löschen. Jedes Mal bestätigst du selbst |

Es handelt nur, solange die Windows-App oder die Oberfläche im Terminal offen ist.

## Was es nicht bekommt

- Passwörter. proxkube verdeckt sie in dem, was Claude liest, soweit es sie erkennt.
- Bei Hetzner kann es nichts bestellen oder kündigen.

Was Claude liest, geht an Anthropic.
