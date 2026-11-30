# Bienvenido a The Knowledge

Este texto no explica cómo está construido el servidor, para eso hay otros
documentos. Explica **para qué sirve The Knowledge** y **cómo trabajar con él**,
para que resulte útil desde el primer día.

## Para qué sirve

The Knowledge es un lugar para conocimiento que debe poder encontrarse más
tarde: decisiones, hallazgos, instrucciones, investigación, sucesos. Puede
servir a un equipo, a un proyecto concreto o a una sola persona, por ejemplo a
alguien que escribe libros o investiga.

Los asistentes de IA conectados a este servidor leen y escriben aquí igual que
las personas. Un hallazgo anotado hoy vuelve a aparecer dentro de tres meses,
durante una tarea completamente distinta, sin tener que averiguarlo de nuevo.

## Cómo es el conocimiento aquí

Cada entrada es un documento: una cosa completa que se entiende por sí sola.
Puede ser una decisión, un error con su solución, unas instrucciones, una nota
de investigación o un suceso. Un documento tiene un título claro y suele ocupar
de un párrafo a una página. Muchos documentos así forman el conjunto.

## El conocimiento se conecta

Aquí un documento nunca está del todo solo. Al guardarlo se anota de qué
*trata*: qué personas, cosas, componentes, lugares o decisiones aparecen en él.
Esas cosas se relacionan entre sí. Así surge, junto al texto, una segunda red,
el grafo de relaciones, sin que nadie tenga que trazar una conexión a mano.

**Ejemplo en un equipo.** En enero se anota una decisión sobre la estrategia de
copias de seguridad en la que aparecen "Postgres" y "almacenamiento de
objetos". En marzo otra persona anota una guía de operación que también
menciona "Postgres". Ninguno de los textos se refiere al otro. La pregunta
"¿Qué está relacionado con Postgres?" muestra ambos igualmente, porque ambos
tratan de lo mismo.

**Ejemplo al escribir un libro.** Una ficha de personaje menciona a "Marta" y a
su ciudad natal, "Vilna". Medio año después se añaden una nota de investigación
sobre la historia de Vilna y una escena descartada en la que Marta deja su
hogar. Ninguno de estos documentos nombra a los otros. La pregunta "¿Qué
pertenece a Marta?" muestra la ficha y la escena, y "¿Qué hay sobre Vilna?"
muestra la investigación y la ficha.

Cuantos más documentos se añaden, más conexiones así aparecen. Una entrada
nueva queda dentro de una red formada por todo lo que ya existía.

## Quién ve qué: departamentos y grupos

Cada documento se archiva en uno o varios **departamentos**. Un departamento es
un área temática o un proyecto, por ejemplo "Compras", "Operaciones" o el título
de un libro. Un **grupo** es un conjunto de personas. Los grupos se asignan a
departamentos: los miembros de un grupo ven los documentos de los departamentos
a los que está asignado el grupo.

Un documento nuevo siempre debe archivarse en un departamento; nada se archiva
solo en ningún sitio. Mientras no exista el primer departamento, no se puede
añadir nada. El departamento **Público** (Public) existe desde el principio y lo
ven todas las personas con sesión iniciada; un documento va allí solo cuando es
para todos. Quien guarda algo que no es para todos, como un texto inédito o una
nota confidencial, lo archiva en un departamento propio al que solo esté
asignado el grupo adecuado. Quien trabaja solo necesita un grupo con él mismo
como único miembro.

Crear un departamento nuevo corresponde a una persona con el rol de admin o
supervisor. Las demás lo crean como borrador que solo ven ellas hasta que un
admin lo aprueba.

## Ejemplos de estructura

Son sugerencias, no reglas. Los nombres son inventados y pueden cambiarse.

**Un equipo o una empresa.**
- Departamentos por área de trabajo: "Operaciones", "Compras", "Proyectos de
  clientes".
- Documentos: una decisión con sus motivos, un caso de error con causa y
  solución, unas instrucciones, el acta de una reunión.
- Grupos por responsabilidad: quien trabaja en "Operaciones" ve el departamento
  "Operaciones".

**Una persona que escribe libros.**
- Un departamento por libro y otro para el material que pertenece a varios.
- Documentos: una ficha de personaje, una decisión sobre la trama con su motivo
  ("por qué se reordenó la cronología"), una nota de investigación con su fuente,
  una escena descartada y por qué se descartó.
- Un grupo con el autor o la autora solos, asignado a los departamentos de los
  libros inéditos. Si más adelante se incorpora un editor o una editora, se
  añade al grupo.

**Investigación o trabajo científico.**
- Un departamento por pregunta de investigación.
- Documentos: una fuente con sus afirmaciones principales y una valoración, un
  resultado provisional, una hipótesis descartada con su motivo.
- Referencias a documentos relacionados, para que las fuentes y los resultados
  puedan volver a encontrarse.

## Cómo trabajar con él

- **Buscar en lugar de hojear.** Formular una pregunta en lenguaje normal. No
  hace falta un término técnico ni el título exacto.
- **Seguir desde un hallazgo.** Un documento encontrado viene con sus vecinos en
  el grafo de relaciones: todo lo demás que tiene que ver con las mismas cosas,
  aunque nunca se haya enlazado directamente.
- **Anotar algo uno mismo** cuando un hallazgo, un error o una decisión puedan
  hacer falta de nuevo. Lo que no se escribe se pierde para la próxima vez.
  También lo descartado pertenece ahí, porque evita que alguien vuelva a tomar
  el mismo camino.

## Conectar un asistente de IA

Un asistente que entienda MCP se conecta al servidor con un token de acceso que
uno mismo crea: crear un token nuevo en "Mis tokens". Solo se muestra una vez. Al
asistente se le da la dirección y el token, y después lee el "Agent Guide", el
manual que describe cómo debe trabajar aquí. Como una contraseña, el token solo
debe estar en la configuración del asistente, no en un documento.

Antes de guardar algo, el asistente dice brevemente qué va a guardar: el título,
de qué trata y en qué departamento. Nadie tiene que leer antes el texto completo;
después está en el documento, se puede corregir en cualquier momento y cada
versión anterior se conserva. Quien confíe en un asistente lo suficiente como
para que guarde sin preguntar, lo activa en su token ("El agente puede guardar
sin preguntar"). Entonces dice después qué ha guardado. Cada cambio queda en el
registro y, si se exige aprobación, el documento la sigue esperando. Se puede
desactivar en cualquier momento.

## Lo que el asistente recuerda

Además del conjunto compartido, cada asistente tiene una pequeña memoria propia
por proyecto: notas como "esto es lo que decidimos", "esto sigue abierto", "aquí
nos quedamos". Solo las ve la persona a la que pertenece el token, ni siquiera un
administrador. El asistente las escribe sin preguntar, y lo que no se ha
necesitado en un mes desaparece solo. Lo que se vuelve importante para otros lo
convierte en un documento de verdad cuando se le pide.

Al empezar una sesión, el asistente obtiene de una vez todo lo de un proyecto:
sus notas, los documentos cambiados hace poco y, si el proyecto está registrado,
su repositorio y su proyecto de tickets.

## Acceso a otros servicios: Mis secretos

Si un asistente debe usar otros servicios, como un sistema de tickets o un
registro de paquetes, necesita sus claves de acceso. Estas no deben estar en su
configuración, y mucho menos en el chat. En su lugar se guardan en "Mis
secretos": con un nombre, para qué sirve y a qué direcciones puede enviarse. El
valor se guarda cifrado y no se vuelve a mostrar.

El asistente nunca ve la clave. Solo la nombra y dice qué quiere hacer en el otro
servicio; The Knowledge inserta la clave y envía la petición, pero solo a las
direcciones permitidas. Las claves SSH funcionan igual: el asistente nombra la
máquina y la orden, The Knowledge entra con la clave y la ejecuta. Cada uso queda en el registro. Para que funcione, se
permite una vez en el token ("El agente puede usar mis secretos").

## Flujos de trabajo, tickets y repositorios

**Flujos que conoce cada asistente.** Un documento cuyo título empieza por
"Prompt:", como "Prompt: Preparar una versión", aparece en el menú de plantillas
de cada asistente conectado. Los huecos como {{version}} se preguntan al usarlo.
Así un flujo se escribe una vez y todos lo siguen.

**Tickets.** Un documento puede vincularse a los tickets a los que pertenece.
Cuando un ticket está resuelto y sus documentos no se han vuelto a tocar después,
The Knowledge recuerda dejar constancia de la decisión.

**Repositorios.** Las descripciones y los documentos de decisiones de los
repositorios de código pueden aparecer aquí automáticamente, con el nombre del
repositorio en el título. Se cambian en el repositorio, no aquí; cada cambio
allí llega solo.

## Listas de tareas: muchas tareas pequeñas de una vez

Si le das al asistente un montón de tareas pequeñas parecidas, por ejemplo "revisa
estos 30 tickets", las pone en una lista de tareas y la recorre por su cuenta en
lugar de preguntar por cada una. Cuando una tarea necesita una decisión, la aparca
con su pregunta y sigue con la siguiente. En "Tareas" ves cada lista con su
progreso, respondes a todas las preguntas reunidas de una vez y las tareas
respondidas vuelven a la lista. Al final se cierra la lista: su registro se
convierte en el informe final y se guarda con ella.

## Páginas escaneadas y fotos

En "Importar escaneos" se suben PDF escaneados o fotos de páginas de libros y hojas
de trabajo, por ejemplo un capítulo en tres archivos, junto con la fuente: para un
libro su título, edición y el número impreso de la primera página; si no, un título
que diga de dónde viene. The Knowledge lee las páginas, marca los puntos dudosos y
muestra imagen y texto lado a lado. Se corrige lo que esté mal, o lo corrige el
asistente, y se convierte en un documento que indica libro y página en cada pasaje.

## Por qué compensa el esfuerzo

Un documento suelto es una nota. Muchos documentos conectados forman un conjunto
en el que se pueden encontrar relaciones que nadie anotó por separado. Un
asistente conectado recurre entonces a todo el conjunto y sigue las conexiones
entre las cosas, no solo los resultados de una única búsqueda de texto.
