# Verwaltung

Dieses Kapitel richtet sich an Admins und Supervisoren.

## Konten und Gruppen

Unter **Admin** legst du Konten an (Login, Rolle, Gruppen, erstes Passwort), änderst
Rollen und löschst Konten. Gruppen fassen Personen zusammen und werden an
Abteilungen angehängt.

## Einstellungen

- **Freigabe**: Neue Dokumente von user1 und user2 warten auf Freigabe.
- **Sprache** der Installation für neue Konten.
- **Kurator**: wie oft der Bestand geprüft wird.
- **Benachrichtigungen** per Webhook oder E-Mail: Sicherung fehlgeschlagen, Dienste
  nicht erreichbar, Dokumente warten zu lange auf Freigabe, ein wöchentlicher
  Überblick.

## Dashboard

Aktivität, Suchstatistik, Speicherplatz, Stand der Sicherung und die Antwortzeiten
je Werkzeug auf einen Blick.

## Kurator

Der Kurator prüft regelmäßig den Bestand und meldet: Dokumente ohne Abteilung oder
Verknüpfung, abgelaufene, liegengebliebene Entwürfe, zu große oder schlecht
geschnittene Dokumente, mögliche Duplikate und Fragen, die oft gesucht, aber schlecht
beantwortet werden. Ein Assistent kann diese Liste abarbeiten.

## Audit-Log

Wer hat wann was an welchem Dokument, welcher Abteilung oder welchem Konto getan, mit
Änderungsansicht und Herkunft (Browser oder Assistent mit Token-Name).

## Sicherung

TK sichert sich täglich selbst, prüft jede Sicherung und hält sie 7 Tage, 4 Wochen und
6 Monate vor. Eine verschlüsselte Kopie kann außer Haus gehen (S3 oder SFTP).
