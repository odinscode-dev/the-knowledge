import type { errorsEn } from "./errors.en";

export const errorsDe: typeof errorsEn = {
  "error.http_error": "Die Anfrage ist fehlgeschlagen ({status}).",

  // General
  "error.internal_error": "Auf dem Server ist etwas schiefgegangen.",
  "error.invalid_json": "Die Anfrage konnte nicht gelesen werden.",
  "error.unauthenticated": "Nicht angemeldet.",
  "error.admin_only": "Das dürfen nur Admins.",
  "error.staff_only": "Das dürfen nur Admins und Supervisoren.",
  "error.method_not_allowed": "Diese Anfrage ist nicht erlaubt.",
  "error.endpoint_not_found": "Diese Schnittstelle gibt es nicht.",
  "error.rate_limited": "Zu viele Anfragen. Kurz warten und erneut versuchen.",
  "error.body_unreadable": "Der Inhalt der Anfrage konnte nicht gelesen werden.",
  "error.multipart_invalid": "Der Upload konnte nicht gelesen werden.",
  "error.file_field_missing": "Es wurde keine Datei gesendet.",
  "error.file_unreadable": "Die Datei konnte nicht gelesen werden.",
  "error.query_required": "Ein Suchbegriff ist erforderlich.",
  "error.query_too_long": "Die Suchanfrage ist zu lang: höchstens {max} Zeichen.",
  "error.seed_required": "Ein Ausgangspunkt ist erforderlich.",
  "error.seed_too_short": "Der Suchbegriff ist zu kurz: mindestens 3 Zeichen eines Namens angeben.",
  "error.traversal_too_broad":
    "Der Suchbegriff trifft zu viele Verbindungen: einen genaueren Namen oder weniger Schritte wählen.",
  "error.days_invalid": "Die Anzahl der Tage muss eine positive ganze Zahl sein.",
  "error.limit_invalid": "Die Seitengröße muss eine positive ganze Zahl sein.",
  "error.cursor_invalid":
    "Der Cursor stammt nicht von einer vorherigen Seite mit derselben Sortierung.",
  "error.sort_invalid": "Sortiert werden kann nach Anlagedatum, Änderungsdatum oder Titel.",
  "error.order_invalid": "Die Sortierrichtung muss auf- oder absteigend sein.",
  "error.status_invalid": "Unbekannter Status-Filter.",
  "error.validity_invalid": "Unbekannter Gültigkeits-Filter.",
  "error.attachments_invalid": "Unbekannter Anhang-Filter.",
  "error.query_param_range": "{name} muss zwischen 1 und {max} liegen.",

  // Sign-in and account
  "error.login_invalid": "Benutzername oder Passwort ist falsch.",
  "error.login_fields_required": "Benutzername und Passwort sind erforderlich.",
  "error.login_name_invalid":
    "Der Benutzername darf nicht leer sein und weder @ noch Leerzeichen enthalten.",
  "error.auth_unavailable": "Der Anmeldedienst ist nicht erreichbar.",
  "error.password_change_required": "Das Passwort muss zuerst geändert werden.",
  "error.password_required": "Ein Passwort ist erforderlich.",
  "error.new_password_required": "Ein neues Passwort ist erforderlich.",
  "error.current_password_required": "Bitte das aktuelle Passwort angeben.",
  "error.current_password_invalid": "Das aktuelle Passwort stimmt nicht.",
  "error.password_needs_session":
    "Das Passwort lässt sich nur in der Weboberfläche ändern, nie über einen Token.",
  "error.password_weak": "Das Passwort erfüllt die Anforderungen nicht ({detail}).",
  "error.profile_not_found": "Kein Profil gefunden.",
  "error.user_not_found": "Diesen Benutzer gibt es nicht.",
  "error.user_exists": "Ein Benutzer mit diesem Namen existiert bereits.",
  "error.role_invalid": "Die Rolle muss admin, supervisor, user1 oder user2 sein.",
  "error.cannot_delete_self": "Das eigene Konto lässt sich nicht löschen.",
  "error.cannot_change_own_role": "Die eigene Rolle lässt sich nicht ändern.",

  // Groups, members and departments
  "error.group_required": "Mindestens eine Gruppe ist erforderlich.",
  "error.groups_not_allowed":
    "Admin- und Supervisor-Konten sehen alle Gruppen und bekommen keine Gruppe zugewiesen.",
  "error.group_unknown": "Jede Gruppe muss eine bestehende Gruppe sein.",
  "error.user_and_group_required": "Ein Benutzer und eine Gruppe sind erforderlich.",
  "error.group_id_required": "Eine Gruppe ist erforderlich.",
  "error.membership_not_found": "Diese Mitgliedschaft gibt es nicht.",
  "error.already_group_member": "Bereits Mitglied dieser Gruppe.",
  "error.member_add_forbidden": "Dieses Mitglied hinzuzufügen ist nicht erlaubt.",
  "error.member_remove_forbidden": "Dieses Mitglied zu entfernen ist nicht erlaubt.",
  "error.name_reserved": "Dieser Name ist für das System reserviert.",
  "error.name_required": "Ein Name ist erforderlich.",
  "error.name_too_long": "Der Name darf höchstens {max} Zeichen lang sein.",
  "error.name_charset":
    "Der Name darf nur Buchstaben, Ziffern, Leerzeichen, Bindestriche und Unterstriche enthalten.",
  "error.group_not_found": "Diese Gruppe gibt es nicht.",
  "error.group_name_taken": "Eine Gruppe mit diesem Namen existiert bereits.",
  "error.group_create_forbidden": "Gruppen anzulegen ist nicht erlaubt.",
  "error.group_rename_forbidden": "Diese Gruppe umzubenennen ist nicht erlaubt.",
  "error.group_delete_forbidden": "Diese Gruppe zu löschen ist nicht erlaubt.",
  "error.department_or_group_not_found": "Diese Abteilung oder Gruppe gibt es nicht.",
  "error.group_attach_forbidden": "Gruppen den Zugriff auf Abteilungen zu geben ist nicht erlaubt.",
  "error.group_detach_forbidden":
    "Gruppen den Zugriff auf Abteilungen zu entziehen ist nicht erlaubt.",
  "error.group_already_attached": "Diese Gruppe hat bereits Zugriff auf diese Abteilung.",
  "error.group_not_attached": "Diese Gruppe hat keinen Zugriff auf diese Abteilung.",
  "error.department_id_required": "Eine Abteilung ist erforderlich.",
  "error.department_name_taken": "Eine Abteilung mit diesem Namen existiert bereits.",
  "error.department_create_forbidden": "Abteilungen anzulegen ist nicht erlaubt.",
  "error.department_update_forbidden": "Diese Abteilung zu ändern ist nicht erlaubt.",
  "error.department_delete_forbidden": "Diese Abteilung zu löschen ist nicht erlaubt.",
  "error.department_reserved_rename":
    "Diese Abteilung ist für das System reserviert und lässt sich nicht umbenennen.",
  "error.department_reserved_delete":
    "Diese Abteilung ist für das System reserviert und lässt sich nicht löschen.",
  "error.department_not_found_or_not_deletable":
    "Diese Abteilung gibt es nicht, oder sie darf nicht gelöscht werden.",
  "error.department_not_found_or_not_changeable":
    "Diese Abteilung gibt es nicht, oder sie darf nicht geändert werden.",
  "error.department_required": "Wähle eine Abteilung, in der das Dokument abgelegt wird.",
  "error.no_departments":
    "Es gibt noch keine Abteilung. Ein Admin muss zuerst eine anlegen, dann lassen sich Dokumente hinzufügen.",
  "error.department_unknown": 'Unbekannte Abteilung: "{ref}".',

  // Documents
  "error.document_id_required": "Ein Dokument ist erforderlich.",
  "error.document_not_found": "Dieses Dokument gibt es nicht.",
  "error.document_not_found_or_hidden":
    "Dieses Dokument gibt es nicht, oder es ist nicht sichtbar.",
  "error.document_not_pending": "Dieses Dokument gibt es nicht, oder es ist bereits freigegeben.",
  "error.document_not_rejectable":
    "Dieses Dokument gibt es nicht, oder es wartet nicht auf Freigabe.",
  "error.document_or_department_not_found": "Dieses Dokument oder diese Abteilung gibt es nicht.",
  "error.document_and_attachment_required": "Ein Dokument und ein Anhang sind erforderlich.",
  "error.attachment_not_found": "Diesen Anhang gibt es nicht.",
  "error.attachment_too_large": "Der Anhang ist größer als die Grenze von {max} MiB.",
  "error.upload_too_large": "Die Datei ist größer als die Grenze von {max} MiB.",
  "error.title_required": "Ein Titel ist erforderlich.",
  "error.no_content_to_store": "Es gibt keinen Inhalt zum Speichern.",
  "error.no_content_to_ingest": "Es gibt keinen Inhalt zum Hinzufügen.",
  "error.file_not_stored": "Für dieses Dokument ist keine Datei gespeichert.",
  "error.preview_unavailable": "Für dieses Dokument gibt es keine Vorschau.",
  "error.version_number_invalid": "Ungültige Versionsnummer.",
  "error.version_not_found": "Diese Version des Dokuments gibt es nicht.",
  "error.version_no_text": "Diese Version enthält keinen Text, der sich wiederherstellen ließe.",
  "error.version_purge_forbidden":
    "Nur Admins und Supervisor dürfen archivierte Versionen löschen.",
  "error.document_already_in_department": "Das Dokument liegt bereits in dieser Abteilung.",
  "error.document_not_in_department": "Das Dokument liegt nicht in dieser Abteilung.",
  "error.document_create_forbidden":
    "Dieses Dokument anzulegen oder in eine dieser Abteilungen abzulegen ist nicht erlaubt.",
  "error.approve_now_forbidden":
    "Nur Admins und Supervisoren können ein Dokument sofort freigegeben anlegen.",
  "error.document_update_forbidden":
    "Nur wer das Dokument angelegt hat sowie Admins und Supervisor dürfen es ändern.",
  "error.document_delete_forbidden":
    "Nur wer das Dokument angelegt hat sowie Admins und Supervisor dürfen es löschen.",
  "error.document_attach_forbidden":
    "Nur wer das Dokument angelegt hat sowie Admins und Supervisor dürfen Dateien anhängen.",
  "error.attachment_delete_forbidden":
    "Nur wer das Dokument angelegt hat sowie Admins und Supervisor dürfen Anhänge löschen.",
  "error.validity_forbidden":
    "Nur wer das Dokument angelegt hat sowie Admins und Supervisor dürfen seine Gültigkeit ändern.",
  "error.validity_change_empty":
    "Es ist nichts zu ändern: Gib gültig, gültig ab oder gültig bis an.",
  "error.validity_date_invalid": "Kein gültiges Datum ({detail}).",
  "error.validity_range_invalid": "Das Ende der Gültigkeit muss nach ihrem Beginn liegen.",
  "error.validity_reason_too_long": "Die Begründung ist länger als {max} Zeichen.",
  "error.document_restore_forbidden":
    "Nur wer das Dokument angelegt hat sowie Admins und Supervisor dürfen eine Version wiederherstellen.",
  "error.document_reindex_forbidden":
    "Nur wer das Dokument angelegt hat sowie Admins und Supervisor dürfen es neu indexieren.",
  "error.document_file_forbidden":
    "Dieses Dokument in diese Abteilung abzulegen ist nicht erlaubt.",
  "error.document_departments_forbidden":
    "Die Abteilungen dieses Dokuments zu ändern ist nicht erlaubt.",
  "error.reindex_sweep_forbidden":
    "Nur Admins und Supervisor dürfen eine Neuindexierung aller Dokumente starten.",
  "error.approve_forbidden": "Nur Admins und Supervisor dürfen freigeben.",
  "error.reject_forbidden": "Nur Admins und Supervisor dürfen ablehnen.",
  "error.reject_reason_required": "Bitte einen Grund angeben.",
  "error.reject_reason_too_long": "Der Grund ist länger als {max} Zeichen.",
  "error.chunk_too_large":
    "Ein Abschnitt ist zu groß für den Suchindex. In kleinere Abschnitte teilen.",
  "error.chunks_invalid": "Die Passagen sind ungültig ({detail}).",
  "error.extract_unsupported": "Dieser Dateityp lässt sich nicht lesen.",
  "error.extract_not_text": "Der Inhalt ist kein lesbarer Text.",
  "error.no_stored_file_to_extract":
    "Das Dokument hat keine gespeicherte Datei, die sich erneut lesen ließe.",
  "error.entities_invalid": "Die Entitäten müssen eine JSON-Liste sein.",
  "error.relations_invalid": "Die Relationen müssen eine JSON-Liste sein.",

  // Tokens
  "error.token_not_found": "Dieses Token gibt es nicht.",
  "error.token_restricted_create": "Ein eingeschränktes Token kann keine Token anlegen.",
  "error.token_restricted_scopes":
    "Ein eingeschränktes Token kann den Zugriff von Token nicht ändern.",
  "error.token_restrict_forbidden":
    "Nur Admins und Supervisor können den Zugriff eines Tokens einschränken.",
  "error.secrets_need_session": "Geheimnisse werden nur im Web verwaltet, nie über ein Token.",
  "error.admin_needs_session":
    "Diese Admin-Aktion geht nur in der Weboberfläche, nie über einen Token.",
  "error.secret_invalid": "Das Geheimnis kann nicht gespeichert werden: {reason}",
  "error.import_not_found": "Diesen Import gibt es nicht.",
  "error.import_not_ready":
    "Der Import ist nicht bereit (wird noch gelesen, ist fehlgeschlagen oder schon gespeichert).",
  "error.import_invalid": "Das geht mit diesem Import nicht: {reason}",
  "error.task_not_found": "Diese Aufgabenliste oder Aufgabe gibt es nicht.",
  "error.task_invalid": "Das geht bei dieser Aufgabenliste nicht: {reason}",
  "error.document_read_only":
    "Dieses Dokument spiegelt eine Datei aus einem Repository und ist hier schreibgeschützt: Ändere die Datei im Repository.",
  "error.secret_not_found": "Dieses Geheimnis gibt es nicht.",
  "error.token_trusted_needs_session":
    "Nur eine im Web angemeldete Person kann einem Token erlauben, ohne Rückfrage zu speichern oder Geheimnisse zu nutzen.",
  "error.token_update_empty": "Nichts zu ändern: Zugriff oder „ohne Rückfrage“ angeben.",
  "error.token_scope_forbidden":
    "Nur Admins und Supervisor können den Zugriff eines Tokens ändern.",
  "error.scope_denied": 'Dieses Token hat den Zugriff "{scope}" nicht.',
  "error.scopes_required": "Mindestens eine Zugriffsart ist erforderlich.",
  "error.scope_unknown": 'Unbekannte Zugriffsart "{scope}" (erlaubt: read, write).',

  // Settings and audit log
  "error.company_name_too_long": "Der Firmenname darf höchstens {max} Zeichen lang sein.",
  "error.language_invalid": "Die Sprache muss eine von diesen sein: {allowed}.",
  "error.audit_channel_invalid": "Die Herkunft muss Web, API oder System sein.",
  "error.audit_since_invalid": "Ungültiges Startdatum: {detail}",
  "error.audit_until_invalid": "Ungültiges Enddatum: {detail}",
  "error.audit_cursor_invalid": "Ungültige Position in der Liste.",
  "error.audit_target_invalid": "Die Ziel-ID muss eine gültige ID (UUID) sein.",
  "error.search_channel_invalid": "Der Kanal muss Web oder MCP sein.",
  "error.audit_event_not_found": "Diesen Protokolleintrag gibt es nicht.",

  // Backups and the off-site copy
  "error.offsite_no_target": "Es gibt kein aktives Ziel außer Haus.",
  "error.secrets_key_missing":
    "KS_SECRETS_KEY ist in der .env dieser Installation nicht gesetzt, deshalb lassen sich keine Zugangsdaten speichern (siehe README: Backups).",
  "error.notify_url_required": "Eine Webhook-Adresse ist erforderlich.",
  "error.notify_url_invalid": "Die Webhook-Adresse muss mit http:// oder https:// beginnen.",
  "error.notify_event_unknown": "Unbekanntes Ereignis für Benachrichtigungen.",
  "error.notify_threshold_invalid": "Ein Schwellwert liegt außerhalb des erlaubten Bereichs.",
  "error.notify_no_channel": "Es ist kein Webhook eingerichtet, an den gesendet werden könnte.",
  "error.notify_unreadable":
    "Der gespeicherte Webhook lässt sich nicht öffnen. Ist KS_SECRETS_KEY der Schlüssel, mit dem er gespeichert wurde?",
  "error.target_unreadable": "Das gespeicherte Ziel außer Haus lässt sich nicht lesen.",
  "error.target_passphrase_immutable":
    "Die Passphrase der Verschlüsselung lässt sich nicht ändern: bereits gemachte Kopien wären sonst nicht mehr lesbar. Das Ziel entfernen und neu anlegen, um mit einer neuen Passphrase zu beginnen.",
  "error.target_folder_invalid":
    "Der Ordner darf nur Buchstaben, Ziffern, Leerzeichen und . _ - / enthalten.",
  "error.target_endpoint_invalid": "Der Endpunkt muss wie https://host:port aussehen.",
  "error.target_bucket_invalid":
    "Der Bucket-Name muss aus 3 bis 63 Kleinbuchstaben, Ziffern, Punkten oder Bindestrichen bestehen.",
  "error.target_ca_cert_invalid":
    "Das CA-Zertifikat muss ein PEM-Zertifikat sein (-----BEGIN CERTIFICATE-----).",
  "error.target_ca_cert_unreadable": "Das CA-Zertifikat lässt sich nicht lesen: {detail}",
  "error.target_region_invalid": "Die Region darf keine Leerzeichen oder Schrägstriche enthalten.",
  "error.target_s3_keys_required": "Access Key und Secret Key sind erforderlich.",
  "error.target_host_invalid": "Der Host muss ein Hostname oder eine IP-Adresse sein.",
  "error.target_port_invalid": "Der Port muss zwischen 1 und 65535 liegen.",
  "error.target_user_required": "Ein Benutzer ist erforderlich.",
  "error.target_host_key_required":
    "Der Host-Schlüssel ist erforderlich: eine Zeile aus `ssh-keyscan <host>`.",
  "error.target_sftp_secret_required": "Ein Passwort oder ein privater Schlüssel ist erforderlich.",
  "error.target_kind_unknown": 'Unbekannte Zielart "{kind}" (s3, sftp).',
  "error.target_passphrase_too_short":
    "Die Passphrase der Verschlüsselung muss mindestens {min} Zeichen lang sein.",
  "error.not_in_trash": "Das Dokument liegt nicht im Papierkorb.",
  "error.trash_purge_forbidden":
    "Nur Admins und Supervisoren dürfen ein Dokument endgültig aus dem Papierkorb entfernen.",
  "error.backup_schedule_invalid": "Die Sicherungszeit ist nicht gültig: {reason}",
  "error.trash_retention_invalid": "Die Anzahl der Tage muss zwischen 0 und {max} liegen.",
  "error.curator_interval_invalid":
    "Der Abstand der Kurator-Läufe muss zwischen {min} und {max} Stunden liegen.",
  "error.curator_filter_invalid": "Unbekannte Art oder Schwere eines Befunds.",
  "error.curator_format_invalid": "Das Format muss json oder markdown sein.",
  "error.curator_mute_invalid": "Die Stummschaltung ist nicht gültig: {reason}",
  "error.curator_mute_not_found": "Diese Stummschaltung gibt es nicht.",
  "error.curator_gap_invalid": "Die Entscheidung ist nicht gültig: {reason}",
  "error.curator_gap_not_found": "Für diese Gruppe gibt es keine Entscheidung.",
  "error.nul_character":
    "Die Anfrage enthält ein NUL-Zeichen (\\u0000), das sich nicht speichern lässt.",
  "error.server_busy": "Zu viele große Uploads gleichzeitig. Bitte gleich noch einmal versuchen.",
  "error.invalid_id": "Eine Id in der Anfrage ist ungültig.",
  "error.length_required": "Die Größe des Uploads muss angegeben werden (Content-Length).",
  "error.notify_mail_host_required": "Ein SMTP-Server ist erforderlich.",
  "error.notify_mail_port_invalid": "Der SMTP-Port muss zwischen 1 und 65535 liegen.",
  "error.notify_mail_security_invalid":
    "Die Verbindung muss STARTTLS, TLS oder unverschlüsselt sein.",
  "error.notify_mail_from_invalid": "Der Absender ist keine gültige E-Mail-Adresse.",
  "error.notify_mail_to_invalid": "Trage ein bis zehn gültige E-Mail-Adressen als Empfänger ein.",
  "error.notify_mail_insecure_auth":
    "Ein Passwort wird nicht über eine unverschlüsselte Verbindung gesendet.",
  "error.notify_no_mail": "Es ist kein E-Mail-Kanal eingerichtet, an den gesendet werden könnte.",
};
