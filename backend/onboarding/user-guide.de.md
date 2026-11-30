# Willkommen bei The Knowledge

Dieser Text erklärt nicht, wie der Server technisch gebaut ist, dafür gibt es
andere Unterlagen. Er erklärt, **wozu The Knowledge da ist** und **wie man
damit arbeitet**, damit man es vom ersten Tag an sinnvoll nutzt.

## Wozu das hier ist

The Knowledge ist ein Ort für Wissen, das später wieder auffindbar sein soll:
Entscheidungen, Erkenntnisse, Anleitungen, Recherche, Ereignisse. Es lässt sich
für ein Team einsetzen, für ein einzelnes Projekt oder für eine Person allein,
zum Beispiel für jemanden, der Bücher schreibt oder forscht.

KI-Assistenten, die an diesen Server angeschlossen werden, lesen und schreiben
hier genauso wie Menschen. Eine Erkenntnis, die heute festgehalten wird, findet
sich in drei Monaten bei einer ganz anderen Aufgabe wieder, ohne dass sie neu
herausgefunden werden muss.

## Wie Wissen hier aussieht

Jeder Eintrag ist ein Dokument: eine abgeschlossene Sache, die für sich
verständlich ist. Das kann eine Entscheidung sein, ein Fehler mit seiner
Lösung, eine Anleitung, eine Recherchenotiz oder ein Ereignis. Ein Dokument
hat einen klaren Titel und ist in der Regel einen Absatz bis eine Seite lang.
Viele solcher Dokumente ergeben zusammen den Bestand.

## Wissen verknüpft sich

Ein Dokument steht hier nie ganz allein. Beim Speichern wird festgehalten,
wovon es *handelt*: welche Personen, Dinge, Bauteile, Orte oder Entscheidungen
darin vorkommen. Diese Dinge werden zueinander in Beziehung gesetzt. So
entsteht neben dem Text ein zweites Netz, das Beziehungsgeflecht, ohne dass
jemand eine Verbindung von Hand ziehen muss.

**Beispiel in einem Team.** Im Januar wird eine Entscheidung zur
Backup-Strategie eingetragen, in der "Postgres" und "Objektspeicher"
vorkommen. Im März trägt eine andere Person eine Betriebsanleitung ein, die
ebenfalls "Postgres" erwähnt. Beide Texte verweisen nicht aufeinander. Die
Frage "Was hängt an Postgres?" zeigt trotzdem beide, weil beide von demselben
Ding handeln.

**Beispiel beim Schreiben eines Buches.** In einer Charakterskizze steht
"Marta" und ihre Heimatstadt "Vilnius". Ein halbes Jahr später kommt eine
Recherchenotiz zur Stadtgeschichte von Vilnius dazu, und eine verworfene Szene,
in der Marta ihre Heimat verlässt. Keines dieser Dokumente nennt die anderen.
Die Frage "Was gehört zu Marta?" zeigt die Skizze und die Szene, die Frage
"Was gibt es zu Vilnius?" die Recherche und die Skizze.

Je mehr Dokumente dazukommen, desto mehr solcher Verbindungen entstehen. Ein
neuer Eintrag steht in einem Netz aus allem, was vorher schon da war.

## Wer was sieht: Abteilungen und Gruppen

Jedes Dokument liegt in einer oder mehreren **Abteilungen**. Eine Abteilung ist
ein Themenbereich oder ein Projekt, zum Beispiel "Einkauf", "Betrieb" oder ein
Buchtitel. Eine **Gruppe** ist eine Menge von Personen. Gruppen werden an
Abteilungen gehängt: Wer Mitglied einer Gruppe ist, sieht die Dokumente der
Abteilungen, an denen die Gruppe hängt.

Ein neues Dokument muss immer in einer Abteilung abgelegt werden; von selbst
landet nichts irgendwo. Solange es noch keine Abteilung gibt, lässt sich nichts
hinzufügen. Die Abteilung **Öffentlich** (Public) gibt es von Anfang an, sie
sehen alle angemeldeten Personen; ein Dokument kommt nur dorthin, wenn es für
alle gedacht ist. Wer etwas ablegt, das nicht für alle gedacht ist, zum Beispiel
einen unveröffentlichten Text oder einen vertraulichen Vermerk, legt es in eine
eigene Abteilung, an der nur die passende Gruppe hängt. Wer allein arbeitet,
braucht dafür eine Gruppe mit sich selbst als einzigem Mitglied.

Eine neue Abteilung anzulegen ist Sache der Person mit der Rolle Admin oder
Supervisor. Andere Personen legen sie als Entwurf an, den sie selbst sehen, bis
ein Admin sie freigibt.

## Beispiele für den Aufbau

Das sind Anregungen, keine Vorgaben. Die Bezeichnungen sind erfunden und lassen
sich beliebig ändern.

**Ein Team oder eine Firma.**
- Abteilungen nach Arbeitsbereichen: "Betrieb", "Einkauf", "Kundenprojekte".
- Dokumente: eine Entscheidung mit Begründung, ein Fehlerfall mit Ursache und
  Lösung, eine Anleitung, ein Protokoll.
- Gruppen nach Zuständigkeit: wer in "Betrieb" arbeitet, sieht die Abteilung
  "Betrieb".

**Eine Person, die Bücher schreibt.**
- Eine Abteilung je Buch, dazu eine für Material, das zu mehreren gehört.
- Dokumente: eine Figurenskizze, eine Entscheidung zur Handlung mit dem Grund
  ("Warum die Zeitlinie umgestellt wurde"), eine Recherchenotiz mit Quelle, eine
  verworfene Szene und warum sie verworfen wurde.
- Eine Gruppe mit der Autorin oder dem Autor allein, angehängt an die
  Abteilungen der unveröffentlichten Bücher. Kommt später eine Lektorin oder
  ein Lektor dazu, wird sie oder er der Gruppe hinzugefügt.

**Recherche oder Forschung.**
- Eine Abteilung je Fragestellung.
- Dokumente: eine Quelle mit den wichtigsten Aussagen und einer Einschätzung,
  ein Zwischenergebnis, eine verworfene Hypothese mit dem Grund.
- Verweise auf verwandte Dokumente, damit sich Quellen und Ergebnisse
  wiederfinden lassen.

## Wie man selbst damit arbeitet

- **Suchen statt blättern.** Eine Frage in normaler Sprache stellen. Es braucht
  keinen Fachbegriff und keinen exakten Titel.
- **Von einem Fund aus weitergehen.** Zu einem gefundenen Dokument gehören seine
  Nachbarn im Beziehungsgeflecht: was mit denselben Dingen zu tun hat, auch
  wenn es nie direkt verlinkt wurde.
- **Selbst etwas eintragen**, wenn eine Erkenntnis, ein Fehler oder eine
  Entscheidung später wieder gebraucht werden könnte. Was nicht aufgeschrieben
  wird, ist beim nächsten Mal verloren. Auch Verworfenes gehört dazu, weil es
  verhindert, dass jemand denselben Weg noch einmal geht.

## Einen KI-Assistenten anschließen

Ein Assistent, der MCP versteht, verbindet sich mit dem Server über einen
Zugang, den man selbst erzeugt: unter "Meine Token" einen neuen Token anlegen. Er wird
nur einmal angezeigt. Der Assistent bekommt Adresse und Token und liest danach
den "Agent Guide", das Handbuch, das beschreibt, wie er hier arbeiten soll. Der
Token gehört wie ein Passwort nur in die Konfiguration des Assistenten, nicht in
ein Dokument.

Bevor der Assistent etwas speichert, sagt er kurz, was er ablegen will: Titel,
worum es geht, in welcher Abteilung. Den ganzen Text muss niemand vorher lesen;
er steht danach im Dokument und lässt sich jederzeit korrigieren, jede frühere
Fassung bleibt erhalten. Wer einem Assistenten so weit vertraut, dass er ohne
Rückfrage speichern darf, schaltet das beim Token ein ("Agent darf ohne
Rückfrage speichern"). Er sagt dann hinterher, was er abgelegt hat. Jede
Änderung steht im Protokoll, und wenn eine Freigabe verlangt ist, wartet das
Dokument trotzdem darauf. Ausschalten lässt sich das jederzeit.

## Was der Assistent sich merkt

Neben dem gemeinsamen Bestand hat jeder Assistent ein eigenes kleines Gedächtnis
je Projekt: Notizen wie "das haben wir entschieden", "das ist noch offen", "hier
sind wir stehen geblieben". Diese Notizen sieht nur die Person, der der Token
gehört, auch kein Admin. Der Assistent schreibt sie ohne Rückfrage, und was einen
Monat lang nicht mehr gebraucht wurde, verschwindet von selbst. Was für andere
wichtig wird, macht er auf Wunsch zu einem richtigen Dokument.

Zu Beginn einer Sitzung holt sich der Assistent mit einem Blick alles zu einem
Projekt: seine Notizen, die zuletzt geänderten Dokumente und, wenn das Projekt
eingetragen ist, Repository und Ticketprojekt dazu.

## Zugänge zu anderen Diensten: Meine Geheimnisse

Soll ein Assistent andere Dienste nutzen, etwa ein Ticketsystem oder eine
Paketablage, braucht er deren Zugangsschlüssel. Die gehören nicht in seine
Konfiguration und schon gar nicht in den Chat. Stattdessen legt man sie unter
"Meine Geheimnisse" ab: mit einem Namen, wofür er ist und an welche Adressen er
gehen darf. Der Wert wird verschlüsselt gespeichert und nie wieder angezeigt.

Der Assistent sieht den Schlüssel nie. Er nennt nur den Namen und was er beim
anderen Dienst tun will; The Knowledge setzt den Schlüssel selbst ein und schickt
die Anfrage ab, aber nur an die erlaubten Adressen. Genauso geht es mit
SSH-Schlüsseln: der Assistent nennt Rechner und Befehl, The Knowledge meldet sich
mit dem Schlüssel an und führt den Befehl aus. Jede Nutzung steht im
Protokoll. Damit das geht, muss man es beim Token einmal erlauben ("Agent darf
meine Geheimnisse nutzen").

## Abläufe, Tickets und Repositories

**Abläufe, die jeder Assistent kennt.** Ein Dokument, dessen Titel mit "Prompt:"
beginnt, etwa "Prompt: Release bauen", erscheint bei jedem angeschlossenen
Assistenten im Menü der Vorlagen. Stellen wie {{version}} fragt der Assistent
beim Aufruf ab. So schreibt man einen Ablauf einmal auf, und alle arbeiten danach.

**Tickets.** Ein Dokument lässt sich mit den Tickets verknüpfen, zu denen es
gehört. Ist ein Ticket erledigt, ohne dass seine Dokumente danach noch einmal
angefasst wurden, erinnert The Knowledge daran, die Entscheidung festzuhalten.

**Repositories.** Beschreibungen und Entscheidungsdokumente aus den
Code-Repositories können hier automatisch erscheinen, mit dem Namen des
Repositorys im Titel. Sie werden im Repository geändert, nicht hier; jede
Änderung dort kommt von selbst nach.

## Aufgabenlisten: viele kleine Aufgaben am Stück

Gibt man dem Assistenten einen Stapel ähnlicher kleiner Aufgaben, etwa "geh diese
30 Tickets durch", legt er eine Aufgabenliste an und arbeitet sie selbstständig ab,
statt bei jeder einzelnen nachzufragen. Braucht eine Aufgabe eine Entscheidung,
parkt er sie mit seiner Frage und macht mit der nächsten weiter. Unter "Aufgaben"
sieht man jede Liste mit ihrem Fortschritt, beantwortet die gesammelten Fragen auf
einmal, und die beantworteten Aufgaben gehen zurück in die Liste. Am Ende wird die
Liste abgeschlossen: das Protokoll wird zum Abschlussbericht und bleibt bei der
Liste gespeichert.

## Gescannte Seiten und Fotos

Unter "Scan-Import" lädt man gescannte PDFs oder Fotos von Buchseiten und
Arbeitsblättern hoch, zum Beispiel ein Kapitel in drei Dateien. Dazu gibt man die
Quelle an: beim Buch Titel, Auflage und die gedruckte Seitenzahl der ersten Seite,
sonst einen Titel, der sagt, woher es stammt. The Knowledge liest die Seiten selbst,
markiert unsichere Stellen und zeigt Bild und Text nebeneinander. Was nicht stimmt,
korrigiert man oder lässt es den Assistenten korrigieren, dann wird es ein Dokument,
das bei jeder Fundstelle Buch und Seite nennt.

## Warum sich der Aufwand lohnt

Ein einzelnes Dokument ist eine Notiz. Viele verknüpfte Dokumente ergeben einen
Bestand, in dem sich Zusammenhänge finden lassen, die niemand einzeln
aufgeschrieben hat. Ein angeschlossener Assistent greift dann auf den ganzen
Bestand zu und folgt den Verbindungen zwischen den Dingen, nicht nur den
Treffern einer einzelnen Textsuche.
