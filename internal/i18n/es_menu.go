package i18n

// The lists of the terminal interface in Spanish: the menus each command opens, the first screen's
// list, and the approval and questions windows (internal/tui).
//
// #nosec G101 -- this is translation text; "token" and "key" are words of it, not credentials.
var esMenu = map[string]string{
	// Why the interface does not work in the folder it was launched from.
	"Not working in %s: %s. This conversation uses motita's own workspace instead.": "motita no trabaja en %s: %s. " +
		"Esta conversación usa el espacio de trabajo propio de motita.",
	"this folder": "esta carpeta",
	// Going back to a conversation (motita --continue, --resume).
	"/resume goes back to an earlier one.":                                       "/resume vuelve a una anterior.",
	"To go back to this conversation: motita --resume %s":                        "Para volver a esta conversación: motita --resume %s",
	"There is no earlier conversation to continue: this is a new one.":           "No hay una conversación anterior que continuar: esta es nueva.",
	"Without a gateway no conversation is kept, so there is none to go back to.": "Sin un gateway no se guarda ninguna conversación, así que no hay a cuál volver.",
	"the root of the disk cannot be a project":                                   "la raíz del disco no puede ser un proyecto",
	"the home folder itself cannot be a project: choose a folder inside it": "la carpeta personal no puede ser un " +
		"proyecto: elige una carpeta dentro de ella",
	"that is one of the system's own folders and cannot be a project": "es una carpeta del sistema y no puede ser un " +
		"proyecto",
	"the workspace itself (or a folder around it) cannot be a project": "el espacio de trabajo (o una carpeta que lo " +
		"contiene) no puede ser un proyecto",
	"that folder is where motita keeps its sessions and shared repositories": "en esa carpeta motita guarda sus " +
		"sesiones y repositorios compartidos",
	"that is motita's own folder, where its keys and conversations are": "es la carpeta propia de motita, donde están " +
		"sus claves y conversaciones",
	"that folder does not exist": "esa carpeta no existe",

	"  %d of %d": "  %d de %d",
	"nothing matches: delete what you typed to see the list": "nada coincide: borra lo que escribiste para ver la lista",
	"  ↑ %d above · ↓ %d below":                              "  ↑ %d arriba · ↓ %d abajo",
	"Choose":                                                 "Elegir",
	"type to narrow the list":                                "escribe para acotar la lista",
	"move":                                                   "mover",
	"pick":                                                   "elegir",
	"back":                                                   "volver",
	"open":                                                   "abrir",
	"letters":                                                "letras",
	"narrow the list":                                        "acotar la lista",
	"answer":                                                 "responder",
	"read it again":                                          "volver a leerlo",
	"keep the filter":                                        "dejar el filtro",

	// The first screen.
	"Or choose with ↑ ↓ and Enter:":                     "O elige con ↑ ↓ y Enter:",
	"go back to an earlier conversation":                "vuelve a una conversación anterior",
	"Auto mode: picks plan or task from what you write": "Modo auto: elige plan o tarea según lo que escribes",
	"Task mode: makes changes and proves them":          "Modo tarea: hace cambios y los comprueba",

	// Reasoning, language and model.
	"How hard should the model think?":              "¿Cuánto debe pensar el modelo?",
	"answers at once, without thinking first":       "responde de inmediato, sin pensar antes",
	"quick changes and simple questions":            "cambios rápidos y preguntas simples",
	"a balance of speed and care":                   "equilibrio entre rapidez y cuidado",
	"hard problems: slower, and spends more tokens": "problemas difíciles: más lento y gasta más tokens",
	"unknown level %q: use off, low, medium or high.": "nivel desconocido %q: usa off, low, medium " +
		"o high.",
	"[level]": "[nivel]",
	"[step]":  "[paso]",
	"[text]":  "[texto]",
	"Which language should the interface use?": "¿En qué idioma quieres la interfaz?",
	"the same as this terminal":                "el mismo de esta terminal",
	"Which model of %s?":                       "¿Qué modelo de %s?",
	"in use now":                               "en uso ahora",
	"not in the list: use it as typed":         "no está en la lista: usarlo tal como lo escribiste",
	"The list could not be read":               "No se pudo leer la lista",
	"Check the connection":                     "Revisar la conexión",
	"the provider, its address, your key and what it publishes": "el proveedor, su dirección, tu clave y lo que " +
		"publica",
	"Use another provider": "Usar otro proveedor",

	// Conversations.
	"Go to which conversation?": "¿A qué conversación quieres ir?",
	"New conversation":          "Conversación nueva",

	// Git.
	"Your git hosts":                         "Tus hosts de git",
	"not connected: Enter signs in":          "sin conectar: Enter inicia sesión",
	"A server of your own":                   "Un servidor propio",
	"type its address, like git.example.com": "escribe su dirección, como git.example.com",
	"See your repositories":                  "Ver tus repositorios",
	"Sign in again":                          "Iniciar sesión de nuevo",
	"with another account, or when the login expired": "con otra cuenta, o si la sesión " +
		"venció",
	"Disconnect":                "Desconectar",
	"motita forgets this login": "motita olvida este inicio de sesión",
	"Disconnect %s?":            "¿Desconectar %s?",
	"Yes, disconnect it":        "Sí, desconectarlo",
	"No, leave it as it is":     "No, dejarlo como está",

	// The local model.
	"See its state":               "Ver su estado",
	"Stop the download":           "Detener la descarga",
	"Install it":                  "Instalarlo",
	"downloads %s":                "descarga %s",
	"Use it in this conversation": "Usarlo en esta conversación",
	"Stop it":                     "Detenerlo",
	"frees the GPU":               "libera la GPU",
	"Start it":                    "Iniciarlo",
	"Delete it":                   "Borrarlo",
	"frees %s":                    "libera %s",
	"Delete the local model?":     "¿Borrar el modelo local?",
	"Yes, delete it":              "Sí, borrarlo",

	// Artifacts.
	"Files the agent saved":  "Archivos que guardó el agente",
	"Show it here":           "Mostrarlo aquí",
	"Save it in this folder": "Guardarlo en esta carpeta",
	"[name | save name]":     "[nombre | save nombre]",

	// Help.
	"Help: Enter runs the command":                        "Ayuda: Enter ejecuta el comando",
	"send what you typed, or take the highlighted option": "envía lo que escribiste, o toma la opción resaltada",
	"move through a list; with none open, scroll the conversation": "recorren una lista; si no hay ninguna abierta, " +
		"desplazan la conversación",
	"switch mode: Task, Plan, Auto (Shift+Tab goes back)": "cambia de modo: Tarea, Plan, Auto (Shift+Tab va al revés)",
	"open the command list":                               "abre la lista de comandos",
	"this help":                                           "esta ayuda",
	"scroll a page (also Ctrl+U/Ctrl+D)":                  "desplaza una página (también Ctrl+U/Ctrl+D)",
	"bring back a message you sent":                       "recupera un mensaje que enviaste",

	// The approval window.
	"No, don't run it":                             "No, no lo ejecutes",
	"Yes, run it this once":                        "Sí, ejecútalo esta vez",
	"Yes, and allow every command in this session": "Sí, y permitir todos los comandos en esta sesión",
	"y = yes · Enter or n = no":                    "s o y = sí · Enter o n = no",
	"every command allowed":                        "todos los comandos permitidos",
	"[every command allowed in this session, ran without asking] %s": "[todos los comandos permitidos en esta sesión, " +
		"se ejecutó sin preguntar] %s",
	"ask before commands, or allow them all":      "preguntar antes de los comandos, o permitirlos todos",
	"the gateway did not take the change: %s":     "el gateway no aceptó el cambio: %s",
	"usage: /approvals [ask | all]":               "uso: /approvals [ask | all]",
	"Commands that need your approval":            "Comandos que necesitan tu aprobación",
	"Ask me about each one":                       "Preguntarme por cada uno",
	"Allow them all":                              "Permitirlos todos",
	"every command, for the rest of this session": "cada comando, por el resto de esta sesión",
	"Every command runs without asking for the rest of this session.": "Todos los comandos se ejecutan sin preguntar " +
		"por el resto de esta sesión.",
	"motita asks before the commands that need your approval.": "motita pregunta antes de los comandos que necesitan " +
		"tu aprobación.",
	"read the whole command first: ↓": "lee antes el comando completo: ↓",

	// The questions window.
	"Answer in your own words: type it and press Enter": "Responder con tus palabras: escríbelo y presiona Enter",
	"Your answer:": "Tu respuesta:",
	"Finish: the one left without an answer is not applied": "Terminar: la que falta responder no se aplica",
	"Send: motita decides the one without an answer":        "Enviar: motita decide la que falta responder",
	"Finish: %d left without an answer are not applied":     "Terminar: %d sin responder no se aplican",
	"Finish and apply what you accepted":                    "Terminar y aplicar lo que aceptaste",
	"Send: motita decides the %d without an answer":         "Enviar: motita decide las %d sin responder",
	"Send your answers":                                     "Enviar tus respuestas",
}

func init() { Register(ES, esMenu) }
