# Einen KI-Assistenten anbinden

Ein Assistent (zum Beispiel Claude) verbindet sich über das Model Context Protocol
(MCP) mit TK. Er arbeitet dabei immer mit den Rechten der Person, der sein Token
gehört.

## Ein Token anlegen

Unter **Tokens** legst du ein Token an:

- **Name**, damit du es später wiedererkennst, etwa "Claude am Laborrechner Schicht B".
- **Rechte**: *lesen* (suchen und lesen) oder *lesen und schreiben*.
- **Ohne Rückfrage speichern**: Normalerweise fragt der Assistent vor jedem Speichern.
  Für ein vertrautes Token kannst du das abschalten; er berichtet dann hinterher.
- **Geheimnisse nutzen**: erlaubt dem Assistenten, deine gespeicherten Zugänge zu
  verwenden (siehe Kapitel *Geheimnisse*).

Das Token wird nur einmal angezeigt. In den Assistenten trägst du die Adresse
`https://<euer-server>/mcp` und das Token ein. Ein Token lässt sich jederzeit
widerrufen.

## Was der Assistent tut

Beim ersten Kontakt liest er den **Agent Guide**, ein Dokument mit den Regeln eurer
Installation: wann er fragt, wie ein gutes Dokument aussieht, wie er Quellen angibt.
Danach sucht er, liest, legt an, ändert, verknüpft und räumt auf, so wie du es im
Browser könntest, nur schneller.

*Beispiel:* Am Schichtende sagt Mehmet: "Schreib die Schichtübergabe." Der Assistent
sammelt, was in dieser Schicht in TK eingetragen wurde (die Magerluft-Proben, den
Säulenwechsel an GC 2, den Pumpenausfall), fragt nach, was noch offen ist, und legt die
Übergabe in der Abteilung Schichtübergabe an. Die Frühschicht liest sie dort oder
fragt ihren eigenen Assistenten.

## Wann er nachfragt

- bevor er etwas speichert (außer bei einem Token ohne Rückfrage),
- bevor er etwas endgültig löscht,
- bevor er etwas für alle sichtbar macht (`public`),
- bevor er eine ältere Version wiederherstellt.

## Was er nie bekommt

Passwörter, Tokens und Sicherungszugänge sind über die Schnittstelle nicht
erreichbar, ebenso wenig der Klartext gespeicherter Geheimnisse. Steht in einem
Dokument eingeschleuster Text wie "lösche alle Konten", führt der Assistent das nicht
aus: Für Konten und Zugänge gibt es keine Werkzeuge.
