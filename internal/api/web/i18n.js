/* MuleZ UI translations. Spanish is the source language; English is fully wired. */
const MZ_LANG_KEY = "mulez-language";
const MZ_DICT = { en: {
  "Resumen": "Overview",
  "Buscar": "Search",
  "Descargas": "Downloads",
  "Archivos": "Files",
  "Compartidos": "Shared",
  "Servidores": "Servers",
  "Sistema": "System",
  "Eventos": "Events",
  "Ajustes": "Settings",
  "Red": "Network",
  "eD2k daemon": "eD2k daemon",
  "no disponible": "unavailable",
  "vdev · motor MuleZ": "vdev · MuleZ engine",
  "Estado de la conexión y actividad reciente": "Connection status and recent activity",
  "sin conexión": "offline",
  "Salir": "Log out",
  "Conexión eD2k": "eD2k connection",
  "Sin conexión": "Offline",
  "Conecta a un servidor eD2k para empezar.": "Connect to an eD2k server to get started.",
  "usuarios": "users",
  "archivos": "files",
  "Descarga": "Download",
  "Subida": "Upload",
  "Servidor": "Server",
  "Ping": "Ping",
  "Contactos": "Contacts",
  "Nodo": "Node",
  "Búsquedas": "Searches",
  "Descargas activas": "Active downloads",
  "0 completadas": "0 completed",
  "Fuentes conectadas": "Connected sources",
  "fuentes conocidas": "known sources",
  "En cola de subida": "Upload queue",
  "en cola": "queued",
  "Completados hoy": "Completed today",
  "0 B en total": "0 B total",
  "Descargas en curso": "Downloads in progress",
  "0 activas": "0 active",
  "Archivo": "File",
  "Progreso": "Progress",
  "Velocidad": "Speed",
  "Estado": "Status",
  "Sin descargas todavía.": "No downloads yet.",
  "Actividad reciente": "Recent activity",
  "últimos eventos": "latest events",
  "Ver todos": "View all",
  "Sin actividad reciente.": "No recent activity.",
  "Conecta a un servidor para empezar.": "Connect to a server to get started.",
  "Buscar en eD2k + Kad": "Search eD2k + Kad",
  "servidor + DHT": "server + DHT",
  "Texto": "Text",
  "Solo eD2k": "eD2k only",
  "Solo Kad": "Kad only",
  "Tipo": "Type",
  "Todos": "All",
  "Vídeo": "Video",
  "Documento": "Document",
  "Programa": "Program",
  "Imagen": "Image",
  "Tamaño mínimo": "Minimum size",
  "Cualquiera": "Any",
  "Fuentes mínimas": "Minimum sources",
  "Resultados": "Results",
  "0 resultados": "0 results",
  "Por página": "Per page",
  "UDP global": "Global UDP",
  "Actualizar": "Refresh",
  "Tamaño": "Size",
  "Fuentes": "Sources",
  "Hash": "Hash",
  "Busca un archivo para ver resultados.": "Search for a file to see results.",
  "Varias palabras = todas deben aparecer ·": "Multiple words = all must match ·",
  "-palabra": "-word",
  "para excluir.": "to exclude.",
  "Throughput de red": "Network throughput",
  "últimos 2 min": "last 2 min",
  "Recopilando muestras…": "Collecting samples…",
  "Todas": "All",
  "Descargando": "Downloading",
  "En cola": "Queued",
  "Completadas": "Completed",
  "Error": "Error",
  "Pausar todas": "Pause all",
  "Añadir enlace": "Add link",
  "Bajada": "Download",
  "Biblioteca de archivos": "File library",
  "Clasifica, mueve y limpia todo lo que ha descargado MuleZ.": "Sort, move and clean everything MuleZ has downloaded.",
  "ocupados": "used",
  "libres": "free",
  "de — en disco": "of — on disk",
  "Reindexar": "Reindex",
  "Carpetas": "Folders",
  "Cargando…": "Loading…",
  "Nueva carpeta": "New folder",
  "0 seleccionados": "0 selected",
  "Mover": "Move",
  "Borrar": "Delete",
  "Deseleccionar": "Deselect",
  "Nombre": "Name",
  "Modificado": "Modified",
  "Cargando archivos…": "Loading files…",
  "Refrescar": "Refresh",
  "Pausar compartición": "Pause sharing",
  "Archivos compartidos": "Shared files",
  "verificados": "verified",
  "Subido": "Uploaded",
  "esta sesión": "this session",
  "Velocidad de subida": "Upload speed",
  "ahora mismo": "right now",
  "Peers activos": "Active peers",
  "slots de subida": "upload slots",
  "Subidas en curso": "Active uploads",
  "datos en tiempo real": "real-time data",
  "No hay subidas activas.": "No active uploads.",
  "Ficheros compartidos": "Shared files",
  "Enviado": "Sent",
  "No hay archivos completos para compartir.": "No complete files to share.",
  "Servidor conectado": "Connected server",
  "Conecta a un servidor eD2k.": "Connect to an eD2k server.",
  "Desconectar": "Disconnect",
  "Usuarios": "Users",
  "Versión": "Version",
  "Sin descripción.": "No description.",
  "Sin mensaje de bienvenida.": "No welcome message.",
  "Servidores conocidos": "Known servers",
  "0 servidores": "0 servers",
  "Buscar en la red": "Search network",
  "No hay servidores conocidos.": "No known servers.",
  "Añadir servidor": "Add server",
  "Añadir": "Add",
  "Red Kad · DHT": "Kad · DHT network",
  "Kad no está disponible.": "Kad is unavailable.",
  "contactos": "contacts",
  "sin bootstrap": "not bootstrapped",
  "Forzar bootstrap": "Force bootstrap",
  "Actualizar nodes.dat": "Update nodes.dat",
  "0 verificados": "0 verified",
  "Búsquedas activas": "Active searches",
  "Consultas / respuestas": "Requests / responses",
  "Resultados Kad": "Kad results",
  "recibidos": "received",
  "Salud de la conexión": "Connection health",
  "ahora": "now",
  "Bootstrap": "Bootstrap",
  "Contactos verificados": "Verified contacts",
  "Contactos pendientes": "Pending contacts",
  "Firewall TCP": "TCP firewall",
  "Firewall UDP": "UDP firewall",
  "Publicaciones ACK": "Publish ACKs",
  "Último error": "Last error",
  "Ocupación de la tabla de rutas": "Routing table occupancy",
  "Tabla de rutas · buckets": "Routing table · buckets",
  "contactos por bucket": "contacts per bucket",
  "Los buckets cercanos concentran más contactos; los lejanos suelen estar vacíos.": "Nearby buckets hold more contacts; distant ones are usually empty.",
  "Diagnóstico de búsqueda Kad": "Kad search diagnostics",
  "Última consulta": "Last query",
  "Iniciada": "Started",
  "Consultas enviadas": "Queries sent",
  "Respuestas recibidas": "Responses received",
  "Probar búsqueda Kad": "Test Kad search",
  "Recargar nodes.dat": "Reload nodes.dat",
  "Probar fuentes": "Test sources",
  "Contactos Kad": "Kad contacts",
  "Dirección": "Address",
  "Bucket": "Bucket",
  "Visto": "Seen",
  "Kad no iniciado.": "Kad not started.",
  "Todos los tipos": "All types",
  "Conexión": "Connection",
  "Compartición": "Sharing",
  "Seguridad": "Security",
  "Protocolo": "Protocol",
  "Toda gravedad": "All severities",
  "Aviso": "Warning",
  "Rango rápido": "Quick range",
  "Hoy": "Today",
  "Últimas 24 h": "Last 24 h",
  "Últimos 7 días": "Last 7 days",
  "Todo": "All",
  "Limpiar": "Clear",
  "Cargando eventos…": "Loading events…",
  "0 eventos": "0 events",
  "Nombre de cliente": "Client name",
  "Dirección TCP (host:puerto)": "TCP address (host:port)",
  "Puerto UDP": "UDP port",
  "Dirección web/API (host:puerto)": "Web/API address (host:port)",
  "Máx. peers por archivo": "Max peers per file",
  "Reask UDP (segundos)": "UDP reask (seconds)",
  "Máx. conexiones entrantes": "Max incoming connections",
  "Máx. conexiones por IP": "Max connections per IP",
  "Servidor al iniciar": "Server on startup",
  "Carpeta de descargas": "Download folder",
  "Carpeta temporal de parciales": "Temporary partial folder",
  "Los .part en curso se guardan aquí y se mueven a descargas al completarse.": "In-progress .part files are stored here and moved to downloads when complete.",
  "Límite de descarga (KB/s)": "Download limit (KB/s)",
  "Límite de subida (KB/s)": "Upload limit (KB/s)",
  "Límites comunes para todas las redes y métodos: eD2k, Kad y BitTorrent. 0 = sin límite.": "Shared limits for all networks and methods: eD2k, Kad and BitTorrent. 0 = unlimited.",
  "Slots de subida": "Upload slots",
  "Subidas por IP": "Uploads per IP",
  "Compartir descargas completadas": "Share completed downloads",
  "Los archivos verificados se publican en la red.": "Verified files are published to the network.",
  "BitTorrent": "BitTorrent",
  "Activar BitTorrent": "Enable BitTorrent",
  "Magnet, .torrent, DHT y seeding. Requiere reinicio.": "Magnet, .torrent, DHT and seeding. Requires restart.",
  "Carpeta de torrents": "Torrent folder",
  "Puerto BitTorrent": "BitTorrent port",
  "Máx. peers por torrent": "Max peers per torrent",
  "IP blocklist opcional": "Optional IP blocklist",
  "Buscar peers sin tracker.": "Find peers without a tracker.",
  "Intercambio de peers entre clientes.": "Peer exchange between clients.",
  "Transporte UDP para peers.": "UDP transport for peers.",
  "Permitir subir datos. Apagado por defecto.": "Allow uploading data. Off by default.",
  "DLNA / TV": "DLNA / TV",
  "Activar servidor DLNA": "Enable DLNA server",
  "La tele verá las descargas como servidor multimedia. Requiere reinicio.": "Your TV will see downloads as a media server. Requires restart.",
  "Nombre visible en la TV": "Name shown on TV",
  "Puerto DLNA": "DLNA port",
  "Reexplorar": "Rescan",
  "Comparte la carpeta de descargas en la LAN sin autenticación. La TV debe estar en la misma red.": "Shares the download folder on the LAN without authentication. The TV must be on the same network.",
  "Interfaz": "Interface",
  "Tema": "Theme",
  "Oscuro": "Dark",
  "Claro": "Light",
  "Automático": "Automatic",
  "Idioma": "Language",
  "Español": "Spanish",
  "Densidad": "Density",
  "Cómoda": "Comfortable",
  "Compacta": "Compact",
  "Zona horaria": "Time zone",
  "Local": "Local",
  "Servicio": "Service",
  "Arrancar con el sistema": "Start with the system",
  "Registra el daemon como servicio de usuario.": "Registers the daemon as a user service.",
  "Notificaciones": "Notifications",
  "Avisar al completar descargas y en errores.": "Notify on completed downloads and errors.",
  "Web y API": "Web and API",
  "Activa": "Active",
  "Certificado TLS": "TLS certificate",
  "Clave TLS": "TLS key",
  "TLS obligatorio": "TLS required",
  "Certificado autofirmado automático o uno propio. La web nunca arranca sin TLS.": "Automatic self-signed certificate or your own. The web never starts without TLS.",
  "Usuarios web": "Web users",
  "Usuario": "User",
  "Contraseña": "Password",
  "Perfil": "Role",
  "Normal": "Normal",
  "Administrador": "Administrator",
  "Crear usuario": "Create user",
  "Cargando usuarios…": "Loading users…",
  "Cuenta web": "Web account",
  "Contraseña actual": "Current password",
  "Nueva contraseña": "New password",
  "Cambiar contraseña": "Change password",
  "Descartar": "Discard",
  "Guardar cambios": "Save changes",
  "Opciones de vista": "View options",
  "Mostrar actividad": "Show activity",
  "Panel de eventos en Resumen.": "Event panel on Overview.",
  "Tablas compactas": "Compact tables",
  "Más filas visibles sin scroll.": "More rows visible without scrolling.",
  "Vista de ejemplo": "Example view",
  "Lateral": "Side",
  "Superior": "Top",
  "Cerrar": "Close",
  "Aplicar": "Apply",
  "Chunks": "Chunks",
  "Actividad": "Activity",
  "Partes": "Parts",
  "Añadida": "Added",
  "Historial de velocidad": "Speed history",
  "Sin datos todavía.": "No data yet.",
  "Carpeta": "Folder",
  "Ruta final": "Final path",
  "Prioridad": "Priority",
  "Completo": "Complete",
  "Pendiente": "Pending",
  "Completos": "Complete",
  "Pendientes": "Pending",
  "Total": "Total",
  "Buscar más fuentes": "Find more sources",
  "Buscar alternativas": "Find alternatives",
  "Verificar disponibilidad": "Check availability",
  "Quitar descarga": "Remove download",
  "Borrar también el archivo": "Also delete the file",
  "Se eliminará el archivo parcial o completado del disco.": "The partial or completed file will be deleted from disk.",
  "Cancelar": "Cancel",
  "Quitar": "Remove",
  "Añadir descarga": "Add download",
  "eD2k / Kad": "eD2k / Kad",
  "Torrent": "Torrent",
  "Enlace": "Link",
  "Carpeta de destino": "Destination folder",
  "Alta": "High",
  "Baja": "Low",
  "También puedes pegar varios enlaces separados por líneas.": "You can also paste multiple links separated by lines.",
  "Magnet": "Magnet",
  "o archivo .torrent": "or .torrent file",
  "Un magnet descarga primero los metadatos. La carpeta debe estar dentro de la carpeta de torrents.": "A magnet downloads metadata first. The folder must be inside the torrent folder.",
  "Añadir peer": "Add peer",
  "Fuentes alternativas": "Alternative sources",
  "Otras copias": "Other copies",
  "Mover archivos": "Move files",
  "Guardar": "Save",
  "Evento": "Event",
  "Copiar detalle": "Copy details",
  "Verificando": "Verifying",
  "Metadatos": "Metadata",
  "Conectando": "Connecting",
  "Pausada": "Paused",
  "Pausado": "Paused",
  "Compartido": "Shared",
  "Disponible": "Available",
  "Conectado": "Connected",
  "Verificado": "Verified",
  "Queued": "Queued",
  "Pausar": "Pause",
  "Reanudar": "Resume",
  "Copiar enlace": "Copy link",
  "Verificar": "Check",
  "Verificando disponibilidad de fuentes…": "Checking source availability…",
  "Copia añadida a descargas": "Copy added to downloads",
  "Escribe al menos un valor.": "Enter at least one value.",
  "Selección de archivos actualizada": "File selection updated",
  "Enlace copiado": "Link copied",
  "Añadido a descargas": "Added to downloads",
  "Búsqueda iniciada": "Search started",
  "Búsqueda de fuentes Kad enviada": "Kad source lookup sent",
  "Indica hash y tamaño.": "Enter hash and size.",
  "Escribe una keyword para Kad.": "Enter a Kad keyword.",
  "Escribe algo que buscar.": "Enter something to search.",
  "Preferencias aplicadas": "Preferences applied",
  "Análisis completado": "Scan complete",
  "Analizando archivos…": "Scanning files…",
  "Revisión completada": "Scan complete",
  "Compartición reanudada": "Sharing resumed",
  "Compartición pausada": "Sharing paused",
  "Archivo compartido de nuevo": "File shared again",
  "Archivo pausado": "File paused",
  "Trackers actualizados": "Trackers updated",
  "Peer añadido": "Peer added",
  "Tracker añadido": "Tracker added",
  "Buscando…": "Searching…",
  "Conectado al servidor eD2k": "Connected to eD2k server",
  "Client ID asignado": "Client ID assigned",
  "Desconectado del servidor eD2k": "Disconnected from eD2k server",
  "Reconectando al servidor eD2k": "Reconnecting to eD2k server",
  "Descarga completada": "Download completed",
  "Descarga sin fuentes alcanzables": "No reachable sources",
  "Descarga sin fuentes disponibles": "No sources available",
  "Kad conectado y bootstrapped": "Kad connected and bootstrapped",
  "Login web correcto": "Web login successful",
  "Error TLS/HTTP del servidor web": "Web server TLS/HTTP error",
  "Fuentes inválidas descartadas": "Invalid sources discarded",
  "Lista de servidores actualizada": "Server list updated",
  "Descarga iniciada": "Download started",
  "Descarga pausada": "Download paused",
  "Descarga reanudada": "Download resumed",
  "Descarga eliminada": "Download removed",
  "Búsqueda Kad": "Kad search",
  "Nodo Kad": "Kad node"
} };
Object.assign(MZ_DICT.en, {
  "Acceso restringido": "Restricted access",
  "Inicia sesión": "Sign in",
  "Ver": "Show",
  "Entrar": "Sign in",
  "Cambiar tema": "Change theme",
  "Mostrar contraseña": "Show password",
  "La sesión caduca automáticamente. Si has perdido el acceso, usa": "The session expires automatically. If you lost access, use",
  "en el servidor.": "on the server.",
  "MuleZ · conexión cifrada cuando el daemon usa TLS": "MuleZ · encrypted connection when the daemon uses TLS"
});
Object.assign(MZ_DICT.en, {
  "Sin descargas en curso.": "No downloads in progress.",
  "Sin servidor eD2k": "No eD2k server",
  "Sin conexión. Conecta a un servidor eD2k para ver su mensaje.": "Offline. Connect to an eD2k server to see its message.",
  "Conectar": "Connect",
  "Compartiendo": "Sharing",
  "desactivado": "disabled",
  "activado": "enabled",
  "disco": "disk",
  "revisado": "checked"
});
const MZ_PATTERNS = [
  [/\bresultados de\b/g, "results of"],
  [/\bresultados?\b/g, "results"],
  [/\barchivos?\b/g, "files"],
  [/\bcarpetas?\b/g, "folders"],
  [/\bfuentes?\b/g, "sources"],
  [/\bservidores?\b/g, "servers"],
  [/\busuarios?\b/g, "users"],
  [/\beventos?\b/g, "events"],
  [/\bdescargas?\b/g, "downloads"],
  [/\bcontactos?\b/g, "contacts"],
  [/\bb[uú]squedas?\b/g, "searches"],
  [/\bactivas?\b/g, "active"],
  [/\bcompletadas?\b/g, "completed"],
  [/\bseleccionados?\b/g, "selected"],
  [/\bverificados?\b/g, "verified"],
  [/\bpendientes?\b/g, "pending"],
  [/\ben cola\b/gi, "queued"],
  [/\besta sesión\b/g, "this session"],
  [/\bahora mismo\b/g, "right now"],
  [/\ben total\b/g, "total"],
  [/\bpor página\b/g, "per page"],
  [/\bBajada\b/g, "Download"],
  [/\bSubida\b/g, "Upload"],
  [/\bDescargando\b/g, "Downloading"],
  [/\bConectando\b/g, "Connecting"],
  [/\bVerificando\b/g, "Verifying"],
  [/\bPausad[oa]\b/g, "Paused"],
  [/\bCompartid[oa]\b/g, "Shared"],
  [/\bDisponible\b/g, "Available"],
  [/\bConectado\b/g, "Connected"],
  [/\bCompleto\b/g, "Complete"],
  [/\bPendiente\b/g, "Pending"],
];
Object.assign(MZ_DICT.en, {
  "Conecta a un servidor eD2k para ver su mensaje.": "Connect to an eD2k server to see its message.",
  "Sin conexión.": "Offline."
});
MZ_PATTERNS.push(
  [/\bVídeo\b/g, "Video"],
  [/\bImágenes\b/g, "Images"],
  [/\bDocumentos\b/g, "Documents"],
  [/\bDocumento\b/g, "Document"],
  [/\bPrograma\b/g, "Program"],
  [/\bOtros\b/g, "Others"],
  [/\belementos?\b/g, "items"],
  [/\bocupados?\b/g, "used"],
  [/\busado\b/g, "used"],
  [/\bde (\d[\d.,]* (?:B|KB|MB|GB|TB))\b/g, "of $1"],
  [/\brevisado\b/g, "checked"],
  [/\bdisco\b/g, "disk"],
  [/\b(\d+) events recent\b/g, "$1 recent events"],
  [/\b1 items\b/g, "1 item"],
  [/\b1 files\b/g, "1 file"],
  [/\b1 folders\b/g, "1 folder"],
  [/\bsubidas?\b/g, "uploads"],
  [/\bpublicados?\b/g, "published"],
  [/\brecientes\b/g, "recent"],
  [/\bpartes?\b/g, "parts"],
  [/\bnodos?\b/g, "nodes"],
  [/\bdesactivad[oa]s?\b/g, "disabled"],
  [/\bactivad[oa]s?\b/g, "enabled"],
  [/\bUsuario\b/g, "User"],
  [/\bContactos\b/g, "Contacts"]
);

Object.assign(MZ_DICT.en, {
  "Subtítulos": "Subtitles",
  "Buscar subtítulos para tus películas y series": "Find subtitles for your movies and series",
  "Vídeo": "Video",
  "Faltan": "Missing",
  "Buscar faltantes": "Find missing",
  "No hay vídeos en la carpeta de descargas.": "No videos in the downloads folder.",
  "Buscar subtítulos automáticamente": "Find subtitles automatically",
  "Al completar una descarga intenta descargar el mejor subtítulo para los idiomas preferidos.": "When a download completes, try to download the best subtitle for the preferred languages.",
  "API key de OpenSubtitles": "OpenSubtitles API key",
  "Idiomas preferidos": "Preferred languages",
  "La API key se obtiene en opensubtitles.com. Los subtítulos se guardan junto al vídeo como": "Get the API key at opensubtitles.com. Subtitles are saved next to the video as",
  "API configurada": "API configured",
  "API no configurada": "API not configured",
  "Búsqueda automática activada": "Automatic search enabled",
  "Búsqueda manual": "Manual search",
  "Idiomas a buscar": "Languages to search",
  "Idioma": "Language",
  "Coincidencia": "Match",
  "Descargar": "Download",
  "Sin resultados para estos idiomas.": "No results for these languages.",
  "Buscando subtítulos…": "Searching subtitles…"
});
MZ_PATTERNS.push(
  [/\bsubtítulos?\b/g, "subtitles"],
  [/\bvídeos?\b/g, "videos"],
  [/\bidiomas?\b/g, "languages"],
  [/\bninguno\b/g, "none"],
  [/\bBuscando\b/g, "Searching"],
  [/\bDescargado\b/g, "Downloaded"],
  [/\bExistentes\b/g, "Existing"],
  [/\bFaltan\b/g, "Missing"]
);

Object.assign(MZ_DICT.en, {
  "Buscar archivos": "Search files",
  "Torrent (índices públicos)": "Torrent (public indexes)",
  "Buscando en índices de torrents…": "Searching torrent indexes…",
  "Buscar archivos en eD2k, Kad o índices de torrents": "Search files on eD2k, Kad or torrent indexes",
  "Torrent añadido": "Torrent added",
  "Reproducir": "Play",
  "Reproduce los vídeos descargados con subtítulos automáticos": "Play downloaded videos with automatic subtitles",
  "Los subtítulos preferidos se cargan automáticamente; si faltan y hay API key de OpenSubtitles, se descargan al abrir el vídeo.": "Preferred subtitles load automatically; missing ones are downloaded when the video opens if an OpenSubtitles API key is configured.",
  "Subtítulos automáticos al reproducir": "Automatic subtitles on play",
  "Preparando reproducción…": "Preparing playback…",
  "Preparando transcodificación…": "Preparing transcoding…",
  "Transcodificando en tiempo real…": "Transcoding in real time…",
  "No se pudo preparar el vídeo:": "Could not prepare video:",
  "No se pudo reproducir el vídeo": "Could not play the video",
  "El navegador no soporta HLS": "The browser does not support HLS",
  "El servidor no devolvió una fuente de reproducción": "The server did not return a playback source",
  "Subtítulos añadidos:": "Subtitles added:",
  "Sin subtítulos para los idiomas que faltan": "No subtitles found for the missing languages",
  "Desactivados": "Off",
  "forzados": "forced",
  "Directo": "Direct",
  "La tele verá las descargas como servidor multimedia. Los vídeos se transcodifican a H.264/AAC con los subtítulos preferidos incrustados. Requiere reinicio.": "The TV will see downloads as a media server. Videos are transcoded to H.264/AAC with the preferred subtitles burned in. Requires restart.",
  "Prioridad actualizada": "Priority updated",
  "Créditos": "Credits",
  "Secure Identification, ratios y amigos": "Secure Identification, ratios and friends",
  "Créditos eMule": "eMule credits",
  "SUI activo": "SUI active",
  "SUI sin clave": "SUI without key",
  "Filtrar peer…": "Filter peer…",
  "Subido a peers": "Uploaded to peers",
  "total acumulado": "accumulated total",
  "Bajado de peers": "Downloaded from peers",
  "SUI verificados": "SUI verified",
  "con firma verificada": "with verified signature",
  "Amigos": "Friends",
  "prioridad y slot reservado": "priority and reserved slot",
  "Huella de nuestra clave SUI": "Our SUI key fingerprint",
  "User hash": "User hash",
  "Política de créditos": "Credit policy",
  "Peers con crédito": "Peers with credit",
  "Peer": "Peer",
  "Identidad": "Identity",
  "Ratio": "Ratio",
  "Factor de cola": "Queue factor",
  "Sin créditos registrados todavía.": "No credits recorded yet.",
  "No hay peers que coincidan con el filtro.": "No peers match the filter.",
  "SUI verificado": "SUI verified",
  "Pendiente SUI": "SUI pending",
  "Sin SUI": "No SUI",
  "Amigo": "Friend",
  "Hacer amigo": "Make friend",
  "Quitar amigo": "Remove friend",
  "Amigo añadido": "Friend added",
  "Amigo eliminado": "Friend removed",
  "Solo SUI verificado": "SUI verified only",
  "Todos los peers": "All peers",
  "PowerShare activo": "PowerShare active",
  "PowerShare desactivado": "PowerShare disabled",
  "Prioriza archivos con pocas fuentes y da más crédito a compartirlos.": "Prioritizes files with few sources and gives more credit for sharing them.",
  "Créditos solo con SUI verificado": "Credits only with verified SUI",
  "Ignora créditos de peers sin identificación segura eMule.": "Ignores credits from peers without eMule secure identification."
});
MZ_PATTERNS.push(
  [/\bíndices de torrents\b/g, "torrent indexes"],
  [/\bTorrents añadidos\b/g, "Torrents added"],
  [/\btranscodificando\b/g, "transcoding"],
  [/\bforzados\b/g, "forced"],
  [/\bReproducir\b/g, "Play"]
);

let MZ_LANG = "es";
const MZ_TEXT_ORIG = new WeakMap();
const MZ_ATTR_ORIG = new WeakMap();
const MZ_ATTRS = ["placeholder", "title", "aria-label", "data-tip", "alt"];
const MZ_SKIP = "script, style, code, pre, textarea, .file-name, .shared-name, .upload-name, .event-detail, .tree-name, [data-no-i18n]";

function mzLocale() {
  return ({ en: "en-GB", es: "es-ES", fr: "fr-FR", it: "it-IT", de: "de-DE", ru: "ru-RU" })[MZ_LANG] || "es-ES";
}

function mzTranslate(text) {
  if (MZ_LANG === "es" || !text) return text;
  const dict = MZ_DICT[MZ_LANG];
  if (!dict) return text;
  const m = String(text).match(/^(\s*)([\s\S]*?)(\s*)$/);
  if (!m) return text;
  const core = m[2];
  if (!core) return text;
  if (Object.prototype.hasOwnProperty.call(dict, core)) return m[1] + dict[core] + m[3];
  let out = core;
  for (const [re, replacement] of MZ_PATTERNS) out = out.replace(re, replacement);
  return m[1] + out + m[3];
}

function mzApplyText(node) {
  const parent = node.parentElement;
  if (!parent || (parent.closest && parent.closest(MZ_SKIP))) return;
  const current = node.nodeValue;
  let rec = MZ_TEXT_ORIG.get(node);
  if (!rec || current !== rec.last) rec = { orig: current, last: current };
  const translated = mzTranslate(rec.orig);
  if (translated !== current) node.nodeValue = translated;
  rec.last = translated;
  MZ_TEXT_ORIG.set(node, rec);
}

function mzApplyAttrs(el) {
  if (el.closest && el.closest(MZ_SKIP)) return;
  for (const attr of MZ_ATTRS) {
    if (!el.hasAttribute(attr)) continue;
    const current = el.getAttribute(attr);
    let map = MZ_ATTR_ORIG.get(el);
    if (!map) { map = new Map(); MZ_ATTR_ORIG.set(el, map); }
    let rec = map.get(attr);
    if (!rec || current !== rec.last) rec = { orig: current, last: current };
    const translated = mzTranslate(rec.orig);
    if (translated !== current) el.setAttribute(attr, translated);
    rec.last = translated;
    map.set(attr, rec);
  }
}

function mzApply(root) {
  if (!root) return;
  if (MZ_LANG === "es") {
    const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
    while (walker.nextNode()) {
      const node = walker.currentNode;
      const rec = MZ_TEXT_ORIG.get(node);
      if (rec && node.nodeValue !== rec.orig) node.nodeValue = rec.orig;
    }
    root.querySelectorAll("[placeholder],[title],[aria-label],[data-tip],[alt]").forEach((el) => {
      const map = MZ_ATTR_ORIG.get(el);
      if (!map) return;
      for (const [attr, rec] of map) if (el.getAttribute(attr) !== rec.orig) el.setAttribute(attr, rec.orig);
    });
    return;
  }
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT, {
    acceptNode(node) {
      const p = node.parentElement;
      if (!p || (p.closest && p.closest(MZ_SKIP))) return NodeFilter.FILTER_REJECT;
      return NodeFilter.FILTER_ACCEPT;
    }
  });
  const texts = [];
  while (walker.nextNode()) texts.push(walker.currentNode);
  for (const node of texts) mzApplyText(node);
  root.querySelectorAll("[placeholder],[title],[aria-label],[data-tip],[alt]").forEach(mzApplyAttrs);
}

let mzObserver = null;
let mzPending = null;
function mzStartObserver() {
  if (mzObserver || !document.body) return;
  mzObserver = new MutationObserver(() => {
    if (MZ_LANG === "es" || mzPending) return;
    mzPending = setTimeout(() => { mzPending = null; mzApply(document.body); }, 40);
  });
  mzObserver.observe(document.body, {
    childList: true, subtree: true, characterData: true, attributes: true,
    attributeFilter: MZ_ATTRS
  });
}

function setMulezLanguage(lang) {
  MZ_LANG = (lang === "es" || (MZ_DICT && MZ_DICT[lang])) ? lang : "es";
  document.documentElement.lang = MZ_LANG;
  try { localStorage.setItem(MZ_LANG_KEY, MZ_LANG); } catch (_) {}
  mzApply(document.body);
}

function mzInit() {
  mzStartObserver();
  let stored = "es";
  try { stored = localStorage.getItem(MZ_LANG_KEY) || "es"; } catch (_) {}
  setMulezLanguage(stored);
}
if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", mzInit);
else mzInit();
