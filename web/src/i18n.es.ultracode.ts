// The Spanish text of ultracode: the switch of the model switcher, the one of Settings → Security
// (UltracodeSetting.tsx), its notices and the agent's progress lines about it.

const ultracode: Record<string, string> = {
  "Background agents share each task, and other agents review the result before it is done. It is slower and uses many more tokens.":
    "Agentes en segundo plano se reparten cada tarea y otros agentes revisan el resultado antes de darla por hecha. Es más lento y gasta muchos más tokens.",
  "Ultracode is on in this session": "Ultracode está encendido en esta sesión",
  "Ultracode is off: tasks run as usual.":
    "Ultracode está apagado: las tareas corren como siempre.",
  "Ultracode in new sessions": "Ultracode en las sesiones nuevas",
  "Sessions start without it. Turn it on in one from its model button or with /ultracode, or write the word ultracode in a request to use it for that task alone.":
    "Las sesiones empiezan sin él. Enciéndelo en una desde su botón de modelo o con /ultracode, o escribe la palabra ultracode en un pedido para usarlo solo en esa tarea.",
  "agents share the work and review it: on, off or one task":
    "agentes reparten y revisan el trabajo: on, off o una tarea",
  "ultracode: background agents share the work and review it, which uses more tokens":
    "ultracode: agentes en segundo plano se reparten el trabajo y lo revisan, lo que gasta más tokens",
  "ultracode needs background agents, and agent.max_parallel is 0: the task runs as usual":
    "ultracode necesita agentes en segundo plano y agent.max_parallel es 0: la tarea corre como siempre",
  "ultracode: {n} reviewers are checking the change ({a}/{b})":
    "ultracode: {n} revisores están mirando el cambio ({a}/{b})",
  "ultracode: another agent is trying to refute {n} findings":
    "ultracode: otro agente intenta refutar {n} hallazgos",
  "ultracode: the review found nothing to fix":
    "ultracode: la revisión no encontró nada que arreglar",
  "ultracode: {n} findings stand; sending the run back ({a}/{b})":
    "ultracode: {n} hallazgos siguen en pie; la tarea vuelve a trabajarlos ({a}/{b})",
};

export default ultracode;
