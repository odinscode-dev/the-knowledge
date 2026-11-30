# Wer was sieht: Abteilungen und Gruppen

Jedes Dokument liegt in mindestens einer **Abteilung**. Eine Abteilung ist ein
Bereich, zum Beispiel "Analytik". Wer sie sieht, bestimmen **Gruppen**: Eine Gruppe
wird an Abteilungen angehängt, und ihre Mitglieder sehen deren Dokumente.

![Abteilungen und Gruppen](images/visibility.svg)

## Beispiel

| Gruppe | Mitglieder | angehängt an |
|---|---|---|
| Labor | Frank, Anna, Mehmet, Jonas, Lea | Analytik, Labororganisation, Schichtübergabe |
| Produktion | Ole, Sven, Timo, Ralf | Produktion, Schichtübergabe |
| Versuch | Paul, Frank | Betriebsversuch |

Die Anlagenfahrer sehen so ihre Produktion und die Schichtübergaben, aber nicht die
Bestellungen und Reagenzien der Labororganisation. Die Versuchsergebnisse bleiben bei
Paul und Frank, bis sie besprochen sind; danach legt Frank das Ergebnis zusätzlich in
die Analytik. Katrin sieht als Admin alles.

## Besondere Abteilungen

- **public**: für alle sichtbar. Nur bewusst wählen, nie als Notlösung.
- **Ohne Abteilung**: Dokumente, deren Abteilung gelöscht wurde. Admins ordnen sie neu
  zu.

## Abteilungen anlegen

Admins und Supervisoren legen Abteilungen direkt an, user1 kann eine vorschlagen, die
dann auf Freigabe wartet. Ein Dokument kann in mehreren Abteilungen liegen; es ist dann
für alle sichtbar, die eine davon sehen.
