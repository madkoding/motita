package i18n

// The setup wizard (internal/onboard) in Spanish. Keys are the English text exactly as the wizard
// writes it, fmt verbs included; a translation keeps the same verbs in the same order, and a
// prompt keeps its "[1" (the keyboard path rewrites it as the highlight moves).

// agenticCodingES opens the description of every Claude model tuned for agentic coding.
const agenticCodingES = "programación agéntica, "

// #nosec G101 -- this is translation text; "token" and "key" are words of it, not credentials.
var esOnboard = map[string]string{
	// The banner and the steps.
	"%sWelcome! Let's connect motita to an AI model. It takes about a minute.\n": "%s¡Hola! Vamos a conectar motita a " +
		"un modelo de IA. Toma alrededor de un minuto.\n",
	"%s%s↑↓ choose · Enter accept · Esc go back · q and Enter quit%s\n": "%s%s↑↓ elegir · Enter aceptar · Esc volver · " +
		"q y Enter salir%s\n",
	"%s%sLanguage: English · → at the first question for Español.%s\n": "%s%sIdioma: español · → en la primera " +
		"pregunta para English.%s\n",
	"%s%sPress Enter to accept the value in [brackets]. Type q to quit at any time.%s\n": "%s%sPresiona Enter para " +
		"aceptar el valor entre [corchetes]. Escribe q para salir cuando quieras.%s\n",
	"%s%sLanguage: English · type es at the first question for Español.%s\n": "%s%sIdioma: español · escribe en en la " +
		"primera pregunta para English.%s\n",
	"Provider": "Proveedor",
	"Connect":  "Conexión",
	"Model":    "Modelo",
	"Check":    "Verificación",
	"Save":     "Guardar",

	// [1/5] the provider.
	"Which AI provider do you want to use?": "¿Qué proveedor de IA quieres usar?",
	"Pick the one you already have an account with. You can change it later.": "Elige uno en el que ya tengas cuenta. " +
		"Puedes cambiarlo después.",
	"Provider [1]:":                                  "Proveedor [1]:",
	"Choose a number from 1 to %d.":                  "Elige un número del 1 al %d.",
	"↑ %d above · ↓ %d below":                        "↑ %d arriba · ↓ %d abajo",
	"There is no option %d.":                         "No existe la opción %d.",
	"I do not know %q. Use a number, or one of: %s.": "No conozco %q. Usa un número, o uno de: %s.",
	"API key from platform.openai.com":               "clave de API de platform.openai.com",
	"sign in with ChatGPT, or an API key":            "inicia sesión con ChatGPT, o una clave de API",
	"sign in with GitHub (Copilot plan)":             "inicia sesión con GitHub (plan de Copilot)",
	"free on this computer's GPU (4 GB or more)":     "gratis en la GPU de este equipo (4 GB o más)",
	"free on your own machine or network":            "gratis en tu propio equipo o tu red",
	"Ollama's hosted models, billed per token":       "los modelos alojados de Ollama, pagados por token",
	"a DashScope (Alibaba Cloud Model Studio) key":   "una clave de DashScope (Alibaba Cloud Model Studio)",
	"API key from console.anthropic.com":             "clave de API de console.anthropic.com",
	"your Claude plan, via the Claude Code CLI":      "tu plan de Claude, con el CLI de Claude Code",
	"sign in with Google, or an AI Studio key":       "inicia sesión con Google, o una clave de AI Studio",

	// [2/5] connecting.
	"Connect to %s": "Conexión con %s",
	"No key is needed: motita uses your own %s login.": "No necesitas clave: motita usa tu propia sesión de %s.",
	"If you have not logged in yet, run this after the setup:": "Si todavía no iniciaste sesión, ejecuta esto después " +
		"de la configuración:",
	"No key is needed for an Ollama server of your own.": "Un servidor de Ollama propio no necesita clave.",
	"%sWhere does Ollama run?":                           "%s¿Dónde corre Ollama?",
	"On this computer or my network":                     "En este equipo o en mi red",
	"Ollama Cloud":                                       "Ollama Cloud",
	"Another address":                                    "Otra dirección",
	"http://localhost:11434 · free, no key":              "http://localhost:11434 · gratis, sin clave",
	"https://ollama.com · needs a key":                   "https://ollama.com · necesita una clave",
	"a URL ending in /v1":                                "una URL que termina en /v1",
	"Ollama [1]:":                                        "Ollama [1]:",
	"Ollama base URL (ending in /v1):":                   "URL base de Ollama (termina en /v1):",
	"A URL must start with http:// or https://.":         "Una URL debe empezar con http:// o https://.",
	"Choose 1, 2 or 3.":                                  "Elige 1, 2 o 3.",
	"%sPress Enter to use %s itself, or paste the address of any compatible service:": "%sPresiona Enter para usar %s, " +
		"o pega la dirección de cualquier servicio compatible:",
	"API base URL [%s]:":                   "URL base de la API [%s]:",
	"%sHow do you want to sign in?":        "%s¿Cómo quieres iniciar sesión?",
	"Keep your current sign-in":            "Mantener tu sesión actual",
	"already signed in on this computer":   "ya iniciaste sesión en este equipo",
	"newest generation, balanced":          "la generación más nueva, equilibrado",
	"newest generation, cheapest":          "la generación más nueva, el más barato",
	"newest generation, strongest":         "la generación más nueva, el más potente",
	"small, runs on a laptop":              "pequeño, funciona en un portátil",
	"previous strongest":                   "el más potente de la generación anterior",
	"demanding reasoning, the priciest":    "razonamiento exigente, el más caro",
	"newest cheap model":                   "el modelo barato más nuevo",
	"deep reasoning, long tasks":           "razonamiento profundo, tareas largas",
	"best open model for coding":           "el mejor modelo abierto para programar",
	"multimodal, quick":                    "multimodal, rápido",
	"newest Kimi, the priciest here":       "el Kimi más nuevo, el más caro de aquí",
	"agentic coding":                       "programación con agentes",
	"multimodal, 1M context":               "multimodal, contexto de 1M",
	"Keep the key you just gave":           "Mantener la clave que acabas de dar",
	"Keep the saved API key":               "Mantener la clave de API guardada",
	"Sign in with your account":            "Iniciar sesión con tu cuenta",
	"opens a link in your browser":         "abre un enlace en tu navegador",
	"Paste an API key":                     "Pegar una clave de API",
	"from %s":                              "de %s",
	"Sign-in [1]:":                         "Inicio de sesión [1]:",
	"The sign-in did not finish: %v":       "El inicio de sesión no terminó: %v",
	"Try again, or choose another option.": "Inténtalo de nuevo, o elige otra opción.",
	"%sYour API key. Get one at:":          "%sTu clave de API. Consigue una en:",
	"It is saved apart from the settings, in a private file (%s).": "Se guarda aparte de la configuración, en un " +
		"archivo privado (%s).",
	"Paste the key, or press Enter to add it later:": "Pega la clave, o " +
		"presiona Enter para agregarla después:",
	"permissions 0600, keep it out of the repository": "permisos 0600, mantenlo " +
		"fuera del repositorio",
	"keep it private: on Windows the file permissions come from the ACLs, not from this tool": "mantenlo privado: en " +
		"Windows los permisos del archivo los deciden las ACL, no esta herramienta",

	// The sign-in flows.
	"Connect to GitHub Copilot": "Conexión con " +
		"GitHub Copilot",
	"You'll open a link in your browser and enter a code.": "Vas a abrir un enlace en tu navegador e ingresar un " +
		"código.",
	"An active Copilot subscription is required.": "Se necesita una " +
		"suscripción activa de Copilot.",
	"Connected to GitHub Copilot!": "¡Conectado a " +
		"GitHub Copilot!",
	"Sign in with ChatGPT (Codex)": "Inicio de sesión " +
		"con ChatGPT (Codex)",
	"A ChatGPT plan that includes Codex (Plus, Pro, Business, Edu, Enterprise) is required.": "Se necesita un plan de " +
		"ChatGPT que incluya Codex (Plus, Pro, Business, Edu, Enterprise).",
	"Open this URL in your browser:": "Abre esta URL " +
		"en tu navegador:",
	"Signed in with ChatGPT!": "¡Sesión iniciada " +
		"con ChatGPT!",
	"Connect to Qwen (qwen.ai account)": "Conexión con Qwen " +
		"(cuenta de qwen.ai)",
	"You'll open a link in your browser and approve this device.": "Vas a abrir un enlace en tu navegador y aprobar " +
		"este dispositivo.",
	"Connected to Qwen!": "¡Conectado " +
		"a Qwen!",
	"Connect to Google Gemini": "Conexión con " +
		"Google Gemini",
	"Google Cloud project that pays for the calls (Enter = the one gcloud set):": "Proyecto de Google Cloud que paga " +
		"las llamadas (Enter = el que configuró gcloud):",
	"Gemini needs an OAuth client of your own. Either:": "Gemini necesita un " +
		"cliente OAuth propio. Puedes:",
	"  a) run: gcloud auth application-default login --client-id-file=client_secret.json \\": "  a) ejecutar: gcloud " +
		"auth application-default login --client-id-file=client_secret.json \\",
	"  b) or export MOTITA_GEMINI_CLIENT_ID and MOTITA_GEMINI_CLIENT_SECRET (a Desktop OAuth client)": "  b) o " +
		"exportar MOTITA_GEMINI_CLIENT_ID y MOTITA_GEMINI_CLIENT_SECRET (un cliente OAuth de escritorio)",
	"and run the wizard again. Or paste an API key from https://aistudio.google.com/apikey instead.": "y volver a " +
		"ejecutar la configuración. O pega una clave de API de https://aistudio.google.com/apikey.",
	"Connected to Google Gemini with your gcloud login!": "¡Conectado a Google Gemini " +
		"con tu sesión de gcloud!",
	"Connected to Google Gemini!": "¡Conectado a " +
		"Google Gemini!",
	"After approving, the browser lands on a page that does not load: copy its URL and paste it here.": "Después de " +
		"aprobar, el navegador llega a una página que no carga: copia su URL y pégala aquí.",
	"Waiting for the browser... If it runs on another machine, paste here the URL it ends on.": "Esperando al " +
		"navegador... Si corre en otro equipo, pega aquí la URL en la que termina.",
	"Signed in in the browser. Press Enter to continue.": "Sesión iniciada en el navegador. Presiona Enter para " +
		"continuar.",
	"%s  %s1. Open this URL:%s   %s%s%s\n": "%s  %s1. Abre esta " +
		"URL:%s     %s%s%s\n",
	"%s  %s2. Enter this code:%s %s%s%s\n": "%s  %s2. " +
		"Ingresa este código:%s %s%s%s\n",
	"%s%sWaiting for you to authorise...%s\n": "%s%sEsperando " +
		"que autorices...%s\n",
	"The login is stored in %s and renewed automatically.": "La sesión se guarda en " +
		"%s y se renueva sola.",

	// [3/5] the model.
	"Which model should motita use?": "¿Qué modelo " +
		"debe usar motita?",
	"Could not read the models available at %s: %s": "No se pudieron leer los " +
		"modelos disponibles en %s: %s",
	"Showing the built-in list instead; any model id can be typed by hand.": "Se muestra la lista incluida; puedes " +
		"escribir a mano el id de cualquier modelo.",
	"The catalogue at %s is empty; showing the built-in list.": "El catálogo en %s está vacío; se muestra la lista " +
		"incluida.",
	"These are the models available at %s.": "Estos son los " +
		"modelos disponibles en %s.",
	"no models were offered; type the model id you want": "no se ofreció ningún modelo; escribe el id del modelo que " +
		"quieras",
	"nothing is answering there yet (for Ollama on this computer, start it with `ollama serve`)": "todavía nada " +
		"responde ahí (para Ollama en este equipo, inícialo con `ollama serve`)",
	"Model [1, or type any model id]:": "Modelo [1, o escribe " +
		"el id de cualquier modelo]:",
	"Model id:": "Id del modelo:",
	"You must type a model id.": "Tienes que escribir el " +
		"id de un modelo.",
	"recommended": "recomendado",
	"cheap and fast, the right default": "barato y rápido, la " +
		"opción por defecto adecuada",
	"strongest reasoning, more expensive": "el mejor " +
		"razonamiento, más caro",
	"no reasoning step, honours temperature": "sin paso de " +
		"razonamiento, respeta la temperatura",
	"previous generation, cheapest": "generación anterior, " +
		"el más barato",
	"agentic coding, strongest": agenticCodingES +
		"el más potente",
	"agentic coding, previous gen": agenticCodingES +
		"generación anterior",
	"agentic coding, first gen": agenticCodingES +
		"primera generación",
	"included in every plan": "incluido en " +
		"todos los planes",
	"premium requests": "solicitudes premium",
	"open weights, strong general model": "pesos abiertos, " +
		"buen modelo general",
	"large open model":     "modelo abierto grande",
	"fast and inexpensive": "rápido y económico",
	"strong reasoning":     "buen razonamiento",
	"long context":         "contexto largo",
	"small and quick":      "pequeño y rápido",
	"lightweight":          "liviano",
	"lightest, good on an i386 box": "el más liviano, bueno " +
		"en un equipo i386",
	"the right default": "la opción " +
		"por defecto adecuada",
	"strongest, more expensive": "el más " +
		"potente, más caro",
	"cheap and fast": "barato y rápido",
	"cheapest":       "el más barato",
	"agentic coding, the right default": "programación agéntica, la " +
		"opción por defecto adecuada",
	"faster and cheaper": "más rápido " +
		"y más barato",
	"general reasoning (DashScope key)": "razonamiento general " +
		"(clave de DashScope)",

	// [4/5] the check.
	"How should motita check that a task is really done?": "¿Cómo debe verificar motita que una tarea está realmente " +
		"terminada?",
	"motita never takes the model's word for it: only this check can declare a task done.": "motita nunca le cree al " +
		"modelo sin más: solo esta verificación puede dar una tarea por terminada.",
	"Detect it from the project":                   "Detectarla del proyecto",
	"A command I choose":                           "Un comando que yo elija",
	"No check for now":                             "Sin verificación por ahora",
	"recommended: make test, go test, npm test...": "recomendado: make test, go test, npm test...",
	"for example: make test":                       "por ejemplo: make test",
	"just trying it out: tasks are unverified":     "solo para probar: las tareas quedan sin verificar",
	"Check [1]:":                                   "Verificación [1]:",
	"Command to run as the check [make test]:":     "Comando que se ejecuta como verificación [make test]:",

	// [5/5] the review and the summary.
	"Review and save": "Revisar y guardar",
	"Endpoint":        "Endpoint",
	"Sign-in":         "Sesión",
	"File":            "Archivo",
	"(replaces the current one; a copy is kept as .bak)": "(reemplaza al actual; se guarda una copia como .bak)",
	"Save this setup? [Y/n]:":                            "¿Guardar esta configuración? [S/n]:",
	"Save this setup":                                    "Guardar esta configuración",
	"Change the provider":                                "Cambiar el proveedor",
	"asks for the sign-in and the model again":           "vuelve a pedir el acceso y el modelo",
	"Change how to sign in":                              "Cambiar cómo se inicia sesión",
	"Change the model":                                   "Cambiar el modelo",
	"Change the check":                                   "Cambiar la verificación",
	"Leave without saving":                               "Salir sin guardar",
	"nothing is written":                                 "no se escribe nada",
	"Review [1]:":                                        "Revisión [1]:",
	"Answer y to save, or n to change something.":        "Responde s para guardar, o n para cambiar algo.",
	"your own login (%s)":                                "tu propia sesión (%s)",
	"your account (stored login, renewed automatically)": "tu cuenta (sesión guardada, se renueva sola)",
	"none needed":                                        "no hace falta",
	"API key %s (the one already saved)":                 "clave de API %s (la que ya estaba guardada)",
	"API key %s":                                         "clave de API %s",
	"no key yet: add it later":                           "todavía sin clave: agrégala después",
	"detected from each project":                         "detectada de cada proyecto",
	"none yet: tasks are reported as unverified":         "ninguna todavía: las tareas se reportan como no verificadas",
	"No problem: let's go through it again. Nothing has been written.": "No hay problema: repasemos de nuevo. No se ha " +
		"escrito nada.",
	"The key of the previous setup could not be removed from %s: %v": "No se pudo quitar la clave de la configuración " +
		"anterior de %s: %v",
	"%sAll set!%s motita is connected to %s.": "%s¡Listo!%s motita está conectado a %s.",
	"Settings":                       "Configuración",
	"API key":                        "Clave de API",
	"(read automatically, %s)":       "(se lee automáticamente, %s)",
	"%s%sBefore your first task%s\n": "%s%sAntes de tu primera tarea%s\n",
	"Install it (%s), then log in:":  "Instálalo (%s) y luego inicia sesión:",
	"Nothing: the login is stored and renewed automatically.": "Nada: la sesión está " +
		"guardada y se renueva sola.",
	"Make sure the Ollama server is running and the model is downloaded:": "Asegúrate de que el servidor de Ollama " +
		"esté corriendo y el modelo descargado:",
	"Nothing: the key is saved and motita reads it on its own.": "Nada: la clave está guardada y motita la lee por su " +
		"cuenta.",
	"No API key yet. Add it by running the setup again (/config inside motita),": "Todavía no hay clave de API. " +
		"Agrégala volviendo a ejecutar la configuración (/config dentro de motita),",
	"  or export it in your shell:": "  o expórtala en tu shell:",
	"%s%sStart working%s\n":         "%s%sEmpieza a trabajar%s\n",
	"Open a terminal in your project and run:": "Abre una terminal en " +
		"tu proyecto y ejecuta:",
	"What next?":                      "¿Y ahora?",
	"Continue in the TUI":             "Continuar en el TUI",
	"Start the gateway (WebUI)":       "Levantar el gateway (WebUI)",
	"Exit":                            "Salir",
	"open the terminal interface now": "abrir la interfaz de terminal ahora",
	"serve the browser interface from this machine": "servir la interfaz web desde esta máquina",
	"come back any time with: motita":               "vuelve cuando quieras con: motita",
	"Next [1]:":                                     "Siguiente [1]:",
	"Change any of this later with /config inside motita, or with: motita config": "Cambia cualquiera de estas " +
		"opciones después con /config dentro de motita, o con: motita config",
}

// init registers the setup wizard in Spanish.
func init() { Register(ES, esOnboard) }
