package i18n

// The terminal interface in Spanish. Keys are the English text exactly as internal/tui writes it;
// a format keeps its verbs, in the same order, in the translation (TestTheTUICatalogKeepsTheVerbs).
//
// Terms, kept the same everywhere: task = tarea, plan mode = modo plan, session = sesión,
// conversation = conversación, check = verificación, setup = configuración, gateway = gateway.
//
// #nosec G101 -- this is translation text; "token" here is a model token, not a credential.
var esTUI = map[string]string{
	// The agents panel and footer.
	"No agents yet: a task lists here the agents it starts, with their time and tokens.": "Todavía no hay agentes: una " +
		"tarea muestra aquí los agentes que inicia, con su tiempo y sus tokens.",
	"%s %d running %s %s tok":  "%s %d en curso %s %s tok",
	"Agents":                   "Agentes",
	"Ctrl+G or /agents closes": "Ctrl+G o /agents lo cierra",
	"none yet":                 "ninguno todavía",
	// How an agent ended, and how serious a finding is.
	"passed":    "terminó bien",
	"failed":    "falló",
	"cancelled": "cancelado",
	"running":   "en curso",
	"high":      "alta",
	"medium":    "media",
	"low":       "baja",
	// What the reviews of an ultracode run found.
	"Review %d":                                "Revisión %d",
	"1 finding":                                "1 hallazgo",
	"%d findings":                              "%d hallazgos",
	"the reviewers are reading":                "los revisores están leyendo",
	"NOT reviewed: no reviewer finished":       "SIN revisar: ningún revisor terminó",
	"nothing found":                            "no se encontró nada",
	"nothing found by the ones that finished":  "los que terminaron no encontraron nada",
	"did not finish: %s":                       "no terminó: %s",
	"the change was edited after it":           "el cambio se editó después",
	"correctness":                              "corrección",
	"completeness":                             "completitud",
	"safety":                                   "seguridad",
	"being checked":                            "en comprobación",
	"refuted":                                  "refutado",
	"not passed on":                            "no se envió",
	"sent back to be fixed":                    "devuelto para corregir",
	"fixed":                                    "corregido",
	"found again":                              "encontrado otra vez",
	"not checked again":                        "sin volver a comprobar",
	"left open":                                "quedó abierto",
	"/agents review reads them in full":        "/agents review los muestra completos",
	"/agents %s reads it all":                  "/agents %s lo muestra completo",
	"found by: %s":                             "encontrado por: %s",
	"no second agent confirmed it":             "ningún segundo agente lo confirmó",
	"why: %s":                                  "por qué: %s",
	"It has not said what it did yet.":         "Todavía no ha dicho qué hizo.",
	"No agent is called %s here. They are: %s": "Aquí no hay un agente llamado %s. Son: %s",
	"No review yet: with ultracode on, other agents review a change before it is done.": "Todavía no hay revisión: con " +
		"ultracode encendido, otros agentes revisan un cambio antes de darlo por hecho.",
	"main": "principal",

	// The questions window.
	"question %d of %d":          "pregunta %d de %d",
	"(if you do not answer: %s)": "(si no respondes: %s)",
	"← → switch question":        "← → cambiar de pregunta",
	"Enter confirms all":         "Enter confirma todo",
	"%d left":                    "faltan %d",
	"Enter confirms":             "Enter confirma",
	"… and %d more":              "… y %d más",
	"answer:":                    "respuesta:",

	// The suggestions window: what the agent found and offers to do.
	"suggestion %d of %d":              "sugerencia %d de %d",
	"Apply this one":                   "Aplicar esta",
	"Apply this one and the following": "Aplicar esta y las siguientes",
	"Apply none":                       "No aplicar ninguna",
	"About your other suggestions:":    "Sobre tus otras sugerencias:",
	"Applying suggestions":             "Aplicando sugerencias",
	"No suggestions applied:":          "No se aplicó ninguna sugerencia:",
	"Apply these suggestions you made, and nothing else:": "Aplica estas sugerencias que hiciste, y nada " +
		"más:",

	// Artifacts.
	"files the agent saved: list, show one, or save it here": "archivos que guardó el agente: lista, muestra uno o " +
		"guárdalo aquí",
	"this interface is not attached to a gateway that keeps artifacts": "esta interfaz no está conectada a un gateway " +
		"que guarde artefactos",
	"usage: /artifacts [name | save name]": "uso: /artifacts [nombre " +
		"| save nombre]",
	"the gateway could not be asked for the artifacts: %w": "no se pudo pedir " +
		"los artefactos al gateway: %w",
	"Nothing saved in this session yet. Ask for a report, a page or a diagram and it will show up here.": "Aún no hay " +
		"nada guardado en esta sesión. Pide un informe, una página o un diagrama y aparecerá aquí.",
	"%s is not text: /artifacts save %s writes it to the current directory": "%s no es texto: /artifacts save %s lo " +
		"escribe en el directorio actual",
	"… and %d more lines: /artifacts save %s writes the whole file": "… y %d líneas más: /artifacts save %s escribe el " +
		"archivo completo",
	"an artifact is saved under its plain name, without a path": "un artefacto se guarda con " +
		"su nombre simple, sin ruta",
	"%s already exists here: move it or rename it first": "%s ya existe aquí: " +
		"muévelo o renómbralo primero",
	"saved %s (%d bytes)": "guardado %s (%d bytes)",

	// Commands.
	"model set to %s for this session":                    "modelo cambiado a %s para esta sesión",
	"usage: /attach <session id> — /sessions lists them.": "uso: /attach <id de sesión> — /sessions las lista.",
	"Started a new conversation: the next message begins fresh.": "Empezaste una conversación nueva: el próximo " +
		"mensaje parte de cero.",
	"… and %d more, keep typing": "… y %d más, sigue escribiendo",
	"Task mode: make changes and prove them with your check": "Modo tarea: hace cambios y los comprueba con tu " +
		"verificación",
	"Plan mode: ask about the project, nothing is changed": "Modo plan: pregunta sobre el " +
		"proyecto, no se cambia nada",
	"list the provider's models, or switch to one": "lista los modelos del proveedor, o cambia a uno",
	"run the setup again: provider, key, model, check": "vuelve a ejecutar la configuración: proveedor, clave, modelo, " +
		"verificación",
	"how hard the model thinks: off, low, medium, high": "cuánto piensa el modelo: off, low, medium, high",
	"the interface's language: en, es or auto":          "el idioma de la interfaz: en, es o auto",
	"filter the conversation":                           "filtra la conversación",
	"Goal: decides alone, never asks":                   "Objetivo: decide solo, nunca pregunta",
	"goal":                                              "objetivo",
	"write an AGENTS.md for this project, which later sessions load": "escribe un AGENTS.md para este proyecto, " +
		"que cargan las sesiones siguientes",
	"usage: /goal [--all] <what you want>":             "uso: /goal [--all] <lo que quieres>",
	"context used, and what was carried over":          "contexto usado, y lo que se conservó",
	"list the conversations the gateway holds":         "lista las conversaciones que tiene el gateway",
	"switch to another conversation":                   "cambia a otra conversación",
	"the run's agents, or one or their review in full": "los agentes de la ejecución, o uno o su revisión completos",
	"[id | review]":                     "[id | review]",
	"start a fresh conversation":        "empieza una conversación nueva",
	"install the newest motita release": "instala la versión más reciente de motita",
	"every command and key":             "todos los comandos y teclas",
	"leave motita":                      "sale de motita",
	"[id]":                              "[id]",
	"[en|es|auto]":                      "[en|es|auto]",
	"text":                              "texto",
	"session id":                        "id de sesión",
	"[session id]":                      "[id de sesión]",
	"note":                              "nota",
	"what was wrong":                    "qué estuvo mal",

	// The confirmation window.
	"The agent wants to run:": "El agente quiere ejecutar:",
	"y = yes, run it · a = allow every command in this session · Enter or n = no": "s o y = sí, ejecútalo · " +
		"a = permitir todos los comandos en esta sesión · Enter o n = no",
	"PgDn = read the rest (y needs the whole command) · Enter or n = no": "AvPág = leer el resto " +
		"(s o y exige ver el comando entero) · Enter o n = no",
	"… %d rows above, %d below · PgUp/PgDn scroll": "… %d filas arriba, %d abajo · RePág/AvPág desplaza",
	"read the rest":             "leer el resto",
	"[approved by the user] %s": "[aprobado por el usuario] %s",
	"[approved by the user, every command allowed for the rest of this session] %s": "[aprobado por el usuario, " +
		"todos los comandos permitidos por el resto de esta sesión] %s",
	"[allowed earlier in this folder, ran without asking] %s": "[permitido antes en esta carpeta, " +
		"ejecutado sin preguntar] %s",
	"[approved earlier in this session, ran without asking] %s": "[aprobado antes en esta sesión, " +
		"ejecutado sin preguntar] %s",
	"[rejected by the user] %s": "[rechazado por el usuario] %s",

	// Errors and their hints.
	"error: %v": "error: %v",
	"hint: there is no API key for %s. Type /config to add one.": "pista: no hay clave de API para %s. Escribe /config " +
		"para agregar una.",
	"hint: motita could not reach your Ollama server. Start it with `ollama serve`, then try /models to check the " +
		"connection.": "pista: motita no pudo conectarse a tu servidor de Ollama. Inícialo con `ollama serve` y luego " +
		"prueba /models para revisar la conexión.",
	"hint: motita could not reach the provider's server. Check your connection, try /models to test the endpoint, or " +
		"/config to change it.": "pista: motita no pudo conectarse al servidor del proveedor. Revisa tu conexión, prueba " +
		"/models para probar el endpoint, o /config para cambiarlo.",
	"hint: the previous task is still stopping. Wait a moment and send it again.": "pista: la tarea anterior todavía " +
		"se está deteniendo. Espera un momento y vuelve a enviarla.",
	"hint: the provider refused the key or the login. Type /config to enter a new one.": "pista: el proveedor rechazó " +
		"la clave o el inicio de sesión. Escribe /config para ingresar otra.",
	"hint: the provider is limiting requests or the account is out of credit. Wait a moment, or switch model with " +
		"/models.": "pista: el proveedor está limitando las solicitudes o la cuenta se quedó sin crédito. Espera un " +
		"momento, o cambia de modelo con /models.",
	"hint: the model may not exist on this provider. /models lists the ones you can use.": "pista: puede que el modelo " +
		"no exista en este proveedor. /models lista los que puedes usar.",

	// /git and the git hosts.
	"connect GitHub, GitLab or a git server of your own": "conecta GitHub, GitLab o un servidor git propio",
	"[connect]": "[connect]",
	"Git has no login or SSH key on this computer. /git connects GitHub, GitLab or Bitbucket so motita can clone, " +
		"push and open pull requests for you.": "Git no tiene ninguna sesión ni llave SSH en este equipo. /git conecta " +
		"GitHub, GitLab o Bitbucket para que motita pueda clonar, subir cambios y abrir pull requests por ti.",
	"hint: git could not sign in to the host with the logins and keys of this computer. Sign in with git in your " +
		"terminal, or type /git connect to connect GitHub, GitLab, Bitbucket or your own server.": "pista: git no pudo iniciar sesión en " +
		"el host con las sesiones y llaves de este equipo. Inicia sesión con git en tu terminal, o escribe /git connect " +
		"para conectar GitHub, GitLab, Bitbucket o tu propio servidor.",
	"hint: this computer has never connected to that server, so ssh does not trust it yet. Run ssh to it once in your " +
		"terminal, check the key it shows and accept it.": "pista: este equipo nunca se ha conectado a ese servidor, así " +
		"que ssh aún no confía en él. Conéctate una vez con ssh desde tu terminal, revisa la llave que muestra y acéptala.",
	"hint: this computer does not trust the server's certificate. Tell git which authority signed it, with " +
		"http.sslCAInfo in your git configuration.": "pista: este equipo no confía en el certificado del servidor. Dile a " +
		"git qué autoridad lo firmó, con http.sslCAInfo en tu configuración de git.",
	"using this computer's git login": "usa la sesión de git de este equipo",
	"using this computer's git login: Enter signs in with another": "usa la sesión de git de este equipo: Enter inicia " +
		"sesión con otra",
	"motita uses this computer's git: its settings, logins and SSH keys.": "motita usa el git de este equipo: su " +
		"configuración, sus sesiones y sus llaves SSH.",
	"Connect a host only if git cannot sign in to it, or for another account.": "Conecta un host solo si git no puede " +
		"entrar en él, o para usar otra cuenta.",
	"usage: /git [status | connect [host] [token] | disconnect <host> | repos [query]]": "uso: /git [status | connect " +
		"[host] [token] | disconnect <host> | repos [consulta]]",
	"not connected":   "sin conectar",
	"connected as %s": "conectado como %s",
	"/git connect <host> signs in; your own server: /git connect git.example.com": "/git connect <host> inicia " +
		"sesión; con tu propio servidor: /git connect git.example.com",
	"unknown git host %q: use github, gitlab, bitbucket or the address of a server (git.example.com)": "host de git " +
		"desconocido %q: usa github, gitlab, bitbucket o la dirección de un servidor (git.example.com)",
	"this server cannot list its repositories: clone one by its address": "este servidor no puede listar sus " +
		"repositorios: clona uno por su dirección",
	"Your user name on %s:": "Tu nombre de usuario en %s:",
	"Your password or access token (it is not shown); Esc cancels:": "Tu contraseña o token de acceso (no se " +
		"muestra); Esc cancela:",
	"usage: /git disconnect <host>":                   "uso: /git disconnect <host>",
	"%s is not connected.":                            "%s no está conectado.",
	"could not disconnect %s: %v":                     "no se pudo desconectar %s: %v",
	"%s disconnected.":                                "%s desconectado.",
	"could not list the repositories: %v":             "no se pudieron listar los repositorios: %v",
	"no repositories found":                           "no se encontraron repositorios",
	"private":                                         "privado",
	"… more: narrow the list with /git repos <query>": "… hay más: acota la lista con /git repos <consulta>",
	"No git host is connected and this computer's git has no login for one. Type /git connect first.": "No hay ningún " +
		"host de git conectado y el git de este equipo no tiene sesión en ninguno. Escribe primero /git connect.",
	"One-click login for %s needs %s_CLIENT_ID; connecting with a token instead.": "El inicio de sesión con un clic en " +
		"%s necesita %s_CLIENT_ID; se conecta con un token.",
	"git connect cancelled: nothing was stored.": "conexión de git cancelada: " +
		"no se guardó nada.",
	"could not connect %s: %v": "no se pudo conectar %s: %v",
	"You can connect with a token instead: /git connect %s token": "También puedes conectar con un token: /git connect " +
		"%s token",
	"%s: connected as %s.": "%s: conectado como %s.",
	"Connect to which git host?": "¿A qué host " +
		"de git quieres conectarte?",
	"Type a number, a name or the address of your own server (git.example.com); Esc cancels.": "Escribe un número, un " +
		"nombre o la dirección de tu propio servidor (git.example.com); Esc cancela.",
	"To connect %s:\n  1. Open  %s\n  2. Enter the code  %s\nWaiting for you to approve it in the browser... (Esc " +
		"cancels)": "Para conectar %s:\n  1. Abre  %s\n  2. Escribe el código  %s\nEsperando a que lo apruebes en el " +
		"navegador... (Esc cancela)",
	"To connect %s, open this address and approve:\n  %s\nWaiting for the browser... If it runs on another machine, " +
		"paste here the address it ends on. (Esc cancels)": "Para conectar %s, abre esta dirección y aprueba:\n  " +
		"%s\nEsperando al navegador... Si corre en otra máquina, pega aquí la dirección en la que termina. (Esc cancela)",
	"Create a token for motita at:\n  %s":             "Crea un token para motita en:\n  %s",
	"Your Bitbucket account name:":                    "El nombre de tu cuenta de Bitbucket:",
	"Paste the token (it is not shown); Esc cancels:": "Pega el token (no se muestra); Esc cancela:",

	// /language.
	"Spanish": "español",
	"English": "inglés",
	"language: %s (showing %s). /language en, es or auto changes it.": "idioma: %s (se muestra en %s). /language en, " +
		"es o auto lo cambia.",
	"unknown language %q: use en, es or auto.": "idioma desconocido %q: usa " +
		"en, es o auto.",
	"this interface cannot save the language: set ui.language in the configuration file.": "esta interfaz no puede " +
		"guardar el idioma: define ui.language en el archivo de configuración.",
	"the language could not be saved: %v": "no se pudo " +
		"guardar el idioma: %v",
	"language set to %s: the interface is now in %s.": "idioma cambiado a %s: la " +
		"interfaz ahora está en %s.",

	// The conversation and its frame.
	"... %d earlier lines":                "... %d líneas anteriores",
	"... %d earlier messages":             "... %d mensajes anteriores",
	"No line matches %q":                  "Ninguna línea coincide con %q",
	"Ctrl+F  search again":                "Ctrl+F  buscar de nuevo",
	"Esc     show the whole conversation": "Esc     mostrar toda la conversación",
	"%s No API key for %s yet: type /config to add one,": "%s Todavía no hay clave de API para %s: escribe /config " +
		"para agregar una,",
	"  or export %s before starting motita.": "  o exporta %s antes de iniciar motita.",
	"you":                                    "tú",
	"working":                                "trabajando",
	"unknown":                                "desconocido",
	"no API key":                             "sin clave de API",
	"reasoning":                              "razonamiento",
	"filter %s":                              "filtro %s",
	"%s %d lines up":                         "%s %d líneas arriba",
	"context %d%% (%d/%d)":                   "contexto %d%% (%d/%d)",
	", Esc stops":                            ", Esc lo detiene",
	"find":                                   "buscar",
	"%d lines":                               "%d líneas",
	"using %s":                               "usando %s",
	"using a tool":                           "usando una herramienta",
	"%d actions":                             "%d acciones",
	"1 action":                               "1 acción",
	// What the spinner says while a turn runs, and the line a turn closes with.
	"carrying out a step":                           "haciendo un paso",
	"working directly...":                           "trabajando directamente...",
	"checking the result against what was asked...": "comparando el resultado con lo pedido...",
	"ready":                "listo",
	"needs a key to start": "falta una clave para empezar",
	"√ finished":           "√ terminado",
	"x failed":             "x falló",
	"- stopped":            "- detenido",
	"waiting for the previous turn in this conversation to finish...": "esperando que termine el turno anterior de esta conversación...",
	"What it will do":                       "Lo que va a hacer",
	"What it is doing":                      "Lo que está haciendo",
	"Done when: %s":                         "Listo cuando: %s",
	"What it did":                           "Lo que hizo",
	"… 1 earlier step":                      "… 1 paso anterior",
	"… %d earlier steps":                    "… %d pasos anteriores",
	"That did not pass; trying again.":      "Eso no pasó la verificación; lo intento de nuevo.",
	"THINKING":                              "PENSAMIENTO",
	"COMMANDS":                              "COMANDOS",
	"AGENTS":                                "AGENTES",
	"%d running":                            "%d en curso",
	"exit %s":                               "código %s",
	"↑ %d above":                            "↑ %d más arriba",
	"what the model is thinking shows here": "aquí verás lo que piensa el modelo",
	"what it runs shows here":               "aquí verás lo que ejecuta y su resultado",
	"panel":                                 "panel",
	"The side panel is off.":                "El panel lateral está apagado.",
	"The side panel is on: it opens with the next message.":                  "El panel lateral está encendido: se abre con el próximo mensaje.",
	"The side panel needs a window of at least %d columns; this one has %d.": "El panel lateral necesita una ventana de al menos %d columnas; esta tiene %d.",
	"show or hide the side panel (or /sidebar)":                              "muestra u oculta el panel lateral (o /sidebar)",
	"scroll the side panel (or the wheel over it)":                           "desplaza el panel lateral (o la rueda sobre él)",
	"show or hide the side panel: thinking and commands":                     "muestra u oculta el panel lateral: pensamiento y comandos",
	"writing the answer":        "escribiendo la respuesta",
	"thinking":                  "pensando",
	"waiting for your approval": "esperando tu aprobación",
	"running %s":                "ejecutando %s",
	"assuming: %s":              "asumo: %s",
	"done in %s":                "listo en %s",
	"stopped after %s":          "detenido tras %s",
	"failed after %s":           "falló tras %s",
	"1 file change":             "1 cambio de archivo",
	"%d file changes":           "%d cambios de archivo",
	"1 command failed":          "1 comando falló",
	"%d commands failed":        "%d comandos fallaron",

	// The welcome screen.
	"Plan mode: ask anything about your project.": "Modo plan: pregunta lo " +
		"que quieras sobre tu proyecto.",
	"motita reads files and runs read-only commands to answer. Nothing is changed.": "motita lee archivos y ejecuta " +
		"comandos de solo lectura para responder. No se cambia nada.",
	"Try something like": "Prueba algo como",
	"Press Enter to ask the provider which models it offers.": "Presiona Enter para preguntarle al proveedor qué " +
		"modelos ofrece.",
	"It also checks that the endpoint and the key in your setup really work.": "También comprueba que el endpoint y la " +
		"clave de tu configuración funcionen de verdad.",
	"Press Enter to run the setup again: provider, sign-in, model and check.": "Presiona Enter para volver a ejecutar " +
		"la configuración: proveedor, inicio de sesión, modelo y verificación.",
	"Your current settings are kept as a backup, and the new ones apply right away.": "Tu configuración actual se " +
		"guarda como respaldo, y la nueva se aplica de inmediato.",
	"What should motita do? Describe the task and press Enter.": "¿Qué debería hacer motita? Describe la tarea y " +
		"presiona Enter.",
	"It makes the change, then runs your check to prove it worked before calling it done.": "Hace el cambio y luego " +
		"ejecuta tu verificación para comprobar que funcionó antes de darlo por terminado.",
	"how is the configuration loaded?": "¿cómo se " +
		"carga la configuración?",
	"what would it take to add a --json flag?": "¿qué haría falta para " +
		"agregar una opción --json?",
	"add a --verbose flag and a test for it": "agrega una opción --verbose " +
		"y un test para ella",
	"fix the failing test in the parser": "arregla el test que " +
		"falla en el parser",
	"back to Task mode, to make changes": "volver al modo " +
		"tarea, para hacer cambios",
	"switch to that model for this session": "cambiar a ese " +
		"modelo en esta sesión",
	"Plan mode: ask questions, nothing is changed": "Modo plan: haz preguntas, " +
		"no se cambia nada",
	"choose another model": "elegir otro modelo",
	"change provider, key or check": "cambiar proveedor, " +
		"clave o verificación",

	// Footer hints.
	"run it":                                 "ejecutar",
	"don't":                                  "no",
	"pick":                                   "elegir",
	"question":                               "pregunta",
	"send answers":                           "enviar respuestas",
	"close":                                  "cerrar",
	"apply":                                  "aplicar",
	"clear":                                  "limpiar",
	"choose":                                 "elegir",
	"run":                                    "ejecutar",
	"complete":                               "completar",
	"stop":                                   "detener",
	"scroll":                                 "desplazar",
	"quit":                                   "salir",
	"newest":                                 "lo más reciente",
	"show everything":                        "mostrar todo",
	"search again":                           "buscar de nuevo",
	"send":                                   "enviar",
	"commands":                               "comandos",
	"help":                                   "ayuda",
	"Plan mode":                              "Modo plan",
	"Task mode":                              "Modo tarea",
	"Auto mode":                              "Modo auto",
	"Auto":                                   "Auto",
	"picks plan or task from what you write": "elige plan o tarea según lo que escribes",
	"Tab, /plan or /task to choose it yourself": "Tab, /plan o /task para elegirlo tú",
	"Auto mode: picks plan or task from what you write": "Modo auto: elige plan o tarea según lo que " +
		"escribes",

	// Auto mode applying the suggestions whose answer is obvious.
	"Applied without asking, they are needed:":     "Se aplican sin preguntar, son necesarias:",
	"Applied without asking, as the settings say:": "Se aplican sin preguntar, como dicen los ajustes:",

	// The phase lines an agent reports, as the agents panel shows them.
	"analysing the task...":             "analizando la tarea...",
	"planning...":                       "planificando...",
	"validating with anchor...":         "validando con el ancla...",
	"synthesizing answer...":            "sintetizando la respuesta...",
	"deciding action (round %s/%s)...":  "decidiendo la acción (ronda %s/%s)...",
	"deciding the first step...":        "decidiendo el primer paso...",
	"deciding the next step...":         "decidiendo el siguiente paso...",
	"deciding the next step after: %s":  "decidiendo el siguiente paso tras: %s",
	"Writing a file":                    "Escribiendo un archivo",
	"Editing a file":                    "Editando un archivo",
	"Starting a background agent":       "Iniciando un agente en segundo plano",
	"Waiting for the background agents": "Esperando a los agentes en segundo plano",
	"Looking at the skills":             "Revisando las habilidades",
	"Searching the skills":              "Buscando en las habilidades",
	"Reading a skill":                   "Leyendo una habilidad",
	"Saving a skill":                    "Guardando una habilidad",
	"Looking at the conversation":       "Revisando la conversación",
	"Searching the memory":              "Buscando en la memoria",
	"Reading the memory":                "Leyendo la memoria",
	"Writing to the memory":             "Escribiendo en la memoria",
	"Looking up what is known":          "Buscando lo que ya se sabe",
	"Keeping what was learned":          "Guardando lo aprendido",
	"Starting a service":                "Iniciando un servicio",
	"Reading a service":                 "Leyendo un servicio",
	"Taking a picture of a service":     "Sacando una captura de un servicio",
	"Stopping a service":                "Deteniendo un servicio",
	"Using the desktop":                 "Usando el escritorio",
	"Running an action":                 "Ejecutando una acción",
	"Listing files":                     "Listando archivos",
	"Reading a file":                    "Leyendo un archivo",
	"Searching the code":                "Buscando en el código",
	"Using git":                         "Usando git",
	"Using GitHub":                      "Usando GitHub",
	"Changing files":                    "Modificando archivos",
	"Fetching a page":                   "Descargando una página",
	"Looking around":                    "Mirando el entorno",
	"Running the tests":                 "Ejecutando las pruebas",
	"Building and checking the project": "Compilando y revisando el proyecto",
	"Installing dependencies":           "Instalando dependencias",
	"Running a command":                 "Ejecutando un comando",
	"Listing a folder":                  "Listando una carpeta",
	"Reading a web page":                "Leyendo una página web",
	"starting with: %s":                 "empezando por: %s",
	"ultracode: background agents share the work and review it, which uses more tokens":      "ultracode: agentes en segundo plano se reparten el trabajo y lo revisan, lo que gasta más tokens",
	"ultracode needs background agents, and agent.max_parallel is 0: the task runs as usual": "ultracode necesita agentes en segundo plano y agent.max_parallel es 0: la tarea corre como siempre",
	"ultracode: the review found nothing to fix":                                             "ultracode: la revisión no encontró nada que arreglar",
	"ultracode: the review found nothing to fix, but %s of %s reviewers did not finish":      "ultracode: la revisión no encontró nada que arreglar, pero %s de %s revisores no terminaron",
	"ultracode: %s reviewers are checking the change (%s/%s)":                                "ultracode: %s revisores están mirando el cambio (%s/%s)",
	"ultracode: another agent is trying to refute %s findings":                               "ultracode: otro agente intenta refutar %s hallazgos",
	"ultracode: %s findings stand; sending the run back (%s/%s)":                             "ultracode: %s hallazgos siguen en pie; la tarea vuelve a trabajarlos (%s/%s)",
	"waiting for %s background agent(s)...":                                                  "esperando a %s agente(s) en segundo plano...",
	"plan ready: %s steps":                                                                   "plan listo: %s pasos",
	"plan ready: %s step":                                                                    "plan listo: %s paso",

	// The input box's title.
	"Approve":                              "Aprobar",
	"the agent is waiting for your answer": "el agente espera tu respuesta",
	"Answer":                               "Responder",
	"type an answer, or pick an option above": "escribe una respuesta, o elige una opción de arriba",
	"Search":                           "Buscar",
	"Plan":                             "Plan",
	"read-only: explores and explains": "solo lectura: explora y explica",
	"Models":                           "Modelos",
	"Enter lists them, /models <id> switches": "Enter los lista, /models <id> cambia",
	"Setup":                      "Configuración",
	"Enter runs the setup again": "Enter vuelve a ejecutar la configuración",
	"Task":                       "Tarea",
	"makes changes, then proves them with your check": "hace cambios y luego los comprueba con tu verificación",

	// Sessions.
	"this interface is not attached to a gateway that holds several sessions": "esta interfaz no está conectada a un " +
		"gateway que tenga varias sesiones",
	"attached to session %s, but its conversation could not be read: %w": "conectado a la sesión %s, pero no se pudo " +
		"leer su conversación: %w",
	"attached to session %s, which has no turns yet.": "conectado a la sesión %s, " +
		"que todavía no tiene turnos.",
	"attached to session %s.":                    "conectado a la sesión %s.",
	"a new conversation could not be opened: %s": "no se pudo abrir una conversación nueva: %s",
	"there is no session to go back to: /sessions lists them.": "no hay una sesión a la que volver: " +
		"/sessions las muestra.",
	"go back to the conversation you left last": "vuelve a la última conversación que dejaste",
	"1 other session working":                   "1 sesión más trabajando",
	"%d other sessions working":                 "%d sesiones más trabajando",
	"%d of %d sessions in use":                  "%d de %d sesiones en uso",
	"⚠ this conversation was written with %s; %s takes it over from the next turn and may answer " +
		"differently. /new keeps each model in its own session.": "⚠ esta conversación se escribió con %s; " +
		"%s la retoma desde el próximo turno y puede responder distinto. /new mantiene cada modelo en su propia sesión.",
	"⚠ the turn in progress finishes with the previous model.": "⚠ el turno en curso termina con el modelo anterior.",
	"the gateway could not be asked whether a turn is in flight: %s": "no se pudo preguntar al gateway si hay un turno " +
		"en curso: %s",
	"the turn could not be followed: %v": "no se pudo seguir el turno: %v",
	"the turn finished.":                 "el turno terminó.",
	"1 turn in the conversation.":        "1 turno en la conversación.",
	"%d turns in the conversation.":      "%d turnos en la conversación.",
	"the gateway could not be asked which sessions it holds: %w": "no se pudo preguntar al gateway qué sesiones tiene: " +
		"%w",
	"the gateway reports no sessions, which should not be possible": "el gateway no informa ninguna sesión, lo que no " +
		"debería ser posible",
	"sessions (most recent first):":                  "sesiones (las más recientes primero):",
	"PR #%d: the CI passed, you can go and merge it": "PR #%d: el CI pasó, ya puedes mergearlo",
	"PR #%d: the CI failed, fixing it (attempt %d of %d)": "PR #%d: el CI falló, " +
		"arreglándolo (intento %d de %d)",
	"PR #%d: the CI is still failing after %d attempts, it needs you": "PR #%d: el CI sigue fallando tras %d intentos, " +
		"te necesita",
	"PR #%d: the CI also fails on the base branch, not caused by this change": "PR #%d: el CI también falla en la rama " +
		"base, no lo causó este cambio",
	"PR #%d: this repository has no CI to wait for": "PR #%d: este repositorio " +
		"no tiene CI que esperar",
	"PR #%d was closed without being merged": "PR #%d se cerró sin mergearse",
	"%d pull requests moved: %s":             "%d pull requests cambiaron: %s",
	"PR #%d was merged":                      "PR #%d fue mergeado",
	"CI running":                             "CI corriendo",
	"CI failed, being fixed":                 "CI falló, se está arreglando",
	"CI passed, ready to merge":              "CI aprobado, listo para mergear",
	"CI failed, needs you":                   "CI falló, te necesita",
	"new review, being answered":             "nueva revisión, se está atendiendo",
	"conflict, being resolved":               "conflicto, se está resolviendo",
	"PR #%d: new comments or reviews, answering them (attempt %d of %d)": "PR #%d: nuevos comentarios o " +
		"revisiones, atendiéndolos (intento %d de %d)",
	"PR #%d: it conflicts with its base branch, resolving it (attempt %d of %d)": "PR #%d: tiene conflictos con " +
		"su rama base, resolviéndolos (intento %d de %d)",
	"no CI":                           "sin CI",
	"CI also red on the base branch":  "CI también en rojo en la rama base",
	"closed":                          "cerrado",
	"merged":                          "mergeado",
	"(a run is in flight)":            "(hay una ejecución en curso)",
	"(last used %s)":                  "(último uso %s)",
	"/resume <id> to go back to one.": "/resume <id> para volver a una.",
	"just now":                        "recién",
	"%dm ago":                         "hace %d min",
	"%dh ago":                         "hace %d h",
	"%dd ago":                         "hace %d d",

	// Turns, models and the setup.
	"the command %s is listed but has no implementation.": "el comando %s aparece en la lista pero no tiene " +
		"implementación.",
	"agents share the work and review it: on, off or one task":                            "agentes reparten y revisan el trabajo: on, off o una tarea",
	"on: background agents share the work and review it. Choose it to turn it off":        "encendido: agentes en segundo plano se reparten el trabajo y lo revisan. Elígelo para apagarlo",
	"background agents share the work and review it: slower, and spends many more tokens": "agentes en segundo plano se reparten el trabajo y lo revisan: más lento y gasta muchos más tokens",
	"ultracode is off: tasks run as usual.":                                               "ultracode está apagado: las tareas corren como siempre.",
	"ultracode is on for this session: background agents share each task and other agents review the result before it is done. It is slower and uses many more tokens. /ultracode off turns it off.": "ultracode está encendido en esta sesión: agentes en segundo plano se reparten cada tarea y otros agentes revisan el resultado antes de darla por hecha. Es más lento y gasta muchos más tokens. /ultracode off lo apaga.",
	"agent.max_parallel is 0, so no agent can start and tasks run as usual until it is raised.":                                                                                                      "agent.max_parallel es 0, así que ningún agente puede empezar y las tareas corren como siempre hasta que lo subas.",
	"ultracode works on tasks: in Plan mode this is answered as usual. /ultracode <text> runs it as a task.":                                                                                         "ultracode trabaja en tareas: en modo Plan esto se responde como siempre. /ultracode <texto> lo corre como tarea.",
	"reasoning set to %s": "razonamiento cambiado a %s",
	"cancelled.":          "cancelado.",
	"the task finished without reporting a result.": "la tarea terminó " +
		"sin informar un resultado.",
	"the model returned nothing to show.": "el modelo no " +
		"devolvió nada que mostrar.",
	"asking the provider for its catalogue...": "pidiéndole al " +
		"proveedor su catálogo...",
	"the catalogue could not be read: %v": "no se pudo leer el catálogo: %v",
	"the provider published no models.": "el proveedor no " +
		"publicó ningún modelo.",
	"/models <id> switches to one of them for this session.": "/models <id> cambia a uno " +
		"de ellos para esta sesión.",
	"opening the setup...": "abriendo la configuración...",
	"setup cancelled: nothing was changed.": "configuración cancelada: no " +
		"se cambió nada.",
	"the setup failed: %v": "la configuración falló: %v",
	"setup saved. Restart motita to use it.": "configuración guardada. Reinicia " +
		"motita para usarla.",
	"setup saved, but it could not be applied now (%v). Restart motita to use it.": "configuración guardada, pero no " +
		"se pudo aplicar ahora (%v). Reinicia motita para usarla.",
	"setup saved and applied: now using %s %s %s.": "configuración guardada y aplicada: ahora " +
		"se usa %s %s %s.",
	"There is no API key yet: run /config again to add one.": "Todavía no hay clave de API: vuelve a ejecutar /config " +
		"para agregar una.",

	// The help screen.
	"Keys (no Enter needed)":        "Teclas (sin Enter)",
	"Modes and setup":               "Modos y configuración",
	"Conversations":                 "Conversaciones",
	"Search and feedback":           "Búsqueda y calificaciones",
	"Help":                          "Ayuda",
	"send what you typed":           "envía lo que escribiste",
	"switch mode: Task, Plan, Auto": "cambia de modo: Tarea, Plan, Auto",
	"open the command list (↑↓ choose, → complete)":      "abre la lista de comandos (↑↓ elegir, → completar)",
	"scroll the conversation (also Ctrl+U/Ctrl+D)":       "desplaza la conversación (también Ctrl+U/Ctrl+D)",
	"move in what you typed (Ctrl+W deletes a word)":     "muévete en lo que escribiste (Ctrl+W borra una palabra)",
	"Typed alone, then Enter":                            "Escritas solas, y luego Enter",
	"one line newer / older":                             "una línea más reciente / más antigua",
	"always":                                             "siempre",
	"oldest / newest":                                    "lo más antiguo / lo más reciente",
	"search the conversation (or /find)":                 "busca en la conversación (o /find)",
	"show or hide the run's agents (or /agents)":         "muestra u oculta los agentes de la ejecución (o /agents)",
	"close / stop the running task / back to the newest": "cierra / detiene la tarea en curso / vuelve a lo más reciente",
	"stop and quit":                                      "detiene y sale",

	// The size gate.
	"The window is too small to draw Motita.":       "La ventana es demasiado pequeña para dibujar Motita.",
	"resize it to at least %d columns and %d rows,": "agrándala a por lo menos %d columnas y %d filas,",
	"or press q to quit.":                           "o presiona q para salir.",
	"now: %d x %d":                                  "ahora: %d x %d",

	// The queue while a task runs.
	"Stopped. Your queued message was not sent; it is in the input box if it was empty.": "Detenido. Tu mensaje en " +
		"cola no se envió; está en la caja de entrada si estaba vacía.",
	"Queued in the gateway: it runs when the current turn ends.": "En cola en el gateway: " +
		"se ejecuta cuando termine el turno actual.",
	"The turn had already ended: this message started a new one.": "El turno ya había terminado: " +
		"este mensaje empezó uno nuevo.",
	"The gateway did not confirm this message. It is in the input box if it was empty.": "El gateway no confirmó " +
		"este mensaje. Está en la caja de entrada si estaba vacía.",
	"Added to the turn in progress; it reads it now. Esc stops it.": "Añadido al turno en curso; " +
		"lo lee ahora. Esc lo detiene.",
	"Queued: it will be sent when the current task finishes. Esc stops the current one.": "En cola: se enviará cuando " +
		"termine la tarea actual. Esc detiene la actual.",
	"Queued, replacing the message queued before. Esc stops the current task.": "En cola, en reemplazo del mensaje que " +
		"estaba en cola. Esc detiene la tarea actual.",
	"%s has to wait: motita is still working. Press Esc to stop it first.": "%s tiene que esperar: motita sigue " +
		"trabajando. Presiona Esc para detenerlo primero.",

	// Updates.
	"motita %s is available (this is %s). Type /update to install it.": "motita %s está disponible (esta es la %s). " +
		"Escribe /update para instalarla.",
	"update: this interface is not attached to a gateway, and the gateway is what upgrades itself.": "actualización: " +
		"esta interfaz no está conectada a un gateway, y es el gateway el que se actualiza.",
	"update: could not check for a newer release: %s": "actualización: no se pudo revisar si hay una versión más " +
		"reciente: %s",
	"update: motita %s is the newest release.": "actualización: motita %s es " +
		"la versión más reciente.",
	"update: installing %s (this is %s)…": "actualización: instalando %s " +
		"(esta es la %s)…",
	"update:": "actualización:",
	"update failed: %s": "la actualización " +
		"falló: %s",
	"update: %s is installed. The gateway is restarting: " +
		"quit (/quit) and start motita again to use it.": "actualización: %s quedó instalada. El gateway se está " +
		"reiniciando: sal (/quit) y vuelve a iniciar motita para usarla.",
}

// init registers the terminal interface in Spanish.
func init() { Register(ES, esTUI) }
