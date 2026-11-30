# Meine Geheimnisse

Soll dein Assistent andere Dienste nutzen, etwa das Ticketsystem, das
Bestellsystem oder das Labor-Informationssystem (LIMS), braucht er deren
Zugangsschlüssel. Die gehören nicht in seine
Konfiguration und nicht in den Chat. Stattdessen legst du sie unter **Meine
Geheimnisse** ab.

![Geheimnisse über TK](images/secrets.svg)

## Zugang zu einem Webdienst

Je Geheimnis: ein Name (so nennt es der Assistent), wofür es ist, der Wert, wie er
eingesetzt wird (zum Beispiel als Header `Authorization: Bearer …`) und an welche
Adressen er gehen darf. Der Wert wird verschlüsselt gespeichert und nie wieder
angezeigt.

Der Assistent sieht den Schlüssel nie. Er nennt nur den Namen und die Anfrage; TK
setzt den Schlüssel ein und sendet sie, aber nur an die erlaubten Adressen.
*Beispiel:* Frank lässt seinen Assistenten die zwei neuen GC-Säulen im Bestellsystem
anlegen; der Zugang liegt als Geheimnis "bestellsystem" in TK.

## SSH-Schlüssel

Genauso für Rechner: Du hinterlegst einen privaten SSH-Schlüssel, den Login-Namen
und die erlaubten Rechner, zum Beispiel den Server der Chromatographie-Software, von
dem der Assistent die Ergebnisse einer Messreihe abholt. Der Assistent nennt Rechner und Befehl, TK meldet sich an
und führt ihn aus. Beim ersten Kontakt merkt sich TK den Fingerabdruck des Rechners
und lehnt später einen anderen ab.

## Sicherheit

- Jede Nutzung steht im Protokoll.
- Damit es überhaupt geht, muss es beim Token erlaubt sein ("Agent darf meine
  Geheimnisse nutzen").
- Ein Geheimnis gehört dir allein; den Wert sieht niemand, auch kein Admin.
