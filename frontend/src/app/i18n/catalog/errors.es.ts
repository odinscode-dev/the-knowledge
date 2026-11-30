import type { errorsEn } from "./errors.en";

export const errorsEs: typeof errorsEn = {
  "error.http_error": "La solicitud ha fallado ({status}).",

  // General
  "error.internal_error": "Algo ha ido mal en el servidor.",
  "error.invalid_json": "No se ha podido leer la solicitud.",
  "error.unauthenticated": "No hay ninguna sesión iniciada.",
  "error.admin_only": "Solo los administradores pueden hacerlo.",
  "error.staff_only": "Solo los administradores y supervisores pueden hacerlo.",
  "error.method_not_allowed": "Esta solicitud no está permitida.",
  "error.endpoint_not_found": "Ese punto de acceso no existe.",
  "error.rate_limited":
    "Demasiadas solicitudes. Conviene esperar un momento y volver a intentarlo.",
  "error.body_unreadable": "No se ha podido leer el contenido de la solicitud.",
  "error.multipart_invalid": "No se ha podido leer la subida.",
  "error.file_field_missing": "No se ha enviado ningún archivo.",
  "error.file_unreadable": "No se ha podido leer el archivo.",
  "error.query_required": "Hace falta un término de búsqueda.",
  "error.query_too_long": "La consulta es demasiado larga: como máximo {max} caracteres.",
  "error.seed_required": "Hace falta un punto de partida.",
  "error.seed_too_short":
    "El punto de partida es demasiado corto: indica al menos 3 caracteres de un nombre.",
  "error.traversal_too_broad":
    "El punto de partida coincide con demasiadas conexiones: usa un nombre más concreto o menos pasos.",
  "error.days_invalid": "El número de días debe ser un entero positivo.",
  "error.limit_invalid": "El tamaño de página debe ser un entero positivo.",
  "error.cursor_invalid": "El cursor no procede de una página anterior con el mismo orden.",
  "error.sort_invalid": "Se puede ordenar por fecha de creación, fecha de cambio o título.",
  "error.order_invalid": "La dirección de orden debe ser ascendente o descendente.",
  "error.status_invalid": "Filtro de estado desconocido.",
  "error.validity_invalid": "Filtro de validez desconocido.",
  "error.attachments_invalid": "Filtro de adjuntos desconocido.",
  "error.query_param_range": "{name} debe estar entre 1 y {max}.",

  // Sign-in and account
  "error.login_invalid": "Usuario o contraseña incorrectos.",
  "error.login_fields_required": "Hacen falta usuario y contraseña.",
  "error.login_name_invalid":
    "El nombre de usuario no puede estar vacío ni contener @ ni espacios.",
  "error.auth_unavailable": "El servicio de inicio de sesión no está disponible.",
  "error.password_change_required": "Primero hay que cambiar la contraseña.",
  "error.password_required": "Hace falta una contraseña.",
  "error.new_password_required": "Hace falta una contraseña nueva.",
  "error.current_password_required": "Introduce tu contraseña actual.",
  "error.current_password_invalid": "La contraseña actual no es correcta.",
  "error.password_needs_session":
    "La contraseña solo se puede cambiar en la interfaz web, nunca mediante un token.",
  "error.password_weak": "La contraseña no cumple los requisitos ({detail}).",
  "error.profile_not_found": "No se ha encontrado ningún perfil.",
  "error.user_not_found": "No existe ese usuario.",
  "error.user_exists": "Ya existe un usuario con este nombre.",
  "error.role_invalid": "El rol debe ser admin, supervisor, user1 o user2.",
  "error.cannot_delete_self": "No se puede eliminar la propia cuenta.",
  "error.cannot_change_own_role": "No se puede cambiar el propio rol.",

  // Groups, members and departments
  "error.group_required": "Hace falta al menos un grupo.",
  "error.groups_not_allowed":
    "Las cuentas de administrador y supervisor ven todos los grupos y no se asignan a ninguno.",
  "error.group_unknown": "Cada grupo debe ser un grupo existente.",
  "error.user_and_group_required": "Hacen falta un usuario y un grupo.",
  "error.group_id_required": "Hace falta un grupo.",
  "error.membership_not_found": "No existe esa pertenencia.",
  "error.already_group_member": "Ya es miembro de este grupo.",
  "error.member_add_forbidden": "No está permitido añadir a este miembro.",
  "error.member_remove_forbidden": "No está permitido quitar a este miembro.",
  "error.name_reserved": "Este nombre está reservado para el sistema.",
  "error.name_required": "Hace falta un nombre.",
  "error.name_too_long": "El nombre puede tener como máximo {max} caracteres.",
  "error.name_charset":
    "El nombre solo puede contener letras, números, espacios, guiones y guiones bajos.",
  "error.group_not_found": "No existe ese grupo.",
  "error.group_name_taken": "Ya existe un grupo con este nombre.",
  "error.group_create_forbidden": "No está permitido crear grupos.",
  "error.group_rename_forbidden": "No está permitido renombrar este grupo.",
  "error.group_delete_forbidden": "No está permitido eliminar este grupo.",
  "error.department_or_group_not_found": "No existe ese departamento o grupo.",
  "error.group_attach_forbidden": "No está permitido dar a los grupos acceso a departamentos.",
  "error.group_detach_forbidden":
    "No está permitido quitar a los grupos el acceso a departamentos.",
  "error.group_already_attached": "Este grupo ya tiene acceso a este departamento.",
  "error.group_not_attached": "Este grupo no tiene acceso a este departamento.",
  "error.department_id_required": "Hace falta un departamento.",
  "error.department_name_taken": "Ya existe un departamento con este nombre.",
  "error.department_create_forbidden": "No está permitido crear departamentos.",
  "error.department_update_forbidden": "No está permitido modificar este departamento.",
  "error.department_delete_forbidden": "No está permitido eliminar este departamento.",
  "error.department_reserved_rename":
    "Este departamento está reservado por el sistema y no se puede renombrar.",
  "error.department_reserved_delete":
    "Este departamento está reservado por el sistema y no se puede eliminar.",
  "error.department_not_found_or_not_deletable":
    "No existe ese departamento, o no se puede eliminar.",
  "error.department_not_found_or_not_changeable":
    "No existe ese departamento, o no se puede modificar.",
  "error.department_required": "Elige un departamento donde archivar el documento.",
  "error.no_departments":
    "Todavía no hay ningún departamento. Un admin debe crear uno antes de poder añadir documentos.",
  "error.department_unknown": 'Departamento desconocido: "{ref}".',

  // Documents
  "error.document_id_required": "Hace falta un documento.",
  "error.document_not_found": "No existe ese documento.",
  "error.document_not_found_or_hidden": "No existe ese documento, o no es visible.",
  "error.document_not_pending": "No existe ese documento, o ya está aprobado.",
  "error.document_not_rejectable": "No existe ese documento, o no está pendiente de aprobación.",
  "error.document_or_department_not_found": "No existe ese documento o departamento.",
  "error.document_and_attachment_required": "Hacen falta un documento y un adjunto.",
  "error.attachment_not_found": "No existe ese adjunto.",
  "error.attachment_too_large": "El adjunto supera el límite de {max} MiB.",
  "error.upload_too_large": "La subida supera el límite de {max} MiB.",
  "error.title_required": "Hace falta un título.",
  "error.no_content_to_store": "No hay contenido que guardar.",
  "error.no_content_to_ingest": "No hay contenido que añadir.",
  "error.file_not_stored": "No hay ningún archivo guardado para este documento.",
  "error.preview_unavailable": "Este documento no tiene vista previa.",
  "error.version_number_invalid": "Número de versión no válido.",
  "error.version_not_found": "No existe esa versión del documento.",
  "error.version_no_text": "Esta versión no tiene texto que se pueda restaurar.",
  "error.version_purge_forbidden":
    "Solo los administradores y los supervisores pueden eliminar versiones archivadas.",
  "error.document_already_in_department": "El documento ya está en este departamento.",
  "error.document_not_in_department": "El documento no está en este departamento.",
  "error.document_create_forbidden":
    "No está permitido crear este documento ni archivarlo en alguno de estos departamentos.",
  "error.approve_now_forbidden":
    "Solo los administradores y supervisores pueden crear un documento ya aprobado.",
  "error.document_update_forbidden":
    "Solo quien creó el documento, los administradores y los supervisores pueden modificarlo.",
  "error.document_delete_forbidden":
    "Solo quien creó el documento, los administradores y los supervisores pueden eliminarlo.",
  "error.document_attach_forbidden":
    "Solo quien creó el documento, los administradores y los supervisores pueden adjuntarle archivos.",
  "error.attachment_delete_forbidden":
    "Solo quien creó el documento, los administradores y los supervisores pueden eliminar sus adjuntos.",
  "error.validity_forbidden":
    "Solo quien creó el documento, los administradores y los supervisores pueden cambiar su vigencia.",
  "error.validity_change_empty":
    "No hay nada que cambiar: indica válido, válido desde o válido hasta.",
  "error.validity_date_invalid": "No es una fecha válida ({detail}).",
  "error.validity_range_invalid": "El final de la vigencia debe ser posterior a su inicio.",
  "error.validity_reason_too_long": "El motivo tiene más de {max} caracteres.",
  "error.document_restore_forbidden":
    "Solo quien creó el documento, los administradores y los supervisores pueden restaurar una versión.",
  "error.document_reindex_forbidden":
    "Solo quien creó el documento, los administradores y los supervisores pueden reindexarlo.",
  "error.document_file_forbidden": "No está permitido archivar este documento en ese departamento.",
  "error.document_departments_forbidden":
    "No está permitido cambiar los departamentos de este documento.",
  "error.reindex_sweep_forbidden":
    "Solo los administradores y supervisores pueden iniciar una reindexación de todos los documentos.",
  "error.approve_forbidden": "Solo los administradores y supervisores pueden aprobar.",
  "error.reject_forbidden": "Solo los administradores y supervisores pueden rechazar.",
  "error.reject_reason_required": "Indique el motivo del rechazo.",
  "error.reject_reason_too_long": "El motivo supera los {max} caracteres.",
  "error.chunk_too_large":
    "Un apartado es demasiado grande para el índice de búsqueda. Dividirlo en apartados más pequeños.",
  "error.chunks_invalid": "Los pasajes no son válidos ({detail}).",
  "error.extract_unsupported": "No se puede leer este tipo de archivo.",
  "error.extract_not_text": "El contenido no es texto legible.",
  "error.no_stored_file_to_extract":
    "El documento no tiene un archivo guardado que se pueda volver a leer.",
  "error.entities_invalid": "Las entidades deben ser una lista JSON.",
  "error.relations_invalid": "Las relaciones deben ser una lista JSON.",

  // Tokens
  "error.token_not_found": "No existe ese token.",
  "error.token_restricted_create": "Un token restringido no puede crear tokens.",
  "error.token_restricted_scopes": "Un token restringido no puede cambiar el acceso de los tokens.",
  "error.token_restrict_forbidden":
    "Solo los administradores y supervisores pueden restringir el acceso de un token.",
  "error.secrets_need_session":
    "Los secretos solo se gestionan en la web, nunca mediante un token.",
  "error.admin_needs_session":
    "Esta acción de administración solo es posible en la interfaz web, nunca mediante un token.",
  "error.secret_invalid": "El secreto no se puede guardar: {reason}",
  "error.import_not_found": "Esa importación no existe.",
  "error.import_not_ready":
    "La importación no está lista (todavía se lee, ha fallado o ya está guardada).",
  "error.import_invalid": "La importación no puede hacer eso: {reason}",
  "error.task_not_found": "Esa lista de tareas o tarea no existe.",
  "error.task_invalid": "La lista de tareas no puede hacer eso: {reason}",
  "error.document_read_only":
    "Este documento refleja un archivo de un repositorio y aquí es de solo lectura: cambia el archivo en el repositorio.",
  "error.secret_not_found": "Ese secreto no existe.",
  "error.token_trusted_needs_session":
    "Solo una persona con sesión iniciada en la web puede permitir que un token guarde sin preguntar o use secretos.",
  "error.token_update_empty": "Nada que cambiar: indica el acceso o «sin preguntar».",
  "error.token_scope_forbidden":
    "Solo los administradores y supervisores pueden cambiar el acceso de un token.",
  "error.scope_denied": 'Este token no tiene el acceso "{scope}".',
  "error.scopes_required": "Hace falta al menos un tipo de acceso.",
  "error.scope_unknown": 'Acceso desconocido "{scope}" (permitidos: read, write).',

  // Settings and audit log
  "error.company_name_too_long":
    "El nombre de la empresa puede tener como máximo {max} caracteres.",
  "error.language_invalid": "El idioma debe ser uno de estos: {allowed}.",
  "error.audit_channel_invalid": "El origen debe ser web, API o sistema.",
  "error.audit_since_invalid": "Fecha de inicio no válida: {detail}",
  "error.audit_until_invalid": "Fecha de fin no válida: {detail}",
  "error.audit_cursor_invalid": "Posición no válida en la lista.",
  "error.audit_target_invalid": "El id de destino debe ser un id válido (UUID).",
  "error.search_channel_invalid": "El canal debe ser web o MCP.",
  "error.audit_event_not_found": "No existe esa entrada del registro.",

  // Backups and the off-site copy
  "error.offsite_no_target": "No hay ningún destino externo activo.",
  "error.secrets_key_missing":
    "KS_SECRETS_KEY no está definida en el .env de esta instalación, por lo que no se pueden guardar credenciales (véase README: Backups).",
  "error.notify_url_required": "Se necesita la dirección del webhook.",
  "error.notify_url_invalid": "La dirección del webhook debe empezar por http:// o https://.",
  "error.notify_event_unknown": "Evento de notificación desconocido.",
  "error.notify_threshold_invalid": "Un umbral está fuera del intervalo permitido.",
  "error.notify_no_channel": "No hay ningún webhook al que enviar.",
  "error.notify_unreadable":
    "No se puede abrir el webhook guardado. ¿Es KS_SECRETS_KEY la clave con la que se guardó?",
  "error.target_unreadable": "No se puede leer el destino externo guardado.",
  "error.target_passphrase_immutable":
    "La frase de cifrado no se puede cambiar: las copias ya hechas dejarían de poder leerse. Para empezar con una frase nueva hay que eliminar el destino y añadirlo de nuevo.",
  "error.target_folder_invalid":
    "La carpeta solo puede contener letras, dígitos, espacios y . _ - /",
  "error.target_endpoint_invalid": "El endpoint debe tener la forma https://host:puerto",
  "error.target_bucket_invalid":
    "El nombre del bucket debe tener entre 3 y 63 letras minúsculas, dígitos, puntos o guiones.",
  "error.target_ca_cert_invalid":
    "El certificado de la CA debe ser un certificado PEM (-----BEGIN CERTIFICATE-----).",
  "error.target_ca_cert_unreadable": "No se puede leer el certificado de la CA: {detail}",
  "error.target_region_invalid": "La región no puede contener espacios ni barras.",
  "error.target_s3_keys_required": "Hacen falta la clave de acceso y la clave secreta.",
  "error.target_host_invalid": "El host debe ser un nombre de host o una dirección IP.",
  "error.target_port_invalid": "El puerto debe estar entre 1 y 65535.",
  "error.target_user_required": "Hace falta un usuario.",
  "error.target_host_key_required":
    "Hace falta la clave del host: una línea de `ssh-keyscan <host>`.",
  "error.target_sftp_secret_required": "Hace falta una contraseña o una clave privada.",
  "error.target_kind_unknown": 'Tipo de destino desconocido "{kind}" (s3, sftp).',
  "error.target_passphrase_too_short": "La frase de cifrado debe tener al menos {min} caracteres.",
  "error.not_in_trash": "El documento no está en la papelera.",
  "error.trash_purge_forbidden":
    "Solo los administradores y supervisores pueden eliminar definitivamente un documento de la papelera.",
  "error.backup_schedule_invalid": "La hora de la copia no es válida: {reason}",
  "error.trash_retention_invalid": "El número de días debe estar entre 0 y {max}.",
  "error.curator_interval_invalid":
    "El intervalo del curador debe estar entre {min} y {max} horas.",
  "error.curator_filter_invalid": "Tipo o gravedad de hallazgo desconocidos.",
  "error.curator_format_invalid": "El formato debe ser json o markdown.",
  "error.curator_mute_invalid": "El silenciamiento no es válido: {reason}",
  "error.curator_mute_not_found": "Ese silenciamiento no existe.",
  "error.curator_gap_invalid": "La decisión no es válida: {reason}",
  "error.curator_gap_not_found": "No hay ninguna decisión para este grupo.",
  "error.nul_character":
    "La solicitud contiene un carácter NUL (\\u0000), que no se puede almacenar.",
  "error.server_busy": "Demasiadas cargas grandes a la vez. Inténtelo de nuevo en un momento.",
  "error.invalid_id": "Un id de la solicitud no es válido.",
  "error.length_required": "Debe declararse el tamaño de la carga (Content-Length).",
  "error.notify_mail_host_required": "Se necesita un servidor SMTP.",
  "error.notify_mail_port_invalid": "El puerto SMTP debe estar entre 1 y 65535.",
  "error.notify_mail_security_invalid": "La conexión debe ser STARTTLS, TLS o sin cifrado.",
  "error.notify_mail_from_invalid": "El remitente no es una dirección de correo válida.",
  "error.notify_mail_to_invalid":
    "Indica de una a diez direcciones de correo válidas como destinatarios.",
  "error.notify_mail_insecure_auth": "Una contraseña no se envía por una conexión sin cifrado.",
  "error.notify_no_mail": "No hay un canal de correo configurado al que enviar.",
};
