# Changelog

All notable changes to NASBox are documented in this file.

## Unreleased

## 1.45.2 - 2026-12-23

Client 1.45.2 e server 3.46.0.

- **Un file appena eliminato non riappare più nella cartella virtuale.** Se la
  cancellazione avveniva pochi secondi dopo una modifica da un altro PC, l'arrivo
  di quella modifica nell'indice la annullava: il file ricompariva e veniva
  ricaricato sul NAS. Lo stesso succedeva se un download in background finiva
  dopo la cancellazione. Ora il file resta nascosto finché il NAS non conferma;
  se la conferma non arriva entro 2 minuti la versione più recente torna
  visibile.

## 1.45.1 - 2026-12-23

Client 1.45.1 e server 3.46.0.

- **Corretta una perdita di modifiche nella cartella virtuale** (presente dalla
  1.43.2). Se un file modificato su questo PC veniva seguito dall'elenco della
  sua cartella prima dell'aggiornamento dell'indice, il precaricamento lo
  scambiava per una copia vecchia (dimensione diversa) e lo sostituiva con la
  versione del NAS. Ora un file già presente nella cartella sincronizzata non
  viene mai riscaricato dal mount. Anche il salvataggio con file temporaneo e
  rinomina attende un eventuale download in corso, che prima poteva
  sovrascriverlo.

## 1.45.0 - 2026-12-23

Client 1.45.0 e server 3.46.0.

- **Cartella virtuale disponibile anche senza NAS.** Il mount salva l'ultimo
  indice (`virtual-index.json.gz`): se all'avvio il NAS non risponde la cartella
  si monta comunque, i file già sul PC si aprono e quelli solo online falliscono
  subito con «rete non raggiungibile» invece di attendere i timeout. Al ritorno
  della rete il mount cerca di nuovo la strada (LAN, WAN, bastione), ripete i
  controlli sul repository e riallinea l'indice. Prima il servizio usciva con
  errore e la cartella restava vuota.
- **Quota dello store chunk: i caricamenti non si bloccano più.** Sopra il 90%
  di `CHUNK_MAX_MB` la pulizia toglie dallo store i chunk dei file vivi usati
  meno di recente e scende al 75%: sono una cache, i byte restano nella
  condivisione e rientrano alla prossima richiesta. Snapshot e file richiesti
  nell'ultima ora non si toccano. Prima quei chunk non erano mai rimovibili e,
  a store pieno, ogni upload veniva rifiutato. Se serve, la pulizia parte anche
  durante un caricamento.
- **Apertura dei file solo online più rapida.** Con la chiave host fissata ogni
  download eseguiva un `ssh-keyscan` (~0,2 s): ora le letture riusano per 10
  minuti l'ultima verifica riuscita; le operazioni che modificano il NAS
  ricontrollano sempre.
- **Chiave host fissata e bastione.** Fuori casa il controllo provava a
  contattare direttamente l'indirizzo LAN del NAS e falliva. Attraverso il
  bastione la verifica resta a `ssh` (`StrictHostKeyChecking=yes` sullo stesso
  `known_hosts`).
- **Scheda File più semplice.** Le azioni sul file compaiono solo quando ne
  selezioni uno; quelle meno usate e quelle sulla cartella stanno in due menu
  con il nome per esteso. La scheda ora sta nella finestra predefinita (prima
  chiedeva 1.220 px).
- **Rifiniture GUI:** testi secondari più leggibili nei due temi, spazio disco
  in TB, accenti corretti, icone di stato e voci «Attività»/«NAS» disposte
  correttamente appena compaiono.

## 1.44.16 - 2026-12-17

Client 1.44.16 e server 3.45.0.

- **Cartella virtuale: aggiornamento in tempo reale e auto-ripristino.**
  (1) L'indice del mount si risveglia sul change feed del NAS
  (`--wait-for-revision`) invece di interrogare ogni 60 s; se il feed non è
  disponibile torna al polling. (2) Dopo ogni aggiornamento dell'indice il
  mount notifica al kernel le voci aggiunte, cambiate o rimosse (invalidazione
  di dentry/attributi, `NotifyDelete` per le cancellazioni), così i file
  manager non restano su una vista vecchia. (3) La GUI, dopo due controlli
  consecutivi falliti, riavvia da sola il mount (al massimo 3 tentativi a
  distanza di un minuto); se non si ripristina mostra una notifica desktop
  (una ogni 30 minuti).

## 1.44.15 - 2026-12-17

Client 1.44.15 e server 3.45.0.

- **Cartella virtuale: quattro correzioni dalla revisione del mount FUSE.**
  (1) L'indicizzazione dei figli di una cartella faceva una scansione lineare
  per ogni voce (quadratica): con decine di migliaia di file in una sola
  cartella ogni refresh dell'indice si bloccava; ora è O(1) per voce.
  (2) `RENAME_EXCHANGE` veniva trattato come rinomina semplice e sovrascriveva
  la destinazione perdendone il contenuto: ora le flag non supportate sono
  rifiutate con `EINVAL`. (3) `Create`/`Mkdir` ignoravano il mode richiesto
  (script e binari compilati nascevano senza bit eseguibile): ora il mode è
  rispettato. (4) `Flush` faceva `fsync` a ogni `close`, molto lento sui dischi
  rotanti con tanti file piccoli: ora l'`fsync` avviene solo su richiesta
  esplicita. Il test FUSE reale (opt-in `NASBOX_TEST_FUSE=1`) era rimasto
  indietro rispetto al prefetch del listing ed è stato riallineato; aggiunti
  test per indice grande, mode e rename exchange.

- **CI test: pacchetto apt degli strumenti E2E corretto.** `flock` non è un
  pacchetto Ubuntu (il binario sta in `util-linux`): il job `go` del workflow
  test falliva al passo di installazione. Ora installa `util-linux` e
  verifica esplicitamente `rsync flock sha256sum bash` con `command -v`.

- **Workflow di package: un solo build Windows e timeout più ampio.** Il job
  sperimentale `windows` compilava il client due volte (una build "di verifica"
  e poi quella con `-H=windowsgui` per l'artefatto) e con `timeout-minutes: 10`
  veniva cancellato al limite a ogni tag da 1.30.2 in poi (589s, 592s, poi
  612-641s). Un timeout non è un fallimento ma una cancellazione, quindi
  `continue-on-error` non lo assorbiva: il run intero risultava `cancelled` e la
  release partiva con ~10 minuti di ritardo. Ora resta un solo build e il limite
  è 25 minuti (verificato col `workflow_dispatch`: 465s, run verde). Nessuna
  modifica al prodotto.

## 1.44.14 - 2026-12-17

Client 1.44.14, daemon 3.45.0 (unchanged).

- **Differenze: i file solo-online della cartella virtuale non sono più
  segnalati come «manca in locale».** L'audit di integrità non conosceva il
  registro `virtual_only`: su un PC virtuale con file non materializzati
  segnalava centinaia di `missing_local` (falsi problemi). Ora i placeholder
  registrati vengono saltati e restano segnalate solo le differenze reali.

## 1.44.13 - 2026-12-17

Client 1.44.13, daemon 3.45.0 (unchanged).

- **Cache delle identità locali aggiornata dopo l'hash.** Dopo aver calcolato
  il digest di un file, la scansione non salvava la nuova identità
  (`ctime`/inode/digest) in `file_identity`: ogni passaggio che rileggeva la
  cartella (mirror hardlink, riavvio, cambio in una sottocartella) ricalcolava
  tutti i digest, rileggendo anche 70 GB a ogni giro. Ora le identità dei file
  hashati vengono persistite e le scansioni successive riusano il digest.

## 1.44.12 - 2026-12-17

Client 1.44.12, daemon 3.45.0 (unchanged).

- **Mirror in modalità virtuale senza copia fisica.** Con la cartella virtuale
  attiva, `rsync` del mirror copiava l'intera sorgente nel backing nascosto:
  lo spazio veniva raddoppiato e il backing si riempiva di nuovo anche dopo
  un'eviction. Ora in modalità virtuale il mirror usa `--link-dest` sulla
  sorgente stessa: i file nel backing sono hardlink (stesso inode, zero
  blocchi aggiuntivi) e il normale passaggio di sync carica le modifiche sul
  NAS. Se sorgente e backing sono su filesystem diversi il mirror si ferma
  con un errore chiaro invece di copiare. Le cartelle mirror vengono
  ricontrollate a ogni passaggio (le modifiche in-place alla sorgente non
  generano eventi sulla directory) e **Sincronizza cartelle** avvia subito
  anche la sincronizzazione; il messaggio di stato dice «cartelle verificate».

## 1.44.11 - 2026-12-17

Client 1.44.11, daemon 3.45.0 (unchanged).

- **La cartella virtuale è l'unica modalità del client (Linux).**
  - **Wizard di prima installazione:** niente più scelta tra cartella fisica
    e virtuale. La cartella scelta diventa sempre il mount online-only
    (l'albero completo del NAS è visibile subito, i file si scaricano
    all'apertura, il wizard avvia `nasbox-virtual.service`). Se la cartella
    contiene già file (per esempio da un'installazione precedente) vengono
    spostati nel backing nascosto sullo stesso filesystem: non si perde
    nulla.
  - **PC già in modalità fisica:** al primo avvio della GUI dopo
    l'aggiornamento la cartella fisica viene convertita automaticamente in
    cartella virtuale (rename nel backing, backup
    `client.json.pre-virtual-*`, marker del repository riassociato, servizio
    del mount installato). Se la conversione non è possibile (volume non
    montato, backing già occupata, mount attivo) la cartella fisica resta
    intatta e il client continua a funzionare.
  - **`virtual-demigrate` resta solo come recupero manuale:** imposta
    `virtual_legacy_physical` in `client.json` così la conversione
    automatica non riparte; basta rimuovere la chiave per tornare al
    virtuale.
  - **README e MANUAL aggiornati:** la cartella virtuale è descritta come la
    modalità unica (FUSE richiesto, backing nascosto, conversione delle
    installazioni fisiche), non più come opzione consigliata con fallback
    fisico. `install.sh` avvisa se manca `fusermount3`.

## 1.44.10 - 2026-12-17

Client 1.44.10, daemon 3.45.0 (unchanged).

- **Differenze: i log di build LaTeX non sono più segnalati per sempre.**
  La scansione di sync salta un `.log`/`.out` quando il documento `.tex`/`.ltx`
  è nella stessa cartella (ogni compilazione lo riscrive e non va mai
  caricato), ma l'audit di integrità non applicava questa regola: confrontava
  il file con il digest sul NAS a ogni giro e segnalava
  `SADE-Incantesimi-vol2.log` come «contenuto diverso» in modo permanente,
  senza che sincronizzare, caricare o scaricare potesse risolvere. Ora la
  regola sta nel pacchetto `excludes` e vale per entrambi: l'audit la salta e
  i referti già scritti nascondono quelle voci. Un log applicativo senza un
  documento LaTeX accanto continua a essere sincronizzato e controllato.
- **Differenze: «Ignora», «Verifica» e le risoluzioni in massa ora valgono
  anche dopo il riavvio.** Le voci risolte/ignorate venivano solo nascoste
  nella sessione corrente: al riavvio della GUI il vecchio referto le
  mostrava di nuovo. Ora vengono rimosse dall'ultimo referto su disco; il
  successivo audit scrive un referto nuovo e segnala di nuovo ciò che è
  ancora diverso.

## 1.44.9 - 2026-12-17

Client 1.44.9, daemon 3.45.0 (unchanged).

- **Notifiche desktop: scompaiono dopo 10 secondi.** Fyne chiamava il demone
  freedesktop con `expire_timeout=0` («mai scadere»), quindi i popup di NASBox
  restavano sullo schermo finché non venivano chiusi a mano. Su Linux ora la
  notifica viene inviata direttamente su D-Bus con timeout di 10 secondi e,
  per i demoni che lo ignorano, viene chiusa esplicitamente dopo 10 secondi;
  se D-Bus non è disponibile resta il fallback di Fyne.

## 1.44.8 - 2026-12-17

Client 1.44.8, daemon 3.45.0 (unchanged).

- **Conflitti: niente più falsi conflitti in `.git` e nelle cartelle escluse.**
  La scansione dei conflitti nella GUI ignorava le esclusioni: copie
  `(conflitto da ...)` rimaste in `.git` o in cartelle non sincronizzate
  (`exclude_patterns`, sync selettiva, cache) comparivano nel badge di File
  come conflitti da risolvere, ma il motore non le tocca. Ora la scansione
  applica le stesse esclusioni del sync e salta anche i sottoalberi esclusi.
- **File: i conflitti sono raggiungibili dalla sezione File.** Quando ci sono
  conflitti aperti, sopra l'elenco compare un avviso con il pulsante
  «Risolvi» che apre il dialogo Conflitti. Se l'originale non esiste più, nel
  dialogo viene preselezionata la copia esistente così la risoluzione non
  fallisce più con «versione originale non disponibile».

## 1.44.7 - 2026-12-16

Client 1.44.7, daemon 3.45.0 (unchanged).

- **Cartella virtuale: niente più cancellazioni/ricariche dei file appena materializzati.**
  Una passata di sync che aveva già scansionato la cartella prima che il mount
  scaricasse un file poteva vederlo assente dalla snapshot ma non più in
  `virtual_only` (`OnMaterialized` l'aveva già rimossa): il pianificatore lo
  trattava come cancellazione locale e lo eliminava dal NAS, salvo poi
  ricaricarlo alla passata successiva. Ora `applyVirtualOnly` rileva i file
  regolari presenti nel backing e li re-inserisce nella mappa locale prima del
  planning; `OnMaterialized` allinea anche la `local_observation` alla baseline
  (nessun causal locale inventato).
- **Cartella virtuale: CPU e scansioni complete continue eliminate.** Il
  watcher ignora gli eventi dei file virtuali materializzati con metadati
  identici alla baseline (non sono modifiche utente); la scansione
  incrementale assorbe i file materializzati invariati senza forzare una
  scansione completa; l'aggiunta dei watch per una nuova cartella percorre
  solo il nuovo sottoalbero invece di ri-walkare l'intero albero a ogni evento.

## 1.44.6 - 2026-12-16

Client 1.44.6, daemon 3.45.0 (unchanged).

- **CPU alta con la cartella virtuale: niente più sync a ogni lettura di un
  file.** `virtualfs.touch()` riscriveva i timestamp del file nel backing a
  ogni apertura/lettura: `utimensat` cambia il ctime e genera un evento
  inotify (`IN_ATTRIB`) nella cartella sorvegliata dal motore di sync, quindi
  ogni accesso a un file già materializzato avviava una passata (scansione
  completa inclusa) e teneva la CPU occupata. L'ultimo accesso resta ora
  tracciato in memoria e in SQLite dall'hook `OnAccess`, senza toccare il
  file su disco.
- **Watcher: eventi di soli metadati ignorati e burst coalesciati.** Gli
  eventi `Chmod` senza scrittura/creazione/rimozione non avviano più una
  passata (NASBox non sincronizza i permessi). Gli eventi accumulati in una
  finestra di debounce vengono drenati in un unico batch dal runner: una
  raffica di path non produce più una passata completa per ciascun percorso.

## 1.44.5 - 2026-12-15

Client 1.44.5, daemon 3.45.0 (unchanged).

- **Installazione Linux: archivio `tar.gz` con `install.sh` al posto del
  `.deb`.** Il `.deb` metteva il binario in `/usr/bin`, dove il client non
  può aggiornarsi da solo: ogni versione andava installata a mano con
  `sudo`. Le release ora contengono `nasbox-go-<versione>-linux-amd64.tar.gz`
  con binario, `install.sh`, `uninstall.sh`, launcher GHOST e icona.
  `install.sh` (nessun root) installa in `~/.local/bin` con menu, icona e
  avvio automatico, così il client si aggiorna da solo; rilanciato ripara
  o reinstalla.
- **`install.sh` gestisce il passaggio dal `.deb`.** Se trova il vecchio
  pacchetto lo segnala e indica `sudo apt remove nasbox-go`; l'avvio
  automatico utente sostituisce quello di sistema. Su un PC con la
  cartella virtuale fa puntare `nasbox-virtual.service` al nuovo binario e
  lo riavvia. `--uninstall` / `uninstall.sh` rimuove anche il servizio del
  mount, lasciando configurazione, stato e file.
- **CI:** l'archivio viene installato e disinstallato in una home
  temporanea a ogni release; gli script passano `shellcheck`.
- Il messaggio per un binario in una cartella non scrivibile ora spiega di
  reinstallare con `install.sh` invece di rimandare al gestore pacchetti.

## 1.44.4 - 2026-12-15

Client 1.44.4, daemon 3.45.0 (unchanged).

- **Niente più "permission denied" all'avvio con il client installato dal
  `.deb`.** Il recupero aggiornamenti apriva sempre
  `/usr/bin/nasbox-go.update-state.json.lock`, accanto al binario: in
  `/usr/bin` l'utente non può scrivere e ogni avvio di GUI e mount
  stampava due errori. Ora un binario in una cartella non scrivibile è
  considerato gestito dal pacchetto, come già faceva la GUI: il recupero
  all'avvio non fa nulla e `update-install` spiega di aggiornare con
  `apt install` invece di fallire sul lock.

## 1.44.3 - 2026-12-15

Client 1.44.3, daemon 3.45.0 (unchanged).

- **Prima installazione virtuale: niente più download dell'intero NAS.**
  Con la cartella virtuale scelta nel wizard, il backing locale è vuoto e
  nessun file ha una baseline: il motore trattava ogni file del NAS come
  "nuovo" e lo scaricava, per poi rimetterlo online-only solo dopo 24 ore.
  Ora un file presente solo sul NAS, mai visto da questo PC e assente dal
  backing diventa subito un placeholder (registro, baseline e osservazione
  allineati al NAS, in un'unica transazione). Un percorso già noto e
  assente in locale resta una cancellazione locale gestita dal planner, un
  file reale nel backing non viene mai nascosto e la modalità fisica non
  cambia.
- **Il wizard avvia il mount virtuale.** Scegliendo la cartella virtuale,
  il wizard non installava `nasbox-virtual.service`: la cartella scelta
  restava una directory vuota. Ora esegue il nuovo comando
  `nasbox-go virtual-service`, che installa e abilita il servizio del
  mount (lo stesso di `virtual-setup`, senza toccare GUI o cartelle) e si
  può usare anche a mano su un PC già virtuale.

## 1.44.2 - 2026-12-15

Client 1.44.2, daemon 3.45.0 (unchanged).

- **Prima installazione: marker locale creato dal wizard.** Il wizard di
  configurazione preparava il NAS ma non scriveva
  `~/.local/state/sync-daemon/repository-marker.json`: su un PC nuovo ogni
  passata falliva con "marker locale assente o non valido" finché la GUI
  non veniva riavviata. Ora "Inizia a sincronizzare" registra il marker
  subito dopo il bootstrap riuscito, come già faceva l'avvio della GUI, e
  continua a rifiutare un marker che appartiene a un altro repository.

## 1.44.1 - 2026-12-15

Client 1.44.1, daemon 3.45.0 (unchanged).

- **Prefetch delle cartelle reso prudente.** Elencare una cartella
  pre-scarica in background solo fino a 8 file piccoli (≤1 MiB ciascuno,
  max 4 MiB per elenco): aprire una cartella di musica o video non
  avvia più download enormi, mentre le prime aperture del file manager
  restano veloci.
- **File temporanei dei download ignorati dallo scan.** Il sidecar di
  resume viene scritto atomicamente tramite file `.nasbox-resume-*`
  temporanei nella cartella di destinazione: ora sono esclusi come gli
  altri staging del client, evitando che l'engine li carichi e li
  cancelli ripetutamente sul NAS durante un download.
- **Test UI senza flake.** I timer di ricerca debounced vengono fermati
  al termine di ogni test: niente più ricerca residua che interferiva
  con i test del coalescing in CI.

## 1.44.0 - 2026-12-15

Client 1.44.0, daemon 3.45.0.

- **Ricerca lato NAS.** La ricerca in *Files* ora chiede prima il manifest
  del NAS (nuovo verbo server `--search QUERY [--limit N] [--path PREFIX]`,
  capability `manifest_search_v1`, indice SQLite con fallback): trova
  anche i file che non sono mai stati scaricati su questo PC. I risultati
  locali appaiono subito e vengono sostituiti da quelli del NAS appena
  arrivano; se il NAS non risponde o è più vecchio si resta sui risultati
  locali. Le risposte vecchie vengono scartate e le ricerche server in
  volo sono una sola alla volta. Le query che iniziano con `--` funzionano.
- **Auto-eviction dei file materializzati.** Nuova tabella
  `virtual_materialized` (pinned/modified/evict_after) e hook del mount:
  un file scaricato automaticamente perché aperto online-only **resta
  locale finché non lo modifichi**; se lo modifichi, dopo la
  sincronizzazione torna online-only entro al massimo 24 ore
  (`virtual_auto_evict_hours`, default 24; `0` disattiva). I file con
  modifiche non sincronizzate non vengono mai toccati, i file fissati con
  «Tieni su questo PC» nemmeno, e i file aperti in un programma vengono
  saltati e ritentati (flock condiviso). Nomi con `..` (es. `report..pdf`)
  ora sono gestiti correttamente; niente resurrezione di placeholder se
  il file locale manca; righe stale ripulite su delete/rename.
- **Menu contestuale dei file manager molto più completo.** `nasbox-go
  integrate` installa 5 azioni multi-selezione in Thunar, Nautilus, Caja,
  Nemo e Dolphin: *Versioni precedenti*, *Tieni su questo PC* (nuovo
  comando `pin`), *Solo online* (`evict`, alias `virtual-evict`), *Apri in
  NASBox* (`reveal`) e *Riavvolgi a una data…*. Quando la GUI è aperta le
  richieste passano da IPC (con coda per pin multipli); altrimenti
  `pin`/`evict` agiscono direttamente e `versions`/`reveal`/`rewind`
  avviano l'app con una coda di richieste. URI con accenti/caratteri
  speciali decodificati, percorsi con spazi preservati, errori mostrati
  con la notifica di sistema, ghost rispettato da configurazione, e
  `--config` personalizzato mai instradato alla GUI sbagliata.
- **Web UI ricostruita da zero.** App embedded (`go:embed`, nessun CDN,
  CSP severa senza `unsafe-inline`) in stile Dropbox: **File** (con
  vista *Eliminati e versioni* e **Ripristina**), **Recenti**,
  **Condivisi**, **Cerca**, **Stato**; login in pagina con sessione
  `NASBOX_SESSION` (cookie HttpOnly/SameSite/Strict/Secure e CSRF legato
  alla sessione, logout, niente prompt Basic nativo; Basic resta per gli
  script su `/api/*`), layout mobile, anteprime browser-side (immagini
  ≤10 MB, testo via Range 64 KiB, PDF, audio/video — nessuna miniatura
  sul NAS), upload per-file in streaming con progresso/annulla/riprova e
  trascinamento di **cartelle intere**, creazione/modifica/eliminazione
  con conferma e statistiche, versioni e ripristino, gestione link
  condivisi (scadenza personalizzata, copia, revoca), contatori
  deduplicati per richiedente/giorno.
- **Sicurezza web.** Quota chunk verificata *prima* di ingerire (niente
  upload oltre quota né chunk orfani; staging multipart/share limitato,
  rollback su errore), semaforo separato per gli upload pubblici e
  scadenza massima 30 minuti (un link upload non può più bloccare gli
  upload dell'admin), cache asset versionata con hash, `WEB_PUBLIC_URL` e
  `Host` validati, errori interni non più esposti, `sameOrigin` controlla
  schema/porta/userinfo/path, sessione precedente revocata al re-login,
  hash PBKDF2/SHA-256 a lunghezza fissa, `share-links.json` corrotto
  messo da parte con backup, dedupe contatori limitato, storico filtrato,
  405 espliciti, `WEB_TRUST_PROXY` per `X-Forwarded-For`/`Proto`.
- **Correzioni dalla review.** Parsing di `rewind` manuale (flag in
  qualsiasi posizione, nessun allargamento silenzioso a tutto l'albero,
  root `.` coerente), baseline registrata al pin, pin della radice,
  serializzazione pin/evict con i pass di sync, `--config` propagato a
  GUI/systemd con `ExecStart` quotato, ghost da configurazione rifiutato
  anche da `virtual-setup`.

## 1.43.3 - 2026-12-15

Client 1.43.3, daemon 3.44.0.

- **Rewind: scegli la data dall'elenco.** I dialoghi "Riavvolgi a una
  data…" (tasto destro su file/cartella e rewind dell'intero albero)
  ora mostrano una tendina con le date reali del journal — per un
  singolo elemento, i giorni in cui quell'elemento è cambiato — invece
  di chiedere di scrivere la data a mano. Digitare una data resta
  possibile e vince sulla scelta. Nuovo verbo server `--rewind-dates`
  (capability `rewind_dates_v1`); con un daemon più vecchio la tendina
  resta vuota e si continua a scrivere la data.

## 1.43.2 - 2026-12-15

Client 1.43.2, daemon 3.43.0 (unchanged).

- **Aprire una cartella mai letta è più veloce.** L'elenco dei file era
  già immediato (indice locale); il ritardo veniva dalle aperture che
  il file manager fa subito dopo per riconoscere i tipi dei file, ognuna
  con download dal NAS. Ora il mount, a ogni elenco di cartella,
  pre-scarica in background i file online-only contenuti (concorrenza
  limitata a 3): quando il file manager li apre, sono già in cache.

## 1.43.1 - 2026-12-15

Client 1.43.1, daemon 3.43.0 (unchanged).

- **Auto-sanazione del mount virtuale: un file manager non resta più
  appeso.** I fetch dei file online-only sono ora limitati nel tempo
  (30 s) a livello di operazione FUSE: se un download è lento, il
  programma riceve un errore e la finestra resta viva, mentre il
  download continua in background e la prossima apertura trova il file
  in cache. Inoltre il processo del mount ha un watchdog: se il
  mountpoint smette di rispondere per ~15 secondi, il processo esce e
  systemd (`Restart=always`) lo riavvia con un mount pulito — le
  richieste bloccate falliscono con errore invece di restare appese
  nel kernel per sempre.

## 1.43.0 - 2026-12-15

Client 1.43.0, daemon 3.43.0: the rewind verbs accept an optional path
(new `rewind_path_v1` capability; older daemons keep working for
whole-tree rewinds, and per-path requests against them are refused by
the client instead of silently widening to the whole tree).

- **File è una sola vista, come Dropbox.** Le schede permanenti
  Conflitti, Storico e Differenze sono sparite dalla sezione File:
  diventano dialoghi aperti quando servono — dalla card "cosa richiede
  te" in Home, dalla palette, dal tray e dai collegamenti esistenti.
  Nessuna funzione è persa: risolvere conflitti, vedere eliminati e
  versioni precedenti, leggere e risolvere le differenze di integrità
  restano a un clic dalla card che li segnala.
- **Tasto destro su file/cartella: riavvolgi questo elemento.** In File
  e in Ricerca, il menu contestuale di ogni riga offre Apri, Versioni
  precedenti, "Tieni su questo PC" / "Rendi solo online" (con i file
  virtuali) e **"Riavvolgi a una data…"**: un dialogo di anteprima e
  conferma che riavvolge solo quel file o quella cartella allo stato di
  una data scelta, senza toccare il resto dell'albero.
- **Rewind per-percorso completo.** I verbi server `--rewind-plan` /
  `--rewind-execute` accettano un percorso opzionale (file o sottotipo
  cartella) con lease invariato; la CLI `nasbox-go rewind --path <p>`
  apre il dialogo GUI per quell'elemento (e con `--to`/`--execute`
  applica da terminale), pensata anche per l'integrazione col file
  manager.
- **Blocchi del mount: recupero senza intervento dell'utente.** Il
  servizio del mount virtuale ora è `Restart=always`: se il processo
  del mount viene ucciso o esce in qualsiasi modo, systemd lo riavvia
  da solo entro 10 secondi (uno stop esplicito, come quello di
  `virtual-demigrate`, resta uno stop). All'avvio il mount sonda il
  mountpoint con timeout *prima* di qualsiasi stat sincrono, così un
  mount stantio non può più bloccare nemmeno la ripartenza; e il
  controllo dello stato mount nella GUI non occupa più il thread
  dell'interfaccia (la card "serve la tua attenzione" segnala il mount
  morto con un pulsante di riavvio a un clic).

## 1.42.1 - 2026-12-15

Client 1.42.1, daemon 3.42.0 (unchanged).

- **Mount stantio: ripresa automatica.** Se il mountpoint punta a un
  mount FUSE morto (processo precedente ucciso), la preparazione del
  mount ora lo sonda con timeout prima di toccarlo e lo stacca in lazy
  invece di restare appesa in una stat verso la connessione morta.
  L'unità systemd del mount ha `TimeoutStopSec=15s` così uno stop non
  resta appeso in attesa del keeper.

## 1.42.0 - 2026-12-15

Client 1.42.0, daemon 3.42.0 (unchanged).

- **Interfaccia semplificata stile Dropbox, senza perdere capacità.** La
  sidebar di default mostra solo Home, File e Impostazioni; Attività e
  NAS compaiono con il toggle "avanzate" o alla prima navigazione diretta
  (card, palette, scorciatoie) — tutte le funzioni restano raggiungibili.
  In Files, i pulsanti *Tieni su questo PC* / *Libera spazio* agiscono
  anche sulla cartella corrente (non solo sulla selezione), con conferma
  per l'intero albero. La scheda NAS segnala il mount virtuale inattivo o
  stantio con riavvio a un click, e la stessa voce compare nella card
  "serve la tua attenzione" in Home. La palette guadagna Riavvia mount,
  Esporta configurazione e pin/evict sulla selezione. Icone di stato
  per-file anche in Ricerca.
- **`nasbox-go virtual-demigrate`**: il ritorno alla cartella fisica —
  ferma il servizio di mount, rinomina il backing nella cartella utente,
  riscrive la configurazione e riaggancia il marker (backup scritto prima
  dello spostamento, istruzioni di recupero in caso di errore).
- Robustezza dall'audit di fase 3: evict serializzato con le passate del
  motore e in due fasi (placeholder prima, rimozione poi), snapshot di
  scansione non più inquinato dai placeholder sintetizzati, predicato di
  esclusione applicato dal FUSE a scritture/rinomine/cancellazioni,
  refresh dell'indice riscritto sul protocollo del runner (revisione
  prima dell'export, reload completo su mismatch, cursore che avanza
  solo a refresh riuscito), lock del mount acquisito prima della
  preparazione del mountpoint, secondo segnale = uscita forzata,
  `unmount` con target corretto in fase 3, ghost che rifiuta anche
  `virtual-migrate`/`virtual-evict`/`virtual-demigrate`, cache read-only
  validata fuori dal root sincronizzato, invalidazione delle copie pulite
  quando il digest remoto cambia, wizard con chiavi virtuali sempre
  persistite in modo coerente.

## 1.41.1 - 2026-12-15

Client 1.41.1, daemon 3.42.0 (unchanged).

- **Mount FUSE: coda richieste molto più profonda** (`MaxBackground=128`
  contro il default 12 di go-fuse). Con la coda bassa, un file manager che
  enumera/apre molti file (thumbnail, scansioni) restava bloccato in
  `fuse_chan_send` dietro ai download lunghi; ora listing e stat restano
  reattivi anche mentre i fetch sono in corso.

## 1.41.0 - 2026-12-15

Client 1.41.0, daemon 3.42.0 (unchanged).

- **Cartella virtuale gestibile dalla GUI.** Nella scheda Files, oltre ai
  pulsanti sulla selezione, la riga di navigazione ha *Tieni su questo PC*
  e *Libera spazio* per la cartella corrente (con conferma per l'intero
  albero): virtualizzare/de-virtualizzare una cartella non richiede più
  la CLI. La scheda NAS mostra lo stato del mount con riavvio a un
  pulsante; la card "serve la tua attenzione" segnala il mount
  inattivo/stantio con la stessa azione.
- **`nasbox-go virtual-demigrate`**: il percorso inverso di
  `virtual-migrate` — ferma GUI e mount, rinomina il backing nascosto
  nella cartella utente (di nuovo fisica), ripristina la configurazione
  (`local_root` fisico, `virtual_files` spento, marker riassociato),
  backup della config scritto prima dello spostamento e istruzioni di
  recupero in caso di errore a metà operazione.
- Robustezza residua dall'audit di fase 3: i placeholder sintetizzati non
  inquinano più la snapshot trattenuta dal runner né sono candidati
  rename; un fetch che atterra tra scansione e applicazione del registro
  viene improntato e inserito invece che letto come cancellazione; le
  operazioni mutanti del mount sono rifiutate sotto i path esclusi
  (niente più rename incluso→escluso che cancella la sorgente sul NAS);
  il refresh dell'indice segue lo stesso protocollo di revisione del
  runner; `unmount` senza argomenti usa `virtual_mountpoint`; in ghost
  anche `virtual-migrate`/`virtual-evict`/`virtual-demigrate` sono
  rifiutati e la cache read-only deve stare fuori dal root sincronizzato.

## 1.40.3 - 2026-12-15

Client 1.40.3, daemon 3.42.0 (unchanged). Solo test/CI:

- **Test di mount FUSE dietro opt-in** (`NASBOX_TEST_FUSE=1`). Sui runner
  GitHub i privilegi FUSE reali mancano e i test di mount andavano in
  timeout facendo fallire il job `go` (release 1.40.0–1.40.2 assenti su
  GitHub pur essendo il canale firmato aggiornato). In locale si eseguono
  con la variabile impostata. Allinea anche `rename_candidates_test.go`
  alla firma a tre argomenti introdotta in 1.39.1 (il file non era stato
  trasferito nel commit, e `go vet` in CI falliva su quella chiamata).

## 1.40.2 - 2026-12-15

Client 1.40.2, daemon 3.42.0 (unchanged).

- **Niente più spam "Fyne error" dai comandi CLI.** Le icone di stato
  themed erano variabili di pacchetto inizializzate prima che esistesse
  un'app Fyne, così ogni comando (`version`, `status`, …) stampava errori
  sullo stderr. Ora le icone sono costruite lazy alla prima richiesta
  dalla GUI.

## 1.40.1 - 2026-12-15

Client 1.40.1, daemon 3.42.0 (unchanged).

- **Icone di stato per-file (stile Dropbox).** Browse e ricerca mostrano
  un'icona di stato accanto a ogni file — sincronizzato, solo-online,
  in caricamento/scaricamento, conflitto, errore — calcolata dalla stessa
  logica di stato esistente (nessun costo extra in browse; una stat per
  riga visibile in ricerca). Il testo di stato resta per accessibilità.
- **Palette comandi più coprente**: Esporta configurazione sempre
  disponibile; Riavvia mount virtuale solo con `virtual_files` attivo;
  Tieni su questo PC / Libera spazio solo con una selezione in Files.
- **Card "serve la tua attenzione"**: il mount virtuale inattivo o stantio
  compare tra le cose che chiedono l'utente, con azione di riavvio
  (stato sondato fuori dal thread UI dal monitor esistente).
- Robustezza: nel mount, refresh che invalida le copie pulite il cui
  digest remoto è cambiato (niente più byte stantii a parità di
  dimensione), file temporanei di transfer mai mostrati nelle listing,
  registro inode limitato all'albero vivo. In migrazione, backup della
  config scritto prima del rename e percorsi validati disgiunti. Nel
  wizard, le chiavi virtuali sono sempre persistite (niente configurazioni
  semi-migrate).

## 1.40.0 - 2026-12-15

Client 1.40.0, daemon 3.42.0 (unchanged).

- **`nasbox-go virtual-setup`: un comando per diventare virtuali.** Chiude
  la GUI via IPC (nuovo comando `quit`), esegue la migrazione, installa e
  abilita l'unità systemd utente `nasbox-virtual` (il contenuto è anche in
  `packaging/nasbox-virtual.service`) e riavvia la GUI. Idempotente: su un
  PC già virtuale aggiorna solo il servizio.
- Manuale: documentata la sequenza per convertire un altro PC (es. il 122)
  quando viene acceso — aggiornamento dal canale, poi `virtual-setup`.

## 1.39.1 - 2026-12-15

Client 1.39.1, daemon 3.42.0 (unchanged). Robustezza del modo virtuale:

- **Evict serializzato con le passate del motore** (mutex di processo) e
  in due fasi (prima i placeholder, poi la rimozione dei backing): niente
  più finestre in cui un file evitto possa essere letto come cancellazione
  locale. La CLI `virtual-evict` rifiuta di partire con la GUI attiva; la
  GUI esegue l'evict sotto lo stesso lock. `ForgetPaths` e `PruneExcluded`
  ripuliscono anche il registro `virtual_only`.
- **Snapshot di scansione non più inquinato dai placeholder**: la mappa
  trattenuta dal runner è una copia; i file sintetizzati non entrano nei
  candidati rename e non mascherano scansioni incrementali successive. Se
  un fetch atterra tra scansione e applicazione del registro, il file
  viene improntato e inserito invece che rischiare una lettura come
  cancellazione.
- **Esclusioni applicate dal mount**: creazioni, scritture, rinomine,
  cancellazioni e setattr sotto path esclusi dalla sync sono rifiutati
  (`EACCES`) prima di qualsiasi materializzazione — niente più rename
  incluso→escluso che cancella la sorgente sul NAS.
- **Refresh indice riscritto sul modello del runner**: revisione letta
  prima dell'export, reload completo su regressione/mismatch, cursore che
  avanza solo a refresh riuscito. Lock del mount acquisito prima della
  preparazione del mountpoint; secondo segnale = uscita forzata;
  `unmount` di default punta alla cartella virtuale configurata in fase 3.
- **Ghost**: `virtual-migrate`/`virtual-evict` sono rifiutati in modalità
  ghost; la cache read-only deve stare fuori dal root sincronizzato
  (validazione di disgiunzione). Backup della config scritto prima del
  rename in migrazione.
- Shippa `packaging/nasbox-virtual.service` (unità systemd utente per
  l'avvio automatico del mount).

## 1.39.0 - 2026-12-15

Client 1.39.0, daemon 3.42.0 (unchanged).

- **Il virtuale entra nell'interfaccia.** Nella scheda Files, la selezione
  ha due azioni nuove: *Tieni su questo PC* (pin: scarica il file o
  l'intera cartella nel backing) e *Libera spazio* (evict online-only,
  ricorsivo per le cartelle). La scheda NAS mostra lo stato del mount
  virtuale (attivo / non montato / montato ma non risponde) con pulsante
  di riavvio. La logica di evict è ora nel motore
  (`engine.EvictVirtualFiles`) e condivisa da CLI e GUI.
- **Ghost = policy sola lettura sul mount.** Con `mode: ghost` il mount
  parte sempre in sola lettura, anche in modalità virtual_files: la
  consultazione non scrive mai nel backing.
- **Mount più robusto contro i mount stantii.** Se il mountpoint risponde
  "transport endpoint not connected" (processo precedente morto), il
  comando `mount` lo stacca in lazy e rimonta sullo stesso percorso
  invece di fallire.
- **Wizard di prima configurazione**: spunta per default la cartella
  virtuale quando la cartella scelta è nuova/vuota (backing nascosto
  creato, `virtual_files` configurato); con cartella non vuota resta il
  comportamento fisico classico.

## 1.38.2 - 2026-12-15

Client 1.38.2, daemon 3.42.0 (unchanged). Bugfix del motore virtual-only:

- **Ripristinato un file cancellato per errore dopo un evict.** Nelle
  passate incrementali la scansione può portare per un giro la voce di un
  file appena evitto dalla snapshot precedente; il riconoscimento del
  placeholder scambiava quella presenza stale per un file materializzato
  e rimuoveva la riga di registro, così la passata successiva leggeva il
  file come eliminato in locale e propagava la cancellazione al NAS. Ora
  "materializzato" è deciso da una stat reale sul backing, mai dalla
  mappa di scansione. (Test di regressione dedicato.)

## 1.38.1 - 2026-12-15

Client 1.38.1, daemon 3.42.0 (unchanged).

- **`virtual-evict` accetta cartelle intere.** Passando una directory (o
  `.` per l'intero albero) rende online-only tutti i file tracciati sotto
  di essa in un'unica operazione, liberando lo spazio del backing senza
  toccare il NAS. Solo i file tracciati e non modificati in locale vengono
  evitti; i file locali mai sincronizzati non sono mai toccati. Il
  controllo "non modificato" usa size+mtime quando coincidono con la
  baseline (niente hash dell'intero albero).

## 1.38.0 - 2026-12-15

Client 1.38.0, daemon 3.42.0 (unchanged).

- **Fase 3 del mount virtuale: si può lavorare solo nel virtuale.** Il
  motore conosce ora i file virtual-only (nuova tabella `virtual_only`
  nello stato locale): un file presente solo sul NAS non viene più
  scambiato per una cancellazione locale; se cambia sul NAS, il
  placeholder segue la nuova impronta senza scaricarlo, e una volta
  materializzato e modificato risale normalmente. Cancellare dal mount
  resta una cancellazione (con le guardie), mentre il nuovo
  `nasbox-go virtual-evict <percorsi>` rimette i file solo-online
  liberando spazio senza toccare il NAS (rifiuta i file con modifiche
  locali non sincronizzate).
- **`nasbox-go virtual-migrate`** converte un PC alla modalità virtuale:
  la cartella fisica diventa il backing nascosto in
  `~/.local/state/sync-daemon/virtual-backing`, `local_root` configurato
  punta lì, e la cartella utente diventa il mountpoint FUSE stesso.
  Fattibile solo con GUI chiusa e mount smontato; salva un backup della
  config (`client.json.pre-virtual-*`) e riaaggancia il marker del
  repository al nuovo percorso. `mount` in questa modalità monta la
  cartella utente e aggiorna l'indice a ogni revisione NAS.
- Limite noto: nelle cartelle escluse dalla sync selettiva i file
  virtuali si leggono/materializzano, ma modifiche ed eliminazioni dal
  mount non si propagano (come già accade scrivendo nella cartella reale
  in quelle cartelle).

## 1.37.0 - 2026-12-15

Client 1.37.0, daemon 3.42.0 (unchanged).

- **Mount virtuale read-write.** Il mount online-only diventa una cartella
  come Dropbox: di default è scrivibile e ha come backing il root
  sincronizzato reale. Aprire un file non ancora materializzato lo scarica
  nella cartella sincronizzata (registrando la sua baseline, così il motore
  non lo ricarica); creazioni, modifiche, rinomine ed eliminazioni fatte
  attraverso il mount atterrano nella cartella sincronizzata e si
  propagano con watcher, guardie e conflitti esistenti. L'indice si
  aggiorna da solo a ogni cambio di revisione del NAS (delta manifest):
  i file creati da altri PC compaiono senza rimontare. `--read-only`
  mantiene il comportamento di fase 1 (cache separata, sola lettura).
  Limiti noti: niente eviction online-only (un file materializzato resta
  su disco; eliminarlo dalla cartella reale è una cancellazione normale),
  e nelle cartelle escluse dalla sync le scritture valgono solo in locale,
  come scrivendo direttamente nella cartella reale.

## 1.36.1 - 2026-12-15

Client 1.36.1, daemon 3.42.0 (unchanged). Patch del mount virtuale:

- **File modificati dopo il mount leggibili.** Se un file cambia sul NAS
  dopo la fotografia dell'indice, il download già verificato dal backend
  viene accettato e la voce d'indice aggiornata (dimensione/mtime), invece
  di fallire ogni apertura con EIO.
- **Ownership corretta nel mount.** Listing e file mostrano uid/gid
  dell'utente che ha montato, non root.

## 1.36.0 - 2026-12-15

Client 1.36.0, daemon 3.42.0.

- **Mount virtuale online-only (fase 1, read-only).** Nuovo comando
  `nasbox-go mount`: presenta l'intero albero NAS in una cartella separata
  (`~/NASBox-virtual` di default) leggendo listing e metadati dall'indice
  del manifest, senza rete; i contenuti vengono scaricati nella cache
  locale solo alla prima apertura e poi serviti da lì, con cap configurabile
  (`virtual_cache_max_mb`, default 2048 MiB, eviction LRU che non tocca i
  file aperti). L'indice è una fotografia al mount (rimonta per aggiornare);
  il root sincronizzato reale non è toccato. `unmount` smonta; Ctrl+C chiude
  in modo pulito. Solo Linux per ora (stub con errore chiaro sugli altri OS).
- **Condivisione leggera.** I link della web UI ora supportano tre tipi —
  download file, navigazione/download di una **cartella** (confinata alla
  cartella linkata), **upload-only** (drop di file in una cartella, con
  nomi univoci come gli upload autenticati) — più **password** opzionale
  (solo hash salato, verifica stateless via Basic Auth) e un registro
  compatto `state/share-downloads.log` (data, id link, tipo, percorso, IP,
  dimensione; mai token). Nessun nuovo lavoro di fondo sul NAS: niente
  thumbnail/indici/scan, il publish riusa la pipeline esistente.
- **Rewind a una data.** Nuovi verbi demone `--rewind-plan <unix>` e
  `--rewind-execute <unix> <device>` (capacità `rewind_v1`): ricostruiscono
  lo stato dell'albero a una data dal manifest base + replay del journal,
  mostrano il diff (da ripristinare / da eliminare / non disponibili se i
  chunk sono stati GC'd) e applicano con le transazioni esistenti (backup
  nello storico, intent di recovery). Orizzonte: ultima compattazione del
  journal. Accessibile da CLI (`nasbox-go rewind --to <data> [--execute]`,
  anteprima di default) e dalla sezione Storico della GUI (data, anteprima
  obbligatoria, conferma esplicita).
- **Accesso remoto ultra-leggero.** Script `tools/nasbox-reverse-tunnel.sh`:
  tunnel SSH inverso dal NAS a un bastione sotto controllo dell'utente
  (un processo `ssh`, bind solo su localhost del bastione, respawn
  automatico), zero porte aperte in casa e zero nuovi demoni sul NAS;
  procedura completa in DEPLOYMENT.md. Il modello multi-utente resta
  delegato a chiavi SSH/rete (documentato in SECURITY.md): nessun account
  nel demone.

## 1.35.0 - 2026-12-15

Client 1.35.0, daemon 3.41.0. Esito di una revisione completa del sorgente
(motore di sync, demone, sicurezza, GUI, CI):

- **Rename più sicuri.** I candidati di rename vengono ora costruiti solo
  dai file presenti nella scansione corrente: le righe storiche della
  tabella `file_identity` (ereditate dal client Python e mai aggiornate dai
  passaggi normali) per percorsi non più esistenti non possono più essere
  scelte come destinazione, evitando che un file venga spostato su un
  percorso inesistente e poi cancellato dal NAS al passaggio successivo.
  Stessa regola nella preview.
- **Guardia cancellazioni fail-closed.** Lo stato della guardia cumulativa
  (`delete-safety.json`) è ora protetto da un lock tra processi, scritto su
  file temporanei univoci e trattato come bloccante se corrotto o
  illeggibile, invece di azzerare silenziosamente il conteggio. La conferma
  esplicita (`confirm-delete`) mette da parte il file corrotto
  (`*.corrupt-<timestamp>`) invece di sovrascriverlo.
- **Baseline oneste.** Prima di spostare file in trash o rinominarli si
  riverifica il digest pianificato (size+mtime possono essere conservati da
  una riscrittura in place); dopo un download la baseline si registra solo
  con l'impronta reale del file su disco, mai con quella remota presunta.
  Gli errori di salvataggio delle baseline di rename non sono più ignorati
  e il manifesto in cache del runner non viene più mutato dai passaggi.
  I file illeggibili (Held) sono esclusi anche dalla pianificazione delle
  tombstone. Race sul contesto del backend rsync corretta e annullamento a
  metà passata fatto rispettare.
- **Demone: niente escape via symlink.** I verbi mutanti (browse rename/
  delete, checked delete, staging publish, chunk ingest, snapshot) e il
  restore da snapshot verificano ora ogni componente di percorso sotto la
  share, come già facevano publish e web UI: un symlink annidato non può
  più redirigere letture/scritture fuori dalla share. ID snapshot con
  traversal rifiutati, digest malformati da meta corrotti non fanno più
  panic, e la quota `CHUNK_MAX_MB` è applicata anche all'ingresso dei chunk
  (batch, compressi, upload web), non solo alla GC.
- **Auto-aggiornamento del demone fail-closed.** `--server-update-install`
  richiede il sidecar `.sha256` del binario versionato (prima era opzionale);
  stessa verifica sul percorso legacy dello script bash. Il firmamatore del
  manifesto scrive la firma in atomico e avvisa se la chiave è leggibile da
  gruppo/altri; `publish_go_client.py` firma prima di pubblicare e deriva
  `requires_server` dalla versione del demone.
- **GUI: meno churn.** Il refresh della vista log è coalescito a 250 ms
  (niente più clonazione+ordinamento a ogni evento), gli emblemi dei conflitti
  risolti vengono rimossi, le chiavi di throttle delle notifiche sono fisse
  con sweep delle scadute, l'indice di ricerca viene rilasciato dopo
  5 minuti di inattività, il timer da 30 s non ricostruisce widget a finestra
  nascosta e i rebuild per cambio lingua/tema non accumulano più scorciatoie
  duplicate né registrazioni wide-row obsolete.
- **CI.** Gli end-to-end girano ora contro il demone Go di produzione con il
  backend chunk (prima solo contro il vecchio script bash), timeout espliciti
  sui job Linux, strumenti E2E installati esplicitamente, sidecar `.sha256`
  per i binari del demone nelle release, e rifiuto dei tag senza sezione di
  changelog. Manuale e DEPLOYMENT aggiornati (comandi completi, procedura di
  release con firma integrata).

## 1.34.2 - 2026-12-15

Client 1.34.2, daemon 3.40.1 (unchanged).

- **GUI: niente più 1 GB e più di RAM dopo giorni di attività.** Senza un
  limite esplicito, il garbage collector di Go lascia crescere l'heap fino
  al doppio dei dati vivi e restituisce le pagine libere al sistema
  operativo con lentezza: una GUI aperta da più giorni arrivava a ~1,3 GB
  di RSS (picco 2,1 GB) pur avendo poche centinaia di MB di dati vivi. Ora
  il processo della GUI imposta un limite morbido di memoria
  (`debug.SetMemoryLimit`, 384 MiB): vicino al limite il GC lavora di più e
  restituisce memoria prima, ma le allocazioni oltre il limite riescono
  comunque — un picco legittimo (manifest completo, trasferimento grande)
  rallenta, non si blocca. Chi imposta `GOMEMLIMIT` nell'ambiente ha la
  precedenza sul valore predefinito.

## 1.34.1 - 2026-12-08

Client 1.34.1, daemon 3.40.1.

- **Log leggibili: la contesa e la rete non sono più errori.** Il lease NAS
  tenuto da un altro PC ("in coda") e i timeout di rete transitori finivano a
  livello ERROR anche se si risolvono da soli; ora sono WARN con backoff e la
  sincronizzazione continua. Lo stato "sincronizzazione in corso" non viene
  più scritto in `client.log` a ogni passaggio: resta nella finestra.
- **Prestazioni nel log solo quando servono.** Le righe `PERF` vengono scritte
  solo per i passaggi che superano mezzo secondo, e il motivo di una passata
  completa non è più vuoto (`motivo passata: ` senza dettaglio).
- **Link simbolici: si sa cosa non è stato salvato.** Il messaggio di percorso
  ignorato ora riporta la destinazione del link (`link simbolico ignorato (→ …)`).
- **Pulizia automatica all'avvio del client.** I lock di download rimasti da
  un trasferimento interrotto (più vecchi di 7 giorni e non tenuti da nessuno)
  e le copie `sync-state.sqlite3.pre-*` delle vecchie migrazioni (dopo 30
  giorni) vengono rimossi da soli: prima restavano per sempre.
- **Demone: niente cataste di binari.** Dopo un aggiornamento del demone
  restano al massimo due `nasbox-server.prev-*`; i più vecchi vengono rimossi.

## 1.34.0 - 2026-12-03

Client 1.34.0, daemon 3.40.0 (unchanged).

- **Notifiche desktop: un interruttore unico e subito visibile.** Prima solo il
  riepilogo di fine sincronizzazione aveva una sua opzione, nascosta in
  Impostazioni → Avanzate, mentre conflitti, blocchi, NAS irraggiungibile e
  aggiornamenti avvisavano sempre. Ora c'è "Notifiche desktop" nel clic destro
  sull'icona della tray (spuntata = attive) e in Impostazioni → Generale →
  Integrazione con il desktop: spegne o riaccende **tutti** i popup, lascia lo
  stato nella finestra e nella tray e viene salvata subito, senza altri passaggi.
  La preferenza `desktop_notifications` (default attive) viaggia anche
  nell'esportazione della configurazione. L'opzione di dettaglio "Notifica a
  fine sincronizzazione" resta in Avanzate e controlla solo il riepilogo sync.

## 1.33.6 - 2026-12-01

Client 1.33.6, daemon 3.40.0 (unchanged).

- **Fine del loop di export completi del manifest.** Un file "in attesa di un
  nuovo tentativo" che un passaggio completo non ritentava né puliva restava
  con l'orario del nuovo tentativo nel passato: il timer dei tentativi scattava
  subito dopo ogni passaggio e ogni tentativo era un passaggio completo con
  l'export intero del manifest (~11 MB ogni ~20 s, giorno e notte, anche col
  manifest fermo). Ora un passaggio completo riuscito dimentica le attese
  scadute che non hanno più un'azione collegata (se il problema c'è ancora,
  il passaggio successivo lo segnala di nuovo) e il timer dei tentativi non
  riparte mai prima di un minuto.

## 1.33.5 - 2026-11-30

Client 1.33.5, daemon 3.40.0 (unchanged).

- **I file di lock di LibreOffice non compaiono più come differenze.** Il
  controllo di integrità usava un elenco di esclusioni diverso da quello della
  sincronizzazione: i `.~lock.<documento>#` e gli altri file generati (LaTeX,
  build, cache) restavano "mancanti in locale" a ogni audit, anche se il client
  non li scarica di proposito. Ora sync, browser e audit leggono lo stesso
  elenco da `internal/excludes`; le voci già presenti nell'ultimo report
  vengono nascoste senza dover rilanciare l'audit.

## 1.33.4 - 2026-11-30

Client 1.33.4, daemon 3.40.0 (unchanged).

- **Deletes no longer stay STALE forever on legacy manifest rows.** Some old
  audit/adopt rows stored mtime in Unix seconds instead of nanoseconds. The
  client interpreted `1700000000` as nanoseconds, sent `mtime=1` as the delete
  precondition and the server correctly answered STALE on every pass. The
  manifest parser now normalizes plausible second values to nanoseconds.

## 1.33.3 - 2026-11-30

Client 1.33.3, daemon 3.40.0 (unchanged).

- **A one-time tombstone cleanup stays clean.** After `prune-tombstones --all`,
  the client records the cutoff in SQLite and ignores older tombstones still
  present in the server manifest. New deletions continue to propagate normally,
  but the NAS history no longer repopulates the just-cleaned database.

## 1.33.2 - 2026-11-30

Client 1.33.2, daemon 3.40.0 (unchanged).

- **Tombstone cleanup handles legacy rows with NULL `mtime_ns`.** A database
  written by older clients can have tombstones without a usable mtime; the
  cleanup now falls back to `synced_at` instead of failing with a SQL scan error.

## 1.33.1 - 2026-11-30

Client 1.33.1, daemon 3.40.0 (unchanged).

- **Fast sync again after the tombstone-adoption fix.** 1.33.0 correctly
  persisted adopted tombstones, but did it on every pass: ~77k unchanged rows
  were rewritten and `observe+plan` grew from 0.2 s to more than 7 minutes, so
  new files appeared to be ignored. An already-adopted tombstone is now skipped
  unless its causal version actually changed.
- **Tombstone retention:** new `tombstone_ttl_days` setting (default 180).
  Every daily maintenance removes tombstone rows whose path is absent locally,
  has no pending work and is older than the TTL. `nasbox-go prune-tombstones`
  applies the TTL on demand; `--all` performs an explicit one-time cleanup of
  every eligible tombstone.

## 1.33.0 - 2026-11-30

Client 1.33.0, daemon 3.40.0 (unchanged).

- **Portable client settings:** export every client setting to a versioned JSON
  bundle and import it on another PC from *Settings → General*. Imports are
  validated, the current `client.json` is backed up automatically, and private
  keys/passwords/runtime sync state are never included.
- **Product README:** clearer positioning, concrete use cases, safety and
  performance highlights, and a shorter path from download to first sync.

## 1.32.0 - 2026-11-30

Client 1.32.0, daemon 3.40.0. No manifest, journal o intent format change.

- **Sync safety:** pull-only clients no longer delete or rename files on the NAS; adopted files and tombstones now update the local baseline, preventing a later recreation from being deleted by mistake.
- **Path safety:** chunk download temporaries and resume sidecars refuse symlinks; pull renames validate both source and destination inside the local root.
- **Ghost and uploads:** `-ghost` rejects sync-engine commands, same-path uploads keep the original file, rsync publishes new staged files instead of reporting a false success, and explicit uploads use monotonic causal versions.
- **Manual downloads and restore:** single-file downloads keep the previous local copy, NAS version restore uses the negotiated backend, and failed restores attempt rollback.
- **Server reliability:** concurrent metrics counters are synchronized, retention uses the history suffix timestamp, and a missing share root fails closed before file-state or publish operations.
- **Recovery and updates:** the Go daemon updater verifies the running version and rolls back on failure; CLI and GUI now discover native Go daemon updates as well as legacy bash updates.
- **Retry and guards:** failed passes requeue consumed work, waiting files wake at their retry deadline, unexamined isolation batches stay visible, and incoming remote deletions honor the cumulative guard.
- **Web UI:** long upload names return an error instead of holding the global lease forever, partial TLS configuration is rejected, and share-link creation/revocation is fsynced.
- **Desktop usability:** Browse is asynchronous and ignores stale responses, settings save valid values immediately, ignored differences reset after a new audit, search retries use backoff, and Activity/Problems/delete confirmation behave consistently.
- **Compatibility and packaging:** newline filenames work in history/conflicts, cross-device restore has a copy fallback, leading/trailing spaces in filenames are preserved, README versions are current, and the `.deb` no longer requires rsync for the default chunks backend.

## 1.31.6 - 2026-11-30

Client 1.31.6, daemon 3.39.6 (unchanged).

- **The home really fits now, with a margin.** 1.31.5 was still about ten
  pixels too tall on a 1000x730 window, so the scrollbar stayed. Three more
  rows of slack were found without removing anything useful: the recent list
  shows five grouped rows (the "see all" link opens the full timeline), the
  NAS health line no longer repeats the uptime (it is on the NAS page, where
  the whole sample lives), and the tools caption shares its line with the
  three buttons instead of taking a row of its own. The worst case with
  counters and seven recent events is now ~554 px; the regression test pins it
  under 580.

## 1.31.5 - 2026-11-30

Client 1.31.5, daemon 3.39.6 (unchanged).

- **The whole Home fits without scrolling.** The page was ~710 px tall, so on
  a normal window the last cards were always cut and the scrollbar never went
  away. The seven-day balance, previously a card with a title, a note and four
  tall tiles, is now a single compact line (`↑ 2 caricati · ↓ 1 scaricati · …`),
  and the GitHub/Donate/Manual row left the Home: the sidebar and
  *Settings → Informazioni* already carry the same three links, so nothing is
  lost. Banner, counters, recent activity, NAS panel, bandwidth, seven-day line
  and the technical tools now fit together (≈590 px with the counters shown);
  a regression test pins the height, so the page cannot quietly grow again.

## 1.31.4 - 2026-11-30

Client 1.31.4 (unchanged binary, version bumped to ship with the daemon), daemon 3.39.6.

- **Daemon: uploading into a folder that does not exist yet works.** Before
  accepting a file the client asks the NAS for the current state of the paths
  (`--file-states-current`), which also verifies no ancestor directory is a
  symlink. A *missing* ancestor was treated like a symlink ("unsafe"), so the
  whole request failed with exit 1 and the client reported "stato NAS non
  leggibile": `nasbox-go upload file nuova-cartella/file` never worked, and the
  new folder had to be created by hand first. A missing ancestor is now just
  "nothing below exists yet" and the path comes back ABSENT; a symlinked
  ancestor is still refused. Seen while staging the manual client update for
  122.

## 1.31.3 - 2026-11-30

Client 1.31.3, daemon 3.39.5 (unchanged).

- **The client artifact is streamed, not read into a 30 s timeout.** The
  updater downloaded the new binary with the same helper used for the small
  manifest, which kills the ssh process after 30 seconds: on the laptop behind
  the bastion a 31 MB artifact takes ~47 s, so `update-install` failed with
  `ssh: signal: killed` while the same release installed fine on the LAN.
  `StreamRemoteFile` now copies the artifact straight to disk with a 30 minute
  budget (verified end to end at 0.7 MB/s over the bastion); the memory buffer
  is gone too.

## 1.31.2 - 2026-11-30

Client 1.31.2, daemon 3.39.5 (unchanged).

- **Files being downloaded no longer look like user files.** While a large
  transfer runs, the client stages `.<name>.nasbox-chunks` (plus its `.resume`
  sidecar) in the destination folder; the rsync backend does the same with
  `.<name>.nasbox-restore`, and the health check writes `.nasbox-write-probe`.
  A scan that happened in that window took them for new local files, tried to
  upload them, was refused by the NAS (those names are never manifest content)
  and kept the refusal in the retry queue: *Activity* showed "non sono
  riuscito a caricare …nasbox-chunks — riprovo a breve" every few minutes
  (seen on a 31 MB upload). They are now excluded as internal, so the queue
  clears and the retries stop.

## 1.31.1 - 2026-11-30

Client 1.31.1, daemon 3.39.5 (unchanged).

- **A new update signing key, kept on the NAS.** The release key used up to
  1.31.0 was lost together with its private half, so no manifest could be
  signed any more: 1.31.0 was published but never reachable as an update. The
  NAS now holds a new Ed25519 key in `/volume1/Varie/nasbox-signing/` (outside
  the synced share), together with `nasbox-sign-manifest`, a small prebuilt
  signer for its ARM CPU: the machine that is always on signs every release,
  with no dependency on Python's `cryptography` (not installed on DSM) or on a
  PC being awake. The client embeds a *list* of trusted public keys so the next
  rotation can overlap instead of stranding every machine again.
- **This release must be installed by hand, once.** Clients up to 1.31.0 trust
  only the lost key and cannot verify a manifest signed with the new one, so
  the automatic update cannot reach them. After 1.31.1 is in place on a PC,
  every later release updates normally.

## 1.31.0 - 2026-11-30

Client 1.31.0, daemon 3.39.5 (unchanged).

- **Quick exclusion profiles are back.** The Python client let you add a bundle
  of typical exclusions (LaTeX, development, Office, system) with one click; the
  Go client had dropped the buttons and kept the patterns hardcoded. Settings
  now offers the four profiles again, with the exact patterns shown before you
  add them and written into the editable list, so you can remove them one by
  one before saving. Patterns the client already applies on every PC are
  reported as "already active" instead of being duplicated: the list only ever
  shows what you actually control, and the "always excluded" rules are listed in
  full on the same page. The bundles gained what was still missing: Office
  `*.tmp`, `~WRL*`, `~WRD*`; development `.npm`, `.yarn`, `.pnpm-store`,
  `.cargo`, `obj`, `coverage`, `*.tsbuildinfo`; system `.directory`,
  `.Spotlight-V100`, `.Trashes`, `lost+found`; LaTeX `*.synctex`.
- **`*.log` and `*.out` are no longer excluded everywhere.** Treating every log
  as LaTeX output meant real application logs stopped syncing with no visible
  reason. A `.log`/`.out` is now skipped only when its own document sits beside
  it (`report.log` next to `report.tex` or `report.ltx`); everywhere else those
  files sync normally. The check guards the scan, the plan and the remote
  manifest alike, so a skipped file can never be mistaken for a local deletion.
  The LaTeX profile is still available for those who want the blunt rule
  everywhere.

## 1.30.2 - 2026-11-30

Client 1.30.2, daemon 3.39.5 (unchanged).

- **Sync and the GUI use the bastion.** `New()` always built the client on the
  LAN address and ignored `nas_wan`/`jump_host`, so the sync engine, the desktop
  app and almost every CLI command never passed through `ProxyJump` even though
  plain ssh worked. The route is now resolved exactly like `doctor` does, and
  the engine re-probes it every 30 seconds: moving the laptop from the home LAN
  to the bastion (or back) recovers without restarting the client. Multiplexing
  also keeps a distinct `ControlMaster` path per route so a stale direct master
  is never reused behind the bastion.

## 1.30.1 - 2026-11-29

Client 1.30.1, daemon 3.39.5 (unchanged).

- **Ctrl+K is easier to reach.** The palette is now also in the header as a
  magnifier button, and the same shortcuts are registered on the canvas as a
  fallback: the main menu remains the primary path (it also works while a text
  field has the focus), but Ctrl+K, Ctrl+S, Ctrl+P, Ctrl+F, Ctrl+L, F5 and
  Ctrl+1..5 no longer depend on a single dispatch path.

## 1.30.0 - 2026-11-29

Client 1.30.0, daemon 3.39.5 (unchanged).

- **Ctrl+K: one field for everything.** A new command palette opens over the
  current page, with the cursor already in the field: type a few letters of a
  file, a folder or an action and press Enter. It lists the everyday verbs
  (sync, pause, open folder, upload, audit, add an external folder, check for
  updates) and the sections, plus the files tracked on this PC when the query
  is not empty and the recent files when it is. It reuses the local search
  index, so it never waits for the NAS. The palette is also in the *View* menu,
  so it works while a text field has the focus.

## 1.29.2 - 2026-11-29

Client 1.29.2, daemon 3.39.5 (unchanged).

- **A way out of the Differences list.** A report with dozens of files used to
  offer only one dialog per row. The tab now has **Resolve all**: sync now and
  let NASBox decide file by file, upload every listed file to the NAS, download
  every NAS copy, or ignore the report until the next audit. Each choice shows
  the count and asks for confirmation before touching anything.
- The audit now shows its progress ("1.250 of 4.213") and cannot be started
  twice from the same window; a stale report is labelled as such in the
  explanation as well as in the summary.
- A bulk download retires only the entries that actually succeeded; failed ones
  stay in the list.

## 1.29.1 - 2026-11-29

Client 1.29.1, daemon 3.39.5 (unchanged).

- **The Differences tab now explains itself and lets you act.** The raw audit
  report used to list codes like `content_mismatch` with no explanation and no
  action. It now hides internal paths that today's audit excludes (`.git`, the
  update channels, the trash, the user's own exclude patterns) and counts them
  separately, shows the report date and warns when it is stale, translates the
  two codes into a sentence, and opens a detail dialog per file with **Verify
  now**, **Download from the NAS**, **Upload to the NAS**, **Open folder** and
  **Ignore**. "Verify now" recomputes the local digest and compares it with the
  NAS one, so an old report resolves without repeating the whole audit.
- The "What needs you" row for audit differences now carries the report date
  and a **Run again** action next to **See**.

## 1.29.0 - 2026-11-29

Client 1.29.0, daemon 3.39.5 (unchanged).

- **The status tells the truth.** The home banner and the sidebar can no longer
  say "all synced" while conflicts, held deletions, waiting files or audit
  differences are open. A new **What needs you** card lists them with the action
  that resolves each one, and the hero turns yellow until the list is empty. The
  error banner opens the decision (home) or the everyday timeline, never the raw
  technical log by default.
- **Every area and every settings tab is always reachable.** "More tools" now
  only changes the density of the home (counters and technical actions): it no
  longer hides Activity, NAS and three settings tabs, and internal links no
  longer switch the mode behind the user's back. The toggle is labelled with
  what it will do.
- **Shortcuts work while typing.** They moved from canvas shortcuts to the main
  menu (File / View / Help), which Fyne checks before the focused widget:
  Ctrl+S, Ctrl+P, Ctrl+F, Ctrl+L, Ctrl+1..5 and F5 used to die after a click in
  the search box. The menu also makes them discoverable.
- **Safety actions are no longer hidden.** "Confirm deletions" is on the home,
  "Cancel" appears in the header while a transfer runs, and the banner offers
  "Resume" while paused.
- **Keyboard and focus.** Sidebar items and clickable cards are reachable with
  Tab, activate with Enter/Space and draw a focus ring.
- **Mirror outcome visible.** The list and the summary show the last sync and
  the error of the last pass, refreshed every 30 seconds; adding a mirror opens
  a folder picker and runs the same validation as the engine.
- **Activity filters.** The timeline has Everything / Transfers / Waiting /
  Problems, and the waiting badge disappears when the queue empties.
- **Uploads.** Drag files onto the NAS browser, or use the upload dialog:
  multiple files share one code path and one notice.
- **A translation can no longer change behaviour.** The history filter compares
  a value instead of the translated label, `i18n.Language` is atomic, the
  catalogue is checked against every `tr()` key and the inline `lt()` count
  cannot grow.
- The banner reason is no longer truncated, the muted text reaches AA contrast,
  and the render tests run in CI instead of being skipped.

## 1.28.9 / 3.39.5 - 2026-11-29

Client 1.28.9, daemon 3.39.5. No manifest, journal or intent format change:
clients 1.28.8 keep working with the new daemon.

- **Mirror passes no longer wake the engine file by file.** Mirror
  destinations live inside the watched NASBox folder, so every file rsync
  copied used to start a sync pass even after 1.28.8 removed the
  `--delay-updates` temp files. The watcher now ignores a destination exactly
  while rsync writes it (`mirror.EventWhileMirroring`) and the runner rescans
  in the same pass only the destinations that actually changed. A pass that
  fails halfway also rescans its destination, so the files copied before the
  error are not invisible until the next full pull.
- **One mirror pass at a time.** The GUI "sync now" and the scheduled pass
  could run rsync on the same destination at the same time; `SyncAllChanged` is
  now serialised.
- `.~tmp~` (rsync's `--delay-updates` temporary directory, left inside
  destinations by older clients) is treated as an internal folder everywhere,
  like `.sync-partial`: never mirrored, never uploaded, never browsed.
- Added regression tests for the watcher fence, the destinations reported by a
  pass (including a failed one) and for the planner rule that an unknown local
  path still loses to a NAS tombstone.

## 1.28.8 - 2026-11-29

Client 1.28.8, daemon 3.39.4 (unchanged).

- **Mirror without watcher storms**: the local mirror no longer uses rsync's
  `--delay-updates`, which created hidden temporary files inside the watched
  NASBox folder. Each temp create/rename restarted a sync pass; now files are
  written once with their final names (interrupted copies still use the
  excluded `.sync-partial` directory) and the 2-second debounce can coalesce
  the events into one pass.

## 1.28.7 - 2026-11-29

Client 1.28.7, daemon 3.39.4 (unchanged).

- **Fixed a CPU-heavy sync loop with one-way mirrors.** The planner discarded
  known tombstone baselines (entries with no digest), so a file recreated by a
  mirror inside the NASBox folder was treated as "unknown local history" and
  deleted again instead of being uploaded. The mirror copied it back, the client
  deleted it again, once per pass, keeping the GUI busy at tens of percent CPU.
  Tombstone baselines are now passed to the planner, so a local recreation is
  uploaded and the NAS tombstone is replaced. Added a regression test.

## 1.28.6 - 2026-11-29

Client 1.28.6, daemon 3.39.4 (unchanged).

- **Dona button** inspired by NotePadPQ: in the sidebar, on the home page and
  in the Informazioni tab → opens the project's PayPal page.
- **Link to the GitHub project** below the version number in the sidebar, plus
  quick links (GitHub, Dona, Manuale) on the home page.
- **Better use of empty space in Status:** when "Strumenti avanzati" is closed,
  the home shows a summary of files moved in the last 7 days (uploaded,
  downloaded, deleted, conflicts) computed from local events, with no
  additional requests to the NAS.
- New tests for external links (HTTPS only, injectable hooks), for summary
  counts and for parity between digest read from the SQLite index and from the
  manifest rendered on the server.

## 1.28.5 / 3.39.4 - 2026-11-29

Client 1.28.5, daemon 3.39.4.

- **Automatic SQLite DB maintenance:** `PRAGMA optimize` once a day and
  `VACUUM` only when the `freelist` exceeds ~8 MB and 20% of the file, at most
  every 30 days. On the daemon `VACUUM` runs only in the nightly scrub window
  and with `nice=10`; on clients it fires on client startup, with two stamp
  files that make the check cheap.
- Free DB pages are anyway reused by SQLite: `VACUUM` only returns space to the
  filesystem, it does not prevent growth.

## 3.39.3 - 2026-11-29

Daemon 3.39.3, client 1.28.4 (unchanged).

- **Faster `--file-states-current`:** SQLite queries are grouped
  (`WHERE path IN (...)` instead of one per file), directories without symlinks
  are checked
  once per batch and hashing uses the already configured parallel pool
  (`FILE_STATES_PARALLELISM`, 256 KB buffers).
- **Chunk upload without double hashing:** the digest arrives already verified
  by the client, `PutWithDigest` now reuses it and saves one hash and one stat
  per chunk; `--chunk-has` already does a single stat per digest.
- **Chunk GC reads live digests directly from SQLite** with a new index on
  `entry(digest)`, instead of building ~98k manifest rows to discard.
- **Publish: a single hash per file** (computed during assembly instead of
  rereading the just-written file) and a single directory `fsync` per prefix in
  batches. Durability is unchanged.
- I/O buffers from 4–32 KB raised to 256 KB in chunk and publish paths.

## 3.39.2 - 2026-11-29

Daemon 3.39.2, client 1.28.4 (unchanged).

- **Maintenance finally in the nightly window:** the first pass after startup
  is aligned with `CHUNK_SCRUB_HOUR`, then the 12 h interval applies. With an
  08:19 startup the passes fell at 08:19 and 20:19 and chunk GC, fsck and quota
  never ran.
- **Manifest rendered once per pass** instead of two or three times (orphan,
  phantom and chunk digest audits): fewer journal locks and ~11 MB fewer
  strings per pass. The drift audit now has its own daily stamp.
- **`--chunk-has` with a single `stat` per digest** instead of two, and
  **`--print-config` computes capabilities only once** (~14 fewer forks).
- **Web UI:** `/api/metrics` uses a shared 3-second snapshot and `statfs`
  instead of forking `df` on every request (the Status tab calls it every 5 s).
- **Fixes:** `chunk-ingest` no longer records digests of a truncated file on a
  read error; `fsck --repair` no longer removes a corrupt chunk if it is still
  referenced by a snapshot; `LOG_RETENTION_DAYS` finally removes old rotated
  logs.

## 1.28.4 - 2026-11-29

Client 1.28.4, server 3.39.1 (unchanged).

- **More compact banner:** removed the "Cosa fare ora" row from the top tab
  (the hint stays in the button tooltip) and reduced vertical padding. With
  "Strumenti avanzati" open, the Status page no longer forces scrolling on a
  760 px tall window.
- The banner keeps the same size in all states even in narrow windows: the
  reason is truncated with "…" on the second line instead of widening the box
  from "Tutto sincronizzato" to "Controllo in corso".

## 1.28.3 - 2026-11-29

Client 1.28.3, server 3.39.1 (unchanged).

- **Fixed-size banner:** switching from "Tutto sincronizzato" to "Controllo
  in corso" no longer changes the tab's height (or width). Space for the hint
  row and the button remains reserved in every state, so the tabs below no
  longer shift under the cursor.
- **NAS status on the front page:** the "Il tuo NAS" tab now shows CPU, RAM,
  uptime and load assessment in addition to disk space and devices. Data comes
  from the already active metrics polling (30 s while the window is open): no
  additional SSH requests and no extra load on the NAS.
- **"Differenze trovate" opens the list:** the box in Status now leads to the
  new **Differenze** tab in File, with paths and reasons from the last full
  audit and a button to start a new one, instead of integrity settings.

## 1.28.2 - 2026-11-28

Client 1.28.2, server 3.39.1 (unchanged).

- **Search comes to Sfoglia NAS:** via the "Cerca" item in the top bar and the
  "Cerca" tab in File. The search field is now at the top of Sfoglia NAS: as
  you type, results replace the open folder with their actions (Apri, Mostra
  cartella, Versioni, Copia percorso); clearing the field brings back
  breadcrumbs and folder commands. Ctrl+F moves the cursor to the field from
  any screen. File keeps three tabs: Sfoglia NAS, Conflitti, Storico /
  Cestino.
- More readable status columns in Sfoglia NAS ("Solo sul NAS · 5,0 KB" is no
  longer truncated).

## 1.28.1 - 2026-11-28

Client 1.28.1, server 3.39.1 (unchanged).

- **Even simpler Attività:** gone are the four filters (Tutto, File, Problemi,
  Tecnici), the item counter and the duplicated status line. A single list
  remains: files that moved, user actions and — pinned to the top — waiting
  files and deletions to decide. "Riprova ora" appears in the bar only when
  something is really waiting; the technical log opens with a single "Tecnici"
  command and returns with "Attività".
- Search remains a single one, on the bar row, and filters what you are looking
  at (normal list or technical log).

## 1.28.0 - 2026-11-28

Client 1.28.0, server 3.39.1 (unchanged). No format changes to manifest, journal
and intent: clients 1.27.0 keep working.

- **Attività in a single panel:** the four tabs Recenti, Trasferimenti, In
  attesa and Log showed the same event stream (the same summary line appeared
  in three tabs) and only Trasferimenti reported file names. There is now a
  single timeline with filters **Tutto**, **File**, **Problemi** and
  **Tecnici**: rows show `nome — cartella`, waiting files stay on top with the
  "Riprova ora" button and search filters within any filter.
  Old destinations (banner, Ctrl+L, "Vedi elenco") select the corresponding
  filter.
- **No more zero summaries:** a sync pass that moves no files no longer produces
  the line "Ultime 24h: ↑ 0 caricamenti · ↓ 0 download…", which during a burst
  appeared every 1-2 seconds. Lines for passes with transfers now say
  "Sincronizzato:" and report the real numbers for that pass; the "Ultime 24h"
  wording was wrong because the counters were those of the single pass.
- **Clearer summary notification:** "{N} file sincronizzati: ↑ … ↓ …" instead of
  "5 sincronizzazioni: …", where 5 was the number of grouped internal passes and
  was read as a file count.
- The Log button in the deletion preview opens the Tecnici filter (previously it
  opened In attesa).

## 3.39.1 - 2026-11-27

Server 3.39.1 (client 1.27.0 unchanged).

- **`--self-check --quick`:** skips the journal check, the only one that opens
  the SQLite index and thus touches the disk. It is for the frequent watchdog:
  a full `--self-check` every few minutes prevented hard disks from
  hibernating. Measured on an idle system: daemon with 0 bytes read or written
  in 90 seconds, no lease heartbeat (it exists only during a transfer).
- `tools/nasbox-watchdog.sh` uses `--quick` on every run and the full check once
  a day (`state/self-check-full.stamp` stamp). Recommended interval: every 30
  minutes.

## 1.27.0 / 3.39.0 - 2026-11-27

Client 1.27.0, server 3.39.0. No format changes to manifest, journal and intent:
clients 1.26.0 keep working with the new server.

- **Lease that does not stay stuck:** the client sends an `ACTIVITY_V1` frame
  every 30 seconds while holding the lease; the server records the PID and last
  beat in `state/lease-holder.json` and, with `SYNC_LOCK_MAX_AGE_MINUTES > 0`,
  terminates a `--transfer-wait` left without heartbeat beyond the threshold
  (0 = disabled). Before terminating it verifies that the PID is still a
  `nasbox-server
  --transfer-wait`, so a reused PID does no harm. Clients that do not send
  heartbeats are never interrupted.
- **`--self-check`:** a per-item check (`CHECK_DAEMON`, `CHECK_JOURNAL`,
  `CHECK_LAST_RUN`, `CHECK_DISK_*`, `CHECK_CHUNK_QUOTA`, `CHECK_LEASE`,
  `CHECK_TEMP_DIRS`) with a non-zero exit code if something is wrong, designed
  for an external watchdog. Added `tools/nasbox-watchdog.sh` for DSM scheduled
  tasks (restarts a stopped daemon).
- **Web UI/API access log** in `state/access.log`: one line per request (date,
  IP, method, path, status, bytes, duration, user), with size-based rotation
  (`ACCESS_LOG_MAX_BYTES`, default 5 MB, `ACCESS_LOG_KEEP` default 3).
  `/s/<token>` tokens become `/s/[token]` and the query string is not written.
  `--status` shows the current size.
- **Verified restore:** `--chunk-restore` recomputes the SHA-256 of the
  reassembled file and, if it does not match the snapshot, deletes the result
  and fails instead of leaving a wrong file on disk.
- **Faster manifest export:** a single buffered 256 KB write instead of one
  `Println` per line (~100k lines in a full manifest) and no render cache
  rewrite when the revision is already cached.
- **Complete temp cleanup:** `.manifest-delta.<pid>.<rand>` directories and
  quarantined SQLite copies are also removed, after `STATE_TEMP_MAX_AGE_HOURS`
  and only if the PID is no longer alive. 44 MB of orphaned deltas were left on
  the NAS.
- **Transparent lease status:** `--status` and `--print-config` report
  `SYNC_LOCK_IDLE_SECONDS`, `SYNC_LOCK_STALE`, `SYNC_LOCK_HEARTBEAT` and the real
  threshold; the Status page exposes `LEASE_*` and `ACCESS_LOG_BYTES`.
- `--web` limits headers to 16 KB; shared links also send
  `X-Frame-Options: DENY`.

## 1.26.0 - 2026-11-27

Client 1.26.0, server 3.38.0 (unchanged).

- **Signed updates:** the `manifest-go.json` manifest has a detached Ed25519
  signature in `manifest-go.json.sig`; the client verifies the signature before
  accepting version, artifact or hash. The private key stays off the NAS; only
  the public key is embedded in the client. A manifest without a signature, with
  a wrong signature or modified is rejected.
- **Clearer file count:** `doctor` separates active baselines, tombstones and
  locally observed files. Legacy rows representing folders with a trailing
  slash are removed when state is opened; the “tracked” count is no longer
  confused with a number of live files.
- Added `tools/sign_update_manifest.py` to sign the manifest with the offline
  private key.

## 1.25.0 / 3.38.0 - 2026-11-27

Client 1.25.0 and server 3.38.0.

- **Durable recovery for delete, rename and restore:** each operation writes a
  persistent intent before the disk move; if the process stops, the next lease
  completes the journal or cancels the operation idempotently. The state is
  visible in `doctor`, in the check screen and in the web UI Status page
  (`RECOVERY_PENDING`); ambiguous states fail closed and require intervention.
- **Diagnostics aligned with the real backend:** the check screen and `doctor`
  show the effective backend (`chunks` or `rsync`); local and NAS rsync are
  checked only when that backend uses them; change detection reports the
  `fsnotify` watcher status instead of looking for `inotifywait`. README and
  installer no longer ask for `inotify-tools`.
- **Per-file status in the NAS browser:** each file shows Sincronizzato, In
  caricamento, In scaricamento, Conflitto, Solo sul NAS or Non sincronizzato,
  with an explanation in the selection bar. The status is indicative (presence
  and size); conflict and transfer in progress take priority. Versioni for
  restore and Annulla for stopping the batch remain available.
- **Web UI: delete, rename and create folders:** from the File page you can
  delete files and folders (moved to the NAS trash, with confirmation and file
  count), rename files and folders without overwriting, and create a new
  folder. Operations use the same lease, journal and trash as the desktop
  client; they require `WEB_PASSWORD`, the anti-CSRF header and the safe path
  already used by browse/upload. An empty folder created via the web appears on
  other PCs once it contains at least one file.

## 1.24.0 - 2026-11-27

Client 1.24.0 and server 3.37.0 (unchanged).

- **Full details in the «Versioni» dialog:** selecting a version now shows a
  panel with the file path, full date and time (seconds and offset),
  human-readable size and exact bytes, where the copy is stored (this PC or
  NAS), the copy's path in history and the version identifier. List rows also
  show timestamps with seconds and exact size.
- **Correct version dates:** the dialog parser accepted only a literal
  `-000000Z`, so recent versions (with microseconds) had no date and were
  sorted incorrectly. It now uses the same parser as history.

## 1.23.0 / 3.37.0 - 2026-11-26

Client 1.23.0 and server 3.37.0.

- **Manifest delta for old cursors too:** the SQLite index keeps serving
  per-row deltas to recent clients; for others the server keeps a full render
  cache per revision and returns only changed lines (with `REMOVED=`) instead of
  the 11 MB export. The snapshot stays byte-identical to the historical
  renderer's; if there is no cache, `FALLBACK_FULL=1` still kicks in.
- **The manifest cursor survives client restart** (`last_manifest_revision`,
  tied to `repository_id`): after a restart there is no need to download the
  whole manifest.
- **NAS-side statistics:** `--metrics` and `/api/metrics` expose server-side
  phase timings, `--chunk-has` hit rate and bytes saved, delta bytes served and
  fallbacks, lease wait/duration per device, result of the last chunk fsck.
  Counters are on disk, so visible even from short-lived SSH commands.
- **Web UI: Status page** with lock, queue, deduplication, manifest, per-device
  lock, integrity and phase timings (no external library).
- **Chunk store quota** (`CHUNK_MAX_MB`) with removal of older unreferenced
  chunks: it never touches live or snapshot chunks and, if the quota cannot be
  reached, reports `chunk_quota_blocked` instead of deleting data.
- **Maintenance in a nightly window** (`CHUNK_SCRUB_HOUR`,
  `CHUNK_SCRUB_WINDOW_HOURS`) and run at low CPU priority (`CHUNK_SCRUB_NICE`):
  GC and fsck no longer run at any time.
- New declared capabilities: `chunk_quota_v1`, `chunk_scrub_v1`,
  `server_metrics_v1`. The lease remains global for mutations: splitting it per
  prefix would require separate journal, revision and tx-intent and has not
  been done.

## 1.22.0 - 2026-11-26

Client 1.22.0 and server 3.36.0 (unchanged).

- **Browsing mode (`-ghost`):** `nasbox -ghost gui` (or `"mode": "ghost"` in
  `client.json`) starts a client that **syncs nothing**: no watcher, no change
  feed, no periodic passes and no automatic uploads. The GUI opens directly on
  *File › Sfoglia NAS* and hides sync-related sections.
- **Browse any folder on the NAS:** new «Vai a cartella» field to open a shared
  subtree directly, without touching sync folders. Also works from the command
  line with `nasbox browse [percorso]`.
- **On-demand upload:** *Carica* button in Sfoglia NAS and command
  `nasbox upload <file> [percorso-remoto]`. New files are published with the
  usual journal;
  existing ones are replaced with a precondition and keep the previous version
  in the NAS trash.
- **Folder downloads with both backends:** `nasbox download <percorso>` (alias
  of `browse-download`) and the «Scarica cartella» button walk the tree
  client-side, so they work with the chunk backend too.
- The default mode remains `normal`: an existing client does not change
  behavior.

## 1.21.3 - 2026-11-26

Client 1.21.3 and server 3.36.0.

- **«Scarica selezionato» no longer looks like a dead button:** if the file is
  already on the PC with the same size and date as the NAS it is not downloaded
  again (previously a 90 MB PDF was copied in full and nothing changed); the
  outcome appears in the File tab label and in a window, even on error. A file
  not yet present is transferred as before, but now progress is visible in the
  Trasferimenti tab: manual transfers had no observers, so they stayed silent
  until the end.
- Only one manual download at a time: a second click does not launch a parallel
  rsync but warns that one is already in progress.

## 1.21.2 - 2026-11-26

Client 1.21.2 and server 3.36.0.

- **The window no longer flickers when syncing a file:** a single upload caused
  several closely spaced passes and the banner switched from «in corso» to
  «sincronizzato» each time. «sincronizzato» now waits 1.2 seconds and is
  canceled if another pass starts immediately; an identical state does not
  redraw the banner; the transfer tab appears only if it lasts more than 0.6
  seconds (previously it moved the whole screen up and down); the tray icon is
  not reset if it is already correct.

## 1.21.1 - 2026-11-26

Client 1.21.1 and server 3.36.0.

- Removed an obsolete copy of the daemon script
  (`sync-daemon-server-3.8.2.sh`).
- The Windows build (experimental) in CI has a 20-minute limit: if the runner is
  slow it no longer blocks the release.

## 1.21.0 - 2026-11-26

Client 1.21.0 and server 3.36.0.

Cleanup:
- **Removed the Python/PyQt6 client** (long retired) with its build and
  publishing tools: ~37,000 fewer lines. The last version remains in the Git
  tag `python-legacy-final`. `client-go/install.sh --migrate` remains for those
  moving to the Go client; configuration and state keep the same format.
- **Clearer CI:** the `Tests` workflow now also runs Go vet and tests on every
  push (previously only on tags) plus the script-based daemon tests; the
  `Package` workflow no longer has the Python job.
- `CONTRIBUTING.md` rewritten in English; `server/install.sh` no longer points
  to a nonexistent installer.

## 1.20.1 - 2026-11-26

Client 1.20.1 and server 3.36.0.

Documentation:
- **README and manual rewritten in English:** the README is a guide for NASBox
  users (what it does, quick start, everyday use, security) and `MANUAL.md`
  replaces the old manual, which still described the retired Python client.
- **Internal documentation made private:** operational notes, roadmap, backlog,
  parity with the Python client, design notes and release procedure are no
  longer in the repository (they remain in developers' private copies). They
  remain in the Git history of previous commits.
- **Releases include the NAS daemon** (`nasbox-server-linux-arm64` and
  `-amd64`) and `server.conf.example`, with installation instructions in the
  manual.

## 1.20.0 - 2026-11-26

Client 1.20.0 and server 3.36.0.

- **More compact tray** (from ~27 to ~15 items): last 3 files without
  duplicates, pause «1 ora» and «fino a domani» (other durations under «Altre
  pause…»), a single toggle for the speed limit (checked = limited; remembers
  the last chosen limit) plus «Altri limiti…», «Conflitti» only when there are
  any, and removed «Cerca un file…» and «Controlla aggiornamenti» (they remain in
  the window).

## 1.19.1 - 2026-11-26

Client 1.19.1 and server 3.36.0.

## 1.19.0 - 2026-11-26

Client 1.19.0 and server 3.36.0.

Windows (experimental, **not yet tested on a Windows PC**):
- **The client now builds for Windows:** new `filelock` (flock on Unix,
  `LockFileEx` on Windows) and `osx` packages (open files/folders, detached
  process, free space, restart), file and volume identity with per-system
  versions. No behavior change on Linux.
- The GitHub release attaches `nasbox-go-X-windows-amd64-sperimentale.exe` if
  the build on a Windows runner succeeds; if it fails, the Linux release is
  unaffected.
- Known limitations on Windows: no automatic update (install manually), local
  state in `~/.config/sync-daemon`, transport only via chunk backend over `ssh`
  (Windows OpenSSH has no ControlMaster, so slower), file cache without
  inode/ctime.

## 1.18.1 - 2026-11-26

Client 1.18.1 and server 3.36.0.

- **Stable GUI tests on CI:** background loading of the folder tree (selective
  sync) raced with test redraws; in tests it no longer starts (unchanged in the
  app). Release 1.18.0 had failed on GitHub for this reason: daemon 3.36.0 and
  the channel were already updated, the GitHub release arrives with 1.18.1.
- `tools/release_all.sh` stops the delivery if the GitHub workflow fails.

## 1.18.0 - 2026-11-26

Client 1.18.0 and server 3.36.0.

Web UI:
- **Share links:** from the «Condividi» button on a file you create a link (1,
  7, 30 days or no expiry) downloadable by anyone without a password, and
  «Link condivisi» lists, copies and revokes them. Random 192-bit token in
  `state/share-links.json` (0600); the file is always served as an attachment,
  never inline; 404 for unknown tokens and 429 after 5 failed attempts; a file
  replaced by a symlink is never served. Real files only (not folders, not
  internal paths). Creating, listing and revoking require `WEB_PASSWORD`.
  `WEB_PUBLIC_URL` sets the address written in links (proxy or DNS name).

## 1.17.0 - 2026-11-26

Client 1.17.0 and server 3.35.0.

Interface:
- **Settings in simple view:** only Generale, Cartelle e mirror, Informazioni.
  Sicurezza, Integrità and Avanzate appear with «Strumenti avanzati». Internal
  links to hidden tabs reveal them automatically.

Daemon (server):
- **Consistency checks in the Go daemon too:** `--audit-orphans [--list]`,
  `--audit-adopt [--dry-run]`, `--audit-phantoms [--forget] [--dry-run]` and
  `--journal-forget` no longer existed after the switch from the bash script.
  Adopted orphans have exact nanosecond mtime (bash saved it in seconds and
  `--file-states` reread it on every check); hashing is parallel according to
  NAS cores; a file changed while being read is not adopted.
- **More complete nightly maintenance** (`--run-once`): chunk GC, weekly
  integrity check (`CHUNK_FSCK_DAYS`), daily backup of journal and manifest in
  `state/backup` (`STATE_BACKUP_KEEP`) and manifest/disk misalignment check
  (`AUDIT_AUTO=report|adopt|off`). Phantom rows are never forgotten on their
  own. Results go to `events.jsonl`.
- **Notifications** (`NOTIFY_URL`, ntfy-compatible): disk over threshold, chunk
  problems, inconsistent manifest and disk. Counts only, never file names; one
  message per type every `NOTIFY_MIN_HOURS`.
- The bash script accepts the new `server.conf` keys.

## 1.16.0 - 2026-11-26

Client 1.16.0 and server 3.34.0.

Web UI and tray:
- **Read-and-upload Web UI** (server): single page, light/dark, phone-friendly.
  Browse folders, search by name, preview images, PDFs, audio, video and text,
  download files and previous versions, upload by drag & drop. An upload goes
  through transactional publish under the same lease as PCs (device `web`): it
  ends up in the journal and manifest, thus reaching other PCs, and never
  overwrites an existing file (`nota (1).txt`). Security: without `WEB_PASSWORD`
  it is read-only and `--web` refuses to listen outside loopback; writes require
  a password, the `X-NASBox-Web` header and a consistent Origin (anti-CSRF);
  lockout after 5 wrong passwords; user HTML/SVG is never shown inline; TLS with
  `WEB_TLS_CERT`/`WEB_TLS_KEY`. Keys in `server/server.conf.example`.
- **Tray:** «File recenti» and «Pausa» were empty on XFCE (and other desktops)
  because they used submenus. The menu is now flat, showing the last 5 files,
  the pauses (15 min, 1 ora, 4 ore, fino a domani, finché non riprendo) and
  «Riprendi». It is rebuilt only when something changes, at most every 2
  seconds.
- **Bandwidth limit** at hand: «Velocità massima» item in the tray (with a check
  on the active limit) and in Home (Illimitata, 256 KB/s … 10 MB/s, custom
  value). Applies to uploads and downloads and takes effect immediately; the
  three separate fields remain in advanced settings.

Simpler interface (feedback: «la GUI è complessa, un utente si perde»):
- **Simple view by default:** sidebar with Stato, File, Impostazioni. Attività
  (queue, log) and NAS (monitor, devices, storage) are under «Strumenti
  avanzati» (`ui_advanced`); internal links show them automatically.
- **Essential Home:** banner, recent activity, NAS space. Counters and technical
  tools only in advanced; no more redundant «cosa fare ora» when everything is
  synced.
- **File › Sfoglia** on two rows (navigation and actions on the selection),
  without a duplicate path or a «Percorso remoto» field; one-click «Scarica
  cartella».
- Jargon-free labels (Audit → Verifica, «Differenze audit» → «Differenze
  trovate»).

Roadmap phase 0 (`roadmap-claude.md`):
- **Bulk deletion confirmation really unlocks the folder guard:** `confirm-delete`
  (CLI and GUI button) applied only to the cumulative guard; it now applies to
  the "cartella" guard as well and to the local deletion limit
  (`max_delete_files`). Missing sentinels remain a hard block, because they
  usually indicate an unmounted disk.
- **Chunk garbage collection** (server): `--chunk-gc [--dry-run]
  [--grace-hours N]` removes chunks and meta-files unreachable from a live
  manifest or snapshot, with a 24-hour grace period; it deletes nothing if a
  snapshot is unreadable. `--chunk-has` updates the date of reused chunks, so GC
  does not collect them between the request and publish.
- **`--chunk-fsck [--repair]`** (server): rereads every chunk and verifies its
  SHA-256, checks meta-files and snapshots; with `--repair` it removes only what
  is reconstructible (never snapshots). Exits with code 2 if problems remain.

## 1.15.3 - 2026-11-26

Client 1.15.3 and server 3.33.0:
- **SQLite-indexed NAS metadata:** `server/state/metadata.sqlite3` is a derived,
  rebuildable index of manifest and journal. Delta export, manifest lookup and
  `file-states-current` no longer render the entire repository; journal and TSV
  remain the compatible format and recovery layer.
- **Truly incremental manifest delta:** every transaction updates the row
  revision in the index. Snapshot and revision are consistent under the journal
  lock; clients too far behind still receive `FALLBACK_FULL`.
- **Cursor recovery:** a retry after a crash between journal commit and revision
  bump repairs the cursor. Compaction after a commit can no longer roll back
  filesystem and metadata.
- **Versioned client database:** additive transactional migrations,
  Python-compatible schema, WAL/busy timeout/foreign key pragmas and atomic
  `Observe`.
- **Safer client manifest:** revision read before full export, delta baseline
  validation and no second download when the server already sends
  `FALLBACK_FULL`.
- **Accurate file states:** indexed lookup including recent journal and
  nanosecond mtime, without useless rehashing of unchanged files.
- **Streaming chunk upload:** the file is reread and sent one chunk at a time,
  without keeping the whole content in RAM; the NAS lease is held only for
  precondition and publish.
- **Network deduplication and compression:** the client asks the NAS which
  chunks are missing and compresses only those to be sent when worthwhile;
  objects on the NAS stay raw and content-addressed.
- **Bandwidth limits and resume:** uploads/downloads respect the KB/s limits
  already in Settings; download keeps a verified checkpoint and resumes from
  missing chunks after an interruption.
- **Chunk progress and cancellation:** progress callbacks for upload and
  download and cancellation context propagation to SSH operations.
- **Empty files and full digest:** publish/download of zero-byte files and
  SHA-256 verification of the entire downloaded file.
- **Atomic publishes:** full rollback of new targets, idempotent retries and
  `create` mode that rejects a path created in the meantime.
- **Backend capability:** the client negotiates `chunk_transfer_v3` and falls
  back to rsync if the server does not support it.
- **Publish recovery:** persistent `PREPARED/READY/COMMITTED` intent, recovery
  under lease and no rollback after commit.
- **Batch restore:** multiple NAS restores with backup, journal, idempotent
  retries and path protections.
- **Web and protocol security:** rejection of ancestor symlinks and validation
  of server paths/operations.

## 1.15.2 - 2026-11-26

Go client and server:

- **Batch publishing:** multiple files are published in a single journal
  transaction (`FILE_PUBLISH_BATCH_V1`), with rollback of all moves on error.
  Far less journal and a single revision per batch.
- **Usable Web UI:** version history, download of files and versions via
  `/api/download`, optional Basic auth (`WEB_USER`/`WEB_PASSWORD`) and automatic
  startup in the daemon with `WEB_LISTEN`.

## 1.15.1 - 2026-11-26

Go client:

- **`rsync` removed from `show` and version restore too:** these paths now use
  the chunk store (`--history-chunks` on the NAS side), so the `chunks` backend
  covers all transfers.
- `doctor` shows the active backend and indicates that rsync is no longer used
  for transfers.

## 1.15.0 - 2026-11-26

Go client:

- **Transfers without rsync:** the default backend is the Go daemon's chunk
  protocol (`transfer_backend=chunks`). Only chunks the NAS does not already
  have are sent, with dedup across files and versions; `rsync` remains available
  by setting `transfer_backend=rsync`.
- The client requires the Go NAS daemon with chunk verbs; the bash script is no
  longer sufficient for transfers.
- Updated the server-side change feed (`--wait-for-revision`).

## 1.14.1 - 2026-11-26

Go client:

- **Fixed update started from the GUI.** The *Controlla aggiornamenti* button
  showed the dialog and accepted confirmation, but installation always failed
  with `versione server sconosciuta, impossibile verificare
  requires_server`: the client passed to the updater did not expose `ServerVersion()`
  (only the CLI wrapped it in an adapter). `remote.Client` now
  implements the interface directly, so the `requires_server` check works from
  both GUI and CLI. On error, the confirmation dialog also shows a tray
  notification instead of only writing to the Attività tab.

## 1.14.0 - 2026-11-26

Go client:

- **Grouped sync notifications.** With real time active a pass can finish every
  few seconds and each completion opened an almost identical popup, until the
  desktop filled up. Completions are now accumulated and sent as a single
  summary after 45 seconds of quiet (at most every 10 minutes during
  uninterrupted activity), with the number of syncs and totals of uploads,
  downloads, deletions and conflicts for the group. Entries in the activity
  history remain one per pass.

## 3.32.4 - 2026-11-25

Server:
- **`--audit-phantoms [--forget]`**: the symmetric check to `--audit-orphans`.
  A live row in the manifest whose file is no longer on disk stays there forever:
  the manifest keeps declaring files that do not exist (a client with a local
  copy would be invited to delete it, one without would fail to download it).
  `--forget` tombstones them in the journal without touching the disk; paths
  that exist as a folder or link are left to human intervention.

## 3.32.3 - 2026-11-25

Server:

- **The manifest never exports an internal path**, not even as a tombstone: a
  single row with `.sync-trash` (even nested), `.sync-staging`, `@eaDir`… caused
  every client to reject the whole manifest. The filter is in the renderer, so
  it applies to full export, delta and compaction.

## 3.32.2 - 2026-11-25

Server:

- `--journal-forget` accepts internal paths: these are exactly the ones it must
  be able to remove from the manifest, so it cannot use normal operation
  validation (which rejects them). Absolute paths, `..` and ancestors that are
  symbolic links remain excluded.

## 3.32.1 - 2026-11-25

Server:

- **Internal folders are recognized at any depth.** The first run of
  `--audit-adopt` recorded 3 files inside `RPG/.sync-trash/…` (a history folder
  that had been synced at the time): those paths are internal for clients, which
  reject the whole manifest. Now `.sync-trash`, `.nasbox-staging`,
  `.sync-partial`, `@eaDir` and update channels are excluded as a path
  *component*, not only at the root.
- New `--journal-forget` (NUL-delimited input): tombstones paths that the
  manifest should not contain, without touching the disk. Used to repair the 3
  paths adopted by mistake.

## 3.32.0 - 2026-11-25

Server:

- **Manifest↔disk realignment.** A file can arrive in the share without a
  journal transaction (restored backup, manual copy, append lost in a crash).
  The manifest is written only from the journal, so that file stays invisible:
  no client downloads it, no other PC sees it, and a new client never receives
  it.
  - `--audit-orphans [--list]` lists files on disk with no live row in the
    manifest (read-only; excludes trash, staging, update channels, `@eaDir` and
    rsync temporaries).
  - `--audit-adopt [--dry-run]` writes a transaction for them with real digest,
    size and date: they become normal tracked files, with versions and
    deletions, without moving a byte. Files written in the last 2 minutes are
    left to the next run (they could be transfers in progress).
  - In addition: `exec 9>>... 2>/dev/null` in journal reading silenced stderr
    for the rest of the command, hiding any subsequent error.

## 1.13.0 - 2026-11-25

Go client:

- **A file the NAS does not know is uploaded.** If a local path had no row in
  the manifest, the planner answered "vince il remoto" and the cycle did
  nothing: the file stayed only on that PC, the summary said "0 operazioni" and
  a new client would never have seen it. It is now uploaded (if the bytes are
  already on the NAS disk, publish adopts it without transferring anything).

## 1.12.0 - 2026-11-25

Go client:

- **The same exclusions on all PCs.** The rules that ignore generated files
  (build, dist, target, IDE caches, classes, objects, logs, LaTeX, venv,
  node_modules…) now live in the code rather than in each client's
  configuration: two machines can no longer diverge because one has different
  rules. Local exclusions (e.g. `sync-daemon/`) can still be added, but only in
  addition.
- **Status entries for excluded paths are pruned** (once per rule set): they
  were rows no pass would ever look at again and made two identical states look
  different — that is how a real hole in the tracked set stayed hidden in the
  numbers. The `sync` summary says how many entries were removed.

## 1.11.1 - 2026-11-25

Go client:

- `doctor` shows the rsync that transfers really use: with the NAS's private
  rsync it prints `NAS 3.5.1 privato, sistema 3.1.2` instead of only 3.1.2 read
  from the login shell (which remains the system version).

## 3.31.0 - 2026-11-25

Server:

- **Newer rsync next to the daemon, without touching the system one.**
  `tools/install_server_rsync.sh` downloads rsync 3.5.1 for aarch64 from Entware
  (sha256 pinned in the script) and places it in `server/bin/` with its
  libraries and a wrapper. The daemon declares it in `--capabilities`
  (`RSYNC_PATH`, `RSYNC_VERSION=3.5.1`, `RSYNC_SYSTEM_VERSION=3.1.2`,
  `private_rsync` capability) only if it really starts; clients request it with
  `--rsync-path`, so DSM's rsync stays intact and no other service changes. If
  the binary is missing or does not work, it is not declared and clients fall
  back to 3.1.2 as before. Removal: `--remove` of the same script. Verified on
  the NAS: the wrapper reports 3.5.1 (protocol 33), `--old-args` and
  `--compress-choice=zstd` available, normal transfers.

## 1.11.0 - 2026-11-25

Go client:

- **Use private rsync when the NAS declares it**, via `--rsync-path`: no new
  option and no behavior change if the NAS does not have it (an old NAS keeps
  working identically). The path is read from capabilities at bootstrap and
  used by transfers, single downloads and restores from history.

## 3.30.1 - 2026-11-25

Server:

- **Streaming manifest export:** `--manifest-export` and
  `--manifest-export-delta` held the entire rendered manifest (11 MB) in a bash
  variable, which copies it twice: on this NAS that was ~5 s of CPU per export,
  and the delta is requested on every pass that sees a remote change — it was
  the real limit of "real time", more than the transfer. Rendering now goes
  directly to file: **delta from 6.9 s to 2.2 s**, full export from 2.1 s to
  1.4 s, byte-identical output.
- Still to do (next step): a *per-client* delta based on a journal
  revision→offset index. Today there is only one snapshot, so the client often
  receives the full manifest instead of the few changed lines.

## 3.30.0 - 2026-11-25

Server:

- **The NAS declares its capabilities** with `--capabilities` (and includes them
  in `--print-config`): change feed, rename protocols, cores, memory, disk
  type, rsync version, filesystem, hashing parallelism. Clients use them and
  every key has a fallback, so an old client keeps working identically.
- **NAS-derived hashing parallelism:** `--file-states` always launched 8
  parallel jobs, too many for 2 cores and too few for 16. It is now one job per
  core (maximum 8) and can be forced with `FILE_STATES_PARALLELISM` in
  `server.conf` (1-64, invalid value rejected at startup).

## 1.10.0 - 2026-11-25

Go client:

- **Real-time sync follows NAS capabilities:** the change feed (long-poll on
  `manifest.revision`, 4-6 s measured on real data) stays active when the NAS
  declares it; if it does not, the normal timer is used. New `realtime` setting
  with three values: automatic (default), always (if the NAS cannot notify,
  check every minute) and disabled.
- **Power saving only where it helps:** with `power_saving: auto` the client
  stops slowing the change feed when the NAS declares solid-state disks; with
  rotating disks or an unknown type the previous behavior remains.
- **`doctor` shows the real state:** a `tempo reale:` line (active with change
  feed / without change feed / disabled) and a `capacità NAS:` line with cores,
  memory, disks, rsync and filesystem read from the NAS.

## 3.29.0 - 2026-11-25

Server:

- **Empty folders no longer stay on the NAS.** Deleting a folder from a PC
  emptied the files but left the folders in the share (clients never create
  directories on the NAS: they exist only as parents of a file). Now after a
  successful deletion, and after a deletion from the browser (`--browse-delete`),
  empty parents are removed walking up the hierarchy: `rmdir` does not touch a
  folder that still contains something, so an in-progress transfer or another
  PC's file stays in place, and trash and staging are excluded.

## 1.9.0 - 2026-11-25

Go client, sync logic:

- **A rename made on another PC is no longer re-downloaded.** The journal
  arrives as `DELETE vecchio` + `PUT nuovo`; when digest and size match a file
  present locally under the old name, pull moves it with a local rename instead
  of downloading the same bytes again. This applies to whole folders (a
  2,000-file folder renamed elsewhere = 2,000 local renames, zero transfers)
  and to single files. If something does not add up — different bytes, file
  modified after the scan, destination already occupied — the normal
  download-and-delete path remains, so nothing is lost.
- The old folder no longer remains as an empty shell on the PC following a
  rename either, and the `sync` command summary reports the moves applied
  locally (`rinominati in locale N`).

## 3.28.0 - 2026-11-25

Server:

- **Batch `--checked-delete`:** a single journal append and a single revision
  advance per request instead of one per file (two fsyncs per file: the real
  cost on a small NAS). Each file remains moved under its own transaction and a
  crash before commit is recovered file by file. Removed the useless rewrite of
  the "MOVED" stage and repeated `mkdir` calls. Measured: 300 files in 3.7 s
  versus 9.6 s even on a fast SSD (on the NAS the gain is greater, fsyncs
  dominate). If the journal rejects the batch, all files return to their place.
- **`--browse-rename` V3:** renames an entire folder in one request, with
  digest/size/date already known to the client: the NAS does not reread or hash
  every file, it only checks size and date and that the folder contains exactly
  those files.
- **Fixed date checking in V2:** it compared seconds with nanoseconds and
  rejected ("la sorgente è cambiata") files with sub-second dates in the
  manifest, i.e. those uploaded by a client.

## 1.8.0 - 2026-11-25

Go client, sync logic:

- **Folder renames in a single request.** Renaming a 2,000-file folder was
  2,000 SSH requests, each taking and releasing the lock. It is now one (with
  automatic fallback to per-file renames if the server is older, the folder
  changed or the destination is occupied).
- **Empty folders removed** on other PCs when a folder is renamed or deleted
  elsewhere (previously the empty shell remained).
- **Faster deletions on the NAS** thanks to server 3.28.0 (see below); the
  client is unchanged.
- **Mirrors no longer wake the engine.** Previously, every 5 minutes the mirror
  timer started a full pass even with no changes. Mirrors now run and, if rsync
  changed nothing, the pass does not start at all.
- **Correct download baseline.** If a file changes on the NAS between the
  manifest and the download, the remembered baseline is the real hash of the
  bytes received (cheap check on size and date; hashing only if they do not
  match), not the old one from the manifest.

## 1.7.0 - 2026-11-25

Go client, simpler installation and startup:

- **The NAS finds itself.** On first startup the client searches the network
  (mDNS, as Synology and QNAP do, plus an SSH host scan on the subnet) and shows
  the NAS devices found: one tap fills in the address. If only one NAS announces
  itself, it is proposed already filled in. From the terminal:
  `nasbox-go find-nas` (5 seconds, excludes the PC itself).
- **Automatic SSH key.** If the NAS responds but does not know this PC, first
  startup asks for the NAS password *once*, creates the key (ed25519) if
  missing, installs it in `authorized_keys` fixing home folder permissions (a
  typical cause of rejection on Synology), verifies that key-based login works
  and forgets the password: it is neither saved nor passed in arguments.
- **First large sync with real progress:** during the initial analysis the
  banner says "Analizzo i file di questo PC: 23.400 controllati · 1.200 letti
  (3,4 GB)" instead of a generic "in corso".
- **Python client retired.** `tools/publish_client.py` refuses to publish
  without `--i-know-it-is-retired`; the Python channel entry has been removed
  from Settings. The channel folder on the NAS has been archived outside the
  share.
- **Pass diagnostics:** each pass records which local paths triggered it, to
  identify what makes them start in bursts.

## 1.6.1 - 2026-11-25

Go client:

- **No more burst passes.** If the NAS refused to delete some files (changed in
  the meantime), the client reproposed them on every pass and, with automatic
  continuation of deletions, immediately launched another pass about every
  second. An undeletable file now goes to «In attesa» with increasing pauses
  (1, 2, 5, 15, 60 minutes) and continuation restarts only if progress has been
  made.
- **Per-file status in the file manager:** waiting files show the problem emblem
  (Nautilus, Nemo, Caja…) and lose it as soon as they pass.

## 1.6.0 - 2026-11-25

Go client:

- **Deleted files restorable in one click.** File › Storico / Cestino now opens
  on «File eliminati di recente»: files that disappeared from this PC, the
  latest copy of each, with "Eliminato · ieri 18:05 · 1,5 MB". A menu lets you
  switch to «Tutte le versioni precedenti». After restore a message confirms
  and offers «Mostra cartella».
- **Three-step first startup:** where you keep your files (proposed folder
  `~/NASBox`), connect to the NAS (only address and user: port, folder and
  server script are discovered automatically and remain under «Impostazioni
  avanzate»), all set. If the connection fails the message says what to check
  (SSH access, NAS powered off, different key).

## 1.5.0 - 2026-11-25

Go client, more practical and closer to Dropbox:

- **Instant file search** (File › Cerca, «Cerca» button at the top, item in the
  tray menu and **Ctrl+F** from any screen). Searches by name or folder across
  all synced files as you type, without querying the NAS: multiple words = all
  must appear, accents do not matter ("perche" finds "Perché"), name matches
  come before folder matches, ties are won by the most recently modified file.
  For each result: **Apri**, **Mostra cartella**, **Versioni**, **Copia
  percorso**.
- **«Apri cartella»** always at hand in the header.
- **Recent activity opens the file** with one click (file series open the
  folder); the tooltip says what the click does.
- Fixed a rare crash in folder picker tests (UI update with the window already
  closed).

## 1.4.4 - 2026-11-25

Go client:

- **Status: «Sincronizza» and «Pausa» no longer appear twice.** They were in the
  header and again in the banner. The banner button remains only when it leads
  elsewhere (Trasferimenti, Log, Impostazioni).

## 1.4.3 - 2026-11-25

Go client:

- **«Pulisci storico» did nothing — fixed.** Version dates in the trash
  ("…-851296Z", with microseconds) were not read (the Go format does not accept
  microseconds after a "-"), so cleanup silently discarded all of them,
  including the automatic daily one. Dates are now read correctly (as is
  history sorting).
- **Cleanup says what it did:** choice between "solo le versioni più vecchie di
  N giorni" and "tutto lo storico", with number of versions and space; at the
  end a summary ("Rimosse 120 versioni, liberati 3,4 GB") or the reason there
  was nothing to remove.

## 1.4.2 - 2026-11-25

Go client:

- **Narrow window in the real app too.** On the PC with real history the Status
  page still imposed 1385 px: the line "Storico versioni sul NAS: … quota
  piena: …" did not wrap and the two side-by-side tabs doubled the width. NAS
  tab labels now wrap; minimum measured in the running app: 574 px (initial
  window 980×700).

## 1.4.1 - 2026-11-25

Go client:

- **Check for names already on the NAS without hashing.** To determine whether
  a rename targeted an existing file, the client had the NAS calculate SHA-256
  for thousands of files (minutes, with the lock held). Now a simple existence
  check suffices (seconds); hashing is needed only for files that actually
  already exist.
- **Window really narrower.** On the real PC the Status page imposed about 1300
  px minimum width (the text "Audit completo: mai eseguito" in the audit tile,
  repeated across four identical tiles): the window grew to 1634 px. The value
  is now short and truncated, and Status minimum width is about 570 px.
  Diagnostic tool: build with `-tags debugsize` and `NASBOX_UI_DEBUG_MINSIZE=1`
  prints the widget chain imposing the minimum width.

## 1.4.0 - 2026-11-25

Go client, "come Dropbox": one file no longer stops the others.

- **Per-file errors, never per-pass.** A failing upload or download is isolated
  by splitting the batch in half until the responsible file is found; all
  others go through. The problematic file goes to "In attesa" and is retried
  automatically after 1, 2, 5, 15, 60 minutes. Global errors (network, another
  PC's lock, disk full) still stop the pass and are retried.
- **Unreadable or in-use files** (permissions, an open document that changes)
  no longer interrupt scanning: they are held (never uploaded and never
  mistaken for deleted) and retried.
- **The deletion guard stops only deletions.** Uploads, downloads and renames
  continue; previously a manually deleted duplicate folder froze the entire
  sync.
- **One-click choice** for held deletions: «Elimina anche dal NAS» (it stays in
  history) or «Ripristina qui» (re-downloads the files). You can see how many
  files and in which folders.
- **New Attività › In attesa tab** with an Italian reason for each file and
  «Riprova ora»; badge on the menu and tab in Status.
- **rsync exit 24** (file disappeared during transfer) is no longer an error.
- **Status messages without jargon:** "Il NAS non risponde…" instead of "ssh:
  exit status 255", "Serve una tua scelta" instead of "Bloccato".

## 1.3.0 - 2026-11-25

Go client:

- **Fixed "Offline / ssh exit status 1" blocking every sync.** Rename detection
  also considered as a destination a file the NAS already knew (an identical
  copy in another folder, e.g. `SADE/images` next to `SADE/SADE/images`). The
  server rejected the move with exit 1 and the pass was interrupted on every
  cycle. An already tracked destination is now not a rename: missing files go
  through the normal deletion guard (confirmation). NAS rejection reports the
  reason and is no longer mistaken for "offline": Offline only for connection
  problems (ssh 255, timeout, host unreachable).
- **A NAS refusal no longer stops sync.** If the NAS refuses a single rename
  (destination already present, source changed after the manifest) the file is
  uploaded with the new name and the old one goes through the normal deletion
  guards (with a copy in history). Files that the NAS already has on disk but
  the manifest does not know are adopted in the journal (if identical, without
  retransferring) or replaced under lease (if different) instead of making
  `staging-publish` fail on every pass.
- **Readable logs:** full sentences ("Scaricato dal NAS: …", "Il NAS ha
  rifiutato un'operazione…"), icons per level, short timestamps, grouped
  repeated entries ("19.445 file scaricati in …") and a default "Eventi
  principali" filter hiding diagnostics (PERF, DOCTOR).
- **Sortable Sfoglia NAS:** folders first, files first, name A→Z / Z→A, size,
  date. The choice is remembered; the date is also shown.
- **Real tooltips** on buttons, menu items, status tiles and recent rows (popup
  near the pointer, does not intercept clicks).
- **Narrower window:** minimum width from about 1210 to about 810 px and initial
  size 980×700. Button bars wrap onto multiple rows and lists have narrower
  columns.
- **Narrower NAS tab:** content limited to 760 px, tiles in four columns.
- **Settings:** language, theme and backend on a single row; parameters in two
  columns (long rows, such as scheduled pause, stay full width). The backend
  was moved out of Avanzate.

## 1.2.1 - 2026-11-25

Go client:

- **More compact Recent activity:** rows no longer have double padding (about
  33 px each instead of 48) and no extra space between them.

## 1.2.0 - 2026-11-25

Go client, interface and progress (from the screenshot review of 1.1.1):

- **Consistent transfer progress.** Previously the bar followed rsync's estimate
  (79%) while the file counter said 53% and the remaining time implied about
  half the bytes still to go. The client now knows the planned size of each
  batch: percentage, speed (moving average) and remaining time derive from the
  same bytes, the percentage never goes backwards and stays at 99% until the
  batch finishes. The "N di M file" counter uses rsync's `xfr#N` (actually
  completed files) instead of printed names, which were one file ahead. The
  detail shows "35,4 GB di 66,1 GB".
- **Current file no longer lags.** Every file made `events.jsonl` writes
  synchronously and rebuilt widgets in the same thread that reads rsync: at 25
  files/s the interface accumulated lag (and slowed rsync). Files are now
  queued and applied at 4 Hz; the last update of a burst is always drawn.
- **Compact, grouped Recent activity:** single-line rows, and a series of files
  of the same type and folder becomes one entry ("1.240 file scaricati ·
  SADE/SADE/images"). The Trasferimenti tab has the same progress block as
  Status (with bar).
- **Settings:** fields no longer stretch to the height of the description (a
  90 px box to type "22"); numbers and choices are compact, rows separated,
  small descriptions. Correct units: bandwidth limits are KB/s (the label said
  kbps). Exclusions: starts from the first row.
- **NAS tab:** naturally sized tiles (the uniform grid made them all as tall as
  the tallest), value below the label, full-width charts with a detail row
  (iowait, 5/15 min load, network) instead of duplicate boxes, disk bar without
  overlaid percentage, server version always visible (no longer "—"), "Questo
  PC" in devices, "Assegna" active only with a device selected, tabs with their
  own scrolling.
- **Storage:** "Non ancora analizzato" instead of "Nessun file duplicato" before
  analysis; bar visible only during analysis.
- **Status:** thousands separators, correct plural, "Differenze audit" (the
  number is that of differences), warning when history quota is full,
  percentage and speed in the sidebar during transfer, "Ripristina eliminati"
  and "Ferma trasferimento" buttons no longer ambiguous.
- Tab headers no longer repeated; right margins on scrollable pages; lighter
  separator under tabs.

## 1.1.1 - 2026-11-25

Go client:

- **Symbolic links and special files no longer stop sync.** Local scanning
  treats them as the Python client does (ignored, never uploaded, never
  interpreted as deletions) and reports them once in the log as `UNSUPPORTED`.
  Previously the first symlink in the tree blocked the entire pass
  (`percorso locale non regolare, sync interrotto`), which happened for example
  on system
  configuration backups.
- `nasbox-go sync` reports how many non-regular paths it ignored.
- Remains fail-closed on unreadable regular files or files that change during
  reading.

## 3.27.1 - 2026-11-25

- Server: with `--dry-run` the history quota summary says "verrebbero rimosse"
  instead of "rimosse".

## 1.1.0 - 2026-11-25

Go client, efficiency (measured on the PC with 119,000 files and on the DS420j):

- **Sync pass from about 10 s to about 0.6 s.** Exclusion rules were evaluated
  with ~40 `path.Match` calls per file and folder, three times per pass (5.2 s
  per 120,000 files): they are now compiled once (0.18 s, identical result,
  verified against the previous implementation).
- **No more full pass every 5 minutes:** the mirror timer forced a full manifest
  and a scan of the whole tree even with no mirrors configured. Without inotify
  the fallback forced a full pass every 2 seconds: now every 60.
- **Incremental local scan** with inotify: only changed paths are re-examined.
  Safety: any file that appears missing is verified on disk (otherwise a full
  scan), full scan anyway every 30 minutes (`full_scan_interval_seconds`) and
  when inotify is not watching all folders.
- Local observations read with a single query instead of one per file.
- **NAS power saving** (`power_saving`: off/auto, Impostazioni ›
  Sincronizzazione): after 15 minutes of inactivity the client stops polling the
  NAS continuously (check every `power_saving_poll_minutes`, default 10) and
  keeps a single SSH connection open, so disks can go to standby. A local change
  immediately reactivates sync.
- The NAS monitor does not query the NAS when the window is closed to the tray.
- Heavy commands on the NAS (`du`, history, hash) at low priority (`nice`).
- `PERF` events per pass phase in the log, to diagnose slowdowns on real PCs.
- NAS version history (usage and limit) in the "Il tuo NAS" tab and in
  "Controlla il sistema", with a check that the server daemon is active.

## 3.27.0 - 2026-11-25

Server:

- **Disks at rest:** lock files were opened with truncation (`exec 9>file`),
  updating the modification time on every command even read-only ones: disks
  could not go to standby. Now append mode (21 opens), no writes without
  changes.
- **History quota** `TRASH_MAX_MB` (0 = no limit): above the threshold the
  oldest versions are removed first, never those newer than
  `TRASH_MIN_KEEP_DAYS` (default 7). Usage is recorded at every maintenance run
  and published by `--print-config` (`TRASH_USED_BYTES`, `TRASH_FILES`) without
  walking the tree again.
- Maintenance runs at low priority (`renice`).

## 1.0.0 - 2026-11-24

NASBox Go becomes the definitive client ("NASBox"):

- **File manager integration:** "NASBox: versioni precedenti" entry in the
  right-click menu of Thunar, Nautilus, Nemo, Dolphin and Caja (Impostazioni ›
  Generale or `nasbox-go integrate`, reversible; Thunar's `uca.xml` saved before
  modification). Status emblem on the NASBox folder and on conflict copies.
- **Local control** (user socket): reopening NASBox brings the existing window
  to the foreground; `nasbox-go versions <file>`, `show`, `status`.
- **Selective sync on the NAS tree** with sizes calculated on the NAS. Excluded
  folders stay visible and can be re-included (previously the list was local: an
  excluded folder disappeared and could not be included again).
- **Fixed: selective exclusions** anchored and complete. `Documenti/Progetti`
  excluded only the folder entry, not the files inside it; `Foto` also excluded
  `Lavoro/Foto`. Dedicated end-to-end test.
- **Startup without NAS:** an already configured PC starts even with the NAS
  unreachable (status "NAS non raggiungibile", retries in the background)
  instead of failing to open.
- **Installation:** `install.sh` (user, menu, autostart, `--migrate` from the
  Python client, `--uninstall`) and `packaging/build-deb-go.sh` (`.deb` package
  without needing `dpkg-deb`). With a package installation, updates go through
  the package manager.
- README rewritten: features, requirements, migration from Python, CLI,
  development.

## 0.21.0 - 2026-11-24

Go client, full parity with the Python client:

- **Automatic client update**, as in Python: check 2 minutes after startup and
  every 6 hours, install only when no transfers are in progress, notification
  and automatic restart (rollback if the new version does not start). Can be
  disabled with `go_auto_update=false`.
- **Release notes:** the Go manifest contains the version's CHANGELOG section
  (extracted by `publish_go_client.py`); "Controlla aggiornamenti" shows it
  before installing.
- **Server update from the client:** `sync-daemon-server-<versione>.sh` next to
  the active script is offered (never an older version), installed after
  confirmation, the daemon restarted and the version verified; the previous
  script stays as `.prev`. CLI commands `server-update-check` and
  `server-update-install`. The client notifies about new available servers.
- **File versions:** for each file, a single list of versions saved on this PC
  and on the NAS, restorable with one click (from File › Sfoglia NAS and from
  Storico). Restore never deletes the current version: it ends up in history in
  turn. If the file exists, the NAS version is downloaded and then uploaded as
  a normal change (the server refuses to restore over an existing file).
- **NAS charts:** CPU, load and network trends (last 120 samples) in the NAS
  monitor.
- New end-to-end tests: server update and restore from history.

## 0.20.0 - 2026-11-24

Go client, reliability:

- **End-to-end tests with the real server script.** The `nasbox` binary, rsync
  and `sync-daemon-server.sh` run against a temporary share with two simulated
  PCs (local fake ssh): creation, modification, download, deletions, concurrent
  conflicts, bulk deletions and changes made directly on the NAS. They run with
  `go test ./...`.
- **Deletions reach the other PCs.** Manifest tombstones were discarded before
  planning: a file deleted on one PC stayed forever on the others. The local
  file is now moved to the local trash (always recoverable); beyond
  `max_delete_files` sync stops without touching anything.
- **No loss of the local version in conflicts.** When the NAS version wins, the
  download first saves the local copy in local history (`rsync --backup`, as in
  the Python client).
- **Changes made directly on the NAS** (SMB, File Station): if a file
  replacement is skipped because the NAS holds a version unknown to the
  manifest, that version is recorded in the journal and the next pass applies
  the conflict rule, instead of skipping the file forever.
- Local history: `MoveToTrash` repeated the folder in the path
  (`trash/a/a/b.txt-…`), so history showed the wrong original.
- "NAS occupato" is no longer an error: `LOCK_DEFERRED` event (warning), status
  "Il NAS è occupato da un altro PC: riprovo tra poco".
- `RunLocked` left the lock owner file with phase "checking" (the `trap` did not
  fire because of `exec`): misleading diagnostics.
- **Controlla il sistema** (Impostazioni › Informazioni): local folder and
  space, repository association, NAS server and journal, local and NAS rsync,
  change detection (inotify), errors from the last 24 hours; for each problem it
  says what to do. `doctor` shows rsync versions.
- With local rsync < 3.1 the client gives up real-time progress instead of
  failing. The `nasbox sync` CLI lists transferred files.

## 0.19.0 - 2026-11-24

Go client, new interface and real-time feedback:

- **Redesigned interface.** Sidebar with icons and highlighting, blue accent
  color, clean tabs, consistent light and dark themes. Fixed at the root the
  defect that drew buttons without background (white text on white) and clipped
  menu items: `hintButton` is now a real Fyne button.
- **Sync-client-style home:** large status with semantic icon and suggested
  action, clickable numeric tiles, "Attività recente" with uploaded/downloaded
  files and the "Il tuo NAS" tab (disk, server, devices). Rare actions are
  grouped in "Altre azioni"; "Conferma cancellazioni" appears only when a guard
  has blocked sync.
- **Real-time transfers:** current file, "file 3 di 12", percentage, speed and
  estimated time, read from rsync (`--info=progress2,name1`, local output-only
  options, compatible with the NAS's rsync 3.1.2). The Attività › Trasferimenti
  tab shows detailed history; clicking a file opens its folder.
- **Full tray:** real-time status at the top of the menu, recent files, pause
  15 min/30 min/1 h/4 h/8 h/until tomorrow and resume, conflicts to review,
  quick links. Notifications for blocks, unreachable NAS and new conflicts,
  without repetitions.
- Sidebar with status and "Ultima sincronizzazione: 2 min fa"; badge with the
  number of conflicts on the File item.
- Transferred files are recorded in `events.jsonl`, so history survives
  restarts and is shared with the Python client.
- Screens can be rendered without a display (Fyne software renderer) for visual
  review: `NASBOX_UI_CAPTURE=<dir>`.

## 0.18.1 - 2026-11-24

Go client, urgent fix:

- **Transfers working again with the NAS.** The Go client passed `--mkpath` to
  rsync; the option is forwarded to the NAS's rsync (3.1.2 on Synology), which
  rejects it (`--mkpath: unknown option`): since 0.18.0 no upload or download
  succeeded. With `--files-from` intermediate folders are already created by
  rsync; for a single download the local folder is created by the client.
  Regression test forbidding options unknown to rsync 3.1.2.
- **Changes to files already on the NAS are uploaded again.** The Go client sent
  every upload to staging, but `staging-publish` creates only new files and
  rejected the entire batch if a file already existed. Now, as in the Python
  client, existing files are replaced under the NAS lease: it verifies that the
  expected version is still on the NAS (otherwise the file is skipped and
  replanned), direct rsync with the previous version kept in `.sync-trash`
  (restorable NAS history) and a journal with the real NAS state. New files
  continue to use atomic staging.
- **NAS lease actually released.** `AcquireLease` (used by mirrors, browse and
  replacements) held the lock with `sleep 3600` and released it by terminating
  the local ssh process: through the multiplexed SSH connection the remote
  session survived and the NAS stayed locked for up to an hour for all PCs. It
  now uses the server's `--transfer-wait` as the Python client does (fair queue,
  owner file managed by the server) and releases by closing stdin; maximum wait
  45 s, then the lease is requested again on the next pass.
- Updater: a binary launched from inside a synced NASBox folder (for example
  directly from the `.nasbox-client-update-go` channel) no longer writes state
  and lock next to itself and refuses self-update: those files ended up on the
  NAS and on all PCs.
- `doctor` shows only errors from the last 24 hours, grouping repetitions:
  historical Python client errors no longer look like ongoing failures.
- `tools/publish_go_client.py` keeps only the latest versions in the channel
  (`--keep`, default 2) and removes stray files (updater locks and states).

## 0.18.0 - 2026-11-24

Go client, parity with Python client 1.35.2:

- Storage insights in the Go client: largest folders, duplicates with SHA-256
  and local trash summary, with limited scanning and error counting.
- Guided duplicate cleanup: selection by group, "Mantieni" file protected, move
  to local trash with restore.
- Full NAS Monitor: CPU and I/O wait, network, disk I/O, swap, uptime, staging,
  journal/manifest and health assessment.
- Log filterable by category, text search and reload from persistent events
  shared with the Python client.
- Structured change preview with folders, anomalies, moves and suspicious
  deletions.
- Scheduled pause with days and night windows (fixed saving that lost the days)
  and timed pause `pause_until`.
- Guided first-run setup: local folder, SSH, server script detection and
  connection check.
- Tray with completion notifications and links to conflicts, history, log and
  settings; pattern exclusions editor.
- NAS change feed (`--wait-for-revision`) with delta manifest, so a change from
  another PC arrives immediately instead of waiting for polling.
- New Go tests for storage, metrics, scheduling, change feed, log filters and
  new screens. Status and remaining gaps in `client-go/PARITY.md`.

## 3.26.0 - 2026-11-24

- Transactional `restore-batch` with `STARTED`/`MOVED` markers, idempotent
  recovery and journal/revision rollback; a repeated restore does not duplicate
  the PUT.
- Durable journal/revision ordering with explicit `sync` and rollback backup.
- `log_event()` now correctly escapes newlines, tabs and control characters in
  file names, keeping `events.jsonl` valid JSON.
- New crash, bump failure and control-character path tests.

## 1.35.2 - 2026-11-24

- Critical security fix: an unreadable, non-regular or unstable local file
  during hashing is no longer interpreted as absent. Sync stops safely instead
  of propagating a remote deletion.
- Added tests for denied permissions and symlinks in the path of a tracked file.

## 1.35.1 - 2026-11-24

- Backfill of filesystem identity for the entire local tree (`stat` only, no
  hashing): classification recognizes folder moves even for files never sent
  before, reducing false positives in the deletion guard.

## 1.35.0 - 2026-11-24

- **Anteprima modifiche**: when a deletion is blocked, Status shows the
  "Anteprima modifiche" button with a table per folder (files involved and
  present on the NAS), anomalous folders highlighted, examples of moves and
  deletions, and buttons to open the Log or confirm.
- The preview is computed on the PC, read-only: no new work for the ARM NAS.

## 1.34.1 - 2026-11-24

- `PERF` timers in operations that can cause CPU spikes (full scan, manifest
  export, push block planning, audit manifest): the log records only operations
  over 0.5 seconds, with no overhead in normal syncs. It is meant to measure
  before optimizing, not to change the engine.

## 1.34.0 - 2026-11-24

- **Rewind-style undo:** recent deletions are recorded in the local DB with
  their version in the trash; the "Annulla eliminazioni recenti" button restores
  files from the NAS in streaming batches, without new services.
- New server verb `--restore-batch` (3.25.0): moves files from trash to their
  path and updates journal and manifest, always under the global lock and with
  constant memory (suited to the 1 GB ARM NAS).
- The safety preview now includes the information needed to understand whether
  a deletion is a mistake and how to undo it.

## 1.33.0 - 2026-11-24

- Client-side intelligence in the deletion guard: paths explained by a rename
  are no longer counted as deletions and a folder that loses more than half of
  its files is blocked with a dedicated explanation, instead of only a global
  count.
- Filesystem identity (`dev`, `ino`, `ctime`, size, digest) saved in the local DB
  without additional hashing, used to recognize folder moves and unmounted
  drives.
- Optional sentinels: if a placeholder file is missing in the local folder,
  destructive sync is refused because the tree is not the expected one.
- "Anteprima delle modifiche" in the blocking message: categories, per-folder
  counts and excluded renames, with the detail also shown in the "Cosa fare
  ora" guide.
- No new process or database on the NAS: all classification runs on the PCs.

## 1.32.0 - 2026-11-24

- Guided status messages: the banner states the specific reason (safety block,
  queue, conflicts, checksum never verified) and shows "Cosa fare ora" with the
  button to open Log, Trasferimenti or Conflitti, or to start checksum
  verification.
- Safety blocks now indicate how many files would be deleted, that no file has
  been modified and how to tell a mistake from an intentional deletion;
  messages follow the interface language.
- "Conferma cancellazioni di massa" appears only when a deletion is actually
  blocked and its tooltip warns that files will be removed from the NAS too.
- The Panoramica adds a "Cosa fare" line below the attention reason.
- Fixed client publishing: message modules import correctly even without
  PyQt6, as in headless tools on the NAS.

## 1.31.0 - 2026-11-23

- Audit extended to sync problems: pending queue with stale entries, baseline
  files missing locally, journal errors and excluded paths.
- "Attenzione" status with a readable reason in Panoramica and Status.

## 1.30.1 - 2026-11-23

- Audit and checksum verification respect sync exclusions: differences in
  folders such as `sync-daemon/` are no longer counted.
- Previous audit reports with only excluded differences are considered clean
  without needing to rerun the audit.
- The Panoramica tab shows the specific reason for the attention status.

## 1.30.0 - 2026-11-23

- New **Panoramica** tab: fixed screen with sync status, counters, last audit
  and devices; button to open details.
- **Multi-PC activity feed** in the NAS Monitor, with polling every 5 minutes
  and manual refresh.
- **Guided duplicate cleanup:** safe move to local trash with confirmation,
  calculation of recoverable space and protection of the kept file.

## 1.29.0 - 2026-11-23

- **Consistency certificate:** weekly full audit in 250-file blocks, in the
  background and without a lock; persistent report of the last 5 audits with
  date, duration, files compared and differences.
- New panel in the Status tab with the result of the last audit and an
  "Audit completo ora" button.
- The audit is diagnostic only: it modifies neither files nor the journal.

## 1.28.12 - 2026-11-23

- Safety check: deletion count from the cached manifest instead of an rsync
  `--dry-run` over the whole tree (fallback to rsync if no cache).
- `changed_paths()` rewritten as a single pass with `os.scandir`.

## 1.28.11 - 2026-11-23

- Manifest shared between PullWorker and PushWorker (cache with 5-minute
  expiry): the full scan immediately tombstones deletions already present on
  the NAS instead of queueing them and deferring the pull.
- `PULL_DEFERRED` log deduplicated per set of blocking paths.

## 1.28.10 - 2026-11-23

- Completion of the `PULL_DEFERRED` loop fix: deletions already applied on both
  sides are tombstoned in the local baseline too, preventing the next scan from
  queueing them again.

## 1.28.9 - 2026-11-23

- Broke the `PULL_DEFERRED` loop: local deletion paths whose file is already
  absent on the NAS too are now removed from the `pending` queue instead of
  blocking every subsequent pull.

## 1.28.8 - 2026-11-23

- Vertical scrollbar always reserved in scrollable tabs: eliminates horizontal
  content jumping when switching tabs.

## 1.28.7 - 2026-11-23

- Compact global density: base font 12 px, QGroupBox margins halved (8 px at
  top, 6/8 padding), tighter titles and buttons.
- Initial window reduced to 1100×680.
- Estimated 20-25% reduction in the overall height of all tabs.

## 1.28.6 - 2026-11-23

- NAS Monitor: "Rete", "Uptime NAS" and "Attività NASBox" side by side in a
  single compact row.

## 1.28.5 - 2026-11-23

- Storage insights: "File duplicati" title not duplicated and rendering with
  one path per row (max 5 groups and 3 paths per group, with a count of the
  remaining ones).
- Confirmation of bulk deletions now also calls `sync_now()`: previously only
  the block was removed, without starting propagation.

## 1.28.4 - 2026-11-23

- Status: "Garanzia di sincronizzazione" and "Stato" side by side 50/50.
- NAS Monitor: "Dettagli analisi" and "File duplicati" side by side and open by
  default.
- Settings: all sections always visible (no initial collapse), narrow bandwidth
  fields and exclusions block right below the band.

## 1.28.3 - 2026-11-23

- **Compact interface:** Status, NAS Monitor and Settings use 2 columns with
  tighter controls and margins, greatly reducing vertical scrolling. The sync
  guarantee card, the Monitor bar and Settings search remain as fixed headers
  always visible.
- Monitor charts and sections collapsible; Settings sections start with at most
  2 open per column (search reopens them anyway).
- Below a width threshold the columns stack automatically.

## 1.28.2 - 2026-11-23

- **Urgent fix:** `entry_count()` had been defined inside `CausalVersion`
  instead of `SyncStateStore`, causing an error on every engine tick.
- The updater removes `__pycache__` after installation: with the archive's
  normalized mtimes, bytecode from the previous version could be considered
  valid and mask the new code.

## 1.28.1 - 2026-11-23

- **Slow startup fixed:** the automatic integrity check no longer runs on first
  startup after an update (deferred by 30 minutes and only on idle clients).
  Manual verification now uses a 500-file sample from the manifest instead of a
  `--checksum` over the whole tree, which on volumes over 1 TB could occupy
  several gigabytes of RAM. `integrity_check_sample_size = 0` restores the full
  audit.
- The file count in the guarantee card is memoized for 30 seconds.

## 1.28.0 - 2026-11-23

Interface sprint: the certainty that everything is synced becomes the main
datum, not a technical detail.

- **Sync guarantee:** new card at the top of the Status tab with "Tutto
  sincronizzato", last checksum verification, files compared, differences,
  queues, conflicts, repository, journal and NAS status. "Verifica adesso"
  button and the same summary in the tray tooltip.
- **What's new after update:** window with release notes, read from
  `RELEASE_NOTES.md` included in the bundle.
- **Esplora NAS:** context menu (copy paths, open local folder, exclude/include,
  sync mode, create mirror), drag & drop for uploads through the normal queue,
  empty state.
- **History/Trash:** grouping by date, multiple restore and restore to another
  folder, recoverable space.
- **Settings:** search with Ctrl+K, collapsible sections, values detected from
  the NAS, diagnostic bundle export without secrets.
- **Trasferimenti:** grouping by operation, visible priority and aging.
- **Metrics:** storage insights with largest folders, duplicates and recoverable
  space from history.
- **Conflitti:** side-by-side comparison, large buttons, three-way merge for
  text and preview of the copy name.
- Window geometry persistence.

## 1.27.0 - 2026-11-23

Client 1.27.0 / server 3.24.0. Security, testing and performance hardening.

- **Bulk deletions:** cumulative limit in a one-hour window in addition to the
  per-batch limit, with temporary explicit confirmation from the Status tab.
  Deletions from Sfoglia NAS use a single lease and update the local baseline.
- **Integrity:** deletion events are recorded only after rsync actually
  succeeds (`--delete-after`), not as soon as they appear in the itemize. Added
  periodic automatic checksum checking with `integrity_check_interval_seconds`
  (default 24 h).
- **Reliable cancel:** waiting on the scheduler is interruptible; the SSH
  session holding the lock is no longer killed by "Annulla" and a cancel
  arriving during preflight is no longer lost.
- **Fingerprint:** the digest cache includes `ctime` and is invalidated after
  every commit, preventing a change with preserved mtime from never being
  uploaded.
- **Pull:** full pull no longer downloads the same files twice nor creates
  duplicate backups.
- **Updates:** manifest `requires_server` now enforced, transactional rollback,
  adaptive startup confirmation, suffixed versions handled.
- **Incremental manifest:** server 3.24.0 exposes `--manifest-export-delta
  SINCE`; the client downloads only changed entries with fallback to the full
  manifest. Added `--devices` for multi-PC presence, shown in the Status tab.
- **GUI and tests:** accessibility, dark/system theme, i18n completed,
  shortcuts, `pytest.ini`/conftest for PyQt6 and explicit skipping of tests
  requiring the server. Client suite 263 tests, server 34 tests.

## 1.26.14 - 2026-11-21

Makes what is happening readable: clearer messages and progress always visible
even when the NAS is busy with another PC.

- **No more "error and then silence".** When the NAS lock is held by another
  client, instead of a static error line a running countdown appears ("riprovo
  da solo tra 12s"), the queue stays visible and it is explicitly stated that
  no file is lost. The countdown is shown in the Status tab, the Transfers tab
  and the tray tooltip.
- **A real error stays an error, a wait does not.** PC contention no longer
  produces an error message; a genuinely failing lock (SSH, permissions) does.
  An interrupted transfer now says that the files remain in the queue and that
  the attempt will restart on its own.
- **You can see files flowing.** The status line shows `file N di M` of the
  batch and the batch bar advances on every completed file (previously only the
  single-file bar, which with many small files stays at 0→100 and looks stuck).
  The Transfers tab also shows the position in the batch and the last completed
  file.
- **"Sincronizza adesso" from the tray now really works:** it called
  `engine.wake(force=True)`, which takes no arguments; the exception was
  swallowed by the Qt slot and the menu item did nothing.
- **Less noise from already resolved errors.** A transfer `ERROR` stays in the
  "Richiede attenzione" tab for 15 minutes instead of 24 hours: after that time
  the worker has already retried it and the problem is no longer actionable.
  Safety and journal blocks keep the 24-hour window.
- Added 15 regression tests on countdown, batch position, contention/error
  distinction and tray verification.


## 1.26.13 - 2026-11-19

Restores full pulls and clears rsync errors from the log.

- **rsync 3.5.2 progress.** The transferred total in `--info=progress2` lines
  now includes the unit (`600,000,000B 100% ...`): the old regex did not
  recognize it, so progress was not read, the completion queue did not drain and
  at the 4096th file the transfer was aborted with `output rsync non compatibile: coda completioni oltre il limite`. The full tree pull was retried
  indefinitely and each attempt dumped up to 64 KB of progress into the log as
  an error. Both formats are now recognized and progress lines never end up in
  the error detail.
- **Mirror without source.** If the external folder is missing or sync fails,
  the mirror retries every 5 minutes instead of every tick (0.5 s) and no
  longer rewrites `client.json` twice a second; the error is saved and logged
  only when it changes.
- Added regression tests for the rsync 3.5.2 format, transferring trees with
  more than 4096 files and mirror backoff.

## 1.26.12 - 2026-11-16

Prevents a pull from canceling itself while applying deletions received from
the NAS.

- Deletions and downloads performed by the pull generated watcher events and
  ended up in the push queue: at the next check the pull mistook them for
  external local changes and deferred itself, restarting the full scan after
  every item. Paths written by the pull itself (and directories, which are not
  syncable files) are now ignored in that check.
- Added a regression test for own writes and directories.

## 1.26.11 - 2026-11-16

Completes the fix for CPU spikes: the remaining cause was a false "file
modificato".

- **Only content matters.** `changed_paths()` compared the entire fingerprint
  (including `mtime`) with the local baseline. A file with the same bytes but a
  different mtime therefore ended up in the push queue; the push correctly
  classified it as "vince il NAS" and did nothing, while the pull stayed deferred
  because it saw that pending change. The comparison now uses digest and size:
  a simple `touch` no longer generates useless work.
- Added a regression test for mtime-only differences.

## 1.26.10 - 2026-11-16

Fixed the loop that could keep the client's CPU intermittently busy when a
queue of local changes could no longer drain.

- **Pending queue reconciled.** After a full scan, queued paths that no longer
  differ from the local baseline (or whose deletion is already recorded as a
  tombstone) are removed. Previously they stayed forever: the pull was deferred
  indefinitely and every deferral triggered a new full tree scan (over 160,000
  files), with recurring CPU spikes.
- **No more full scan on every deferral.** Pull now marks the exact queued paths
  for the watcher instead of the "percorso sconosciuto" sentinel, which forced
  the push to reread the whole tree.
- **Deferred pull with waiting.** After a `PULL_DEFERRED` it no longer retries
  on every tick: it waits 20 seconds or for a push to complete (which
  immediately wakes the pull to apply the just-published changes).

## 1.26.9 - 2026-11-15

Client update redesigned to be verifiable, periodic and with rollback (the old
mechanism only updated at startup, without integrity checks and without a
safety net).

- **Single manifest + archive.** `manifest.json` is published on the NAS next
  to `client-<versione>.tar.gz`. The client reads the manifest with **a single
  SSH command** (it previously queried a remote `version.py`) and downloads the
  archive only if the version is newer. The old folder layout remains
  supported, so an existing publisher keeps working.
- **Integrity verification.** The archive's SHA-256 and size are checked before
  extraction: a truncated download or tampered file is rejected instead of
  installed. Extraction rejects absolute paths, `..`, symlinks and device files.
- **Automatic rollback.** The previous version is no longer deleted
  immediately: it stays as a backup until the new one confirms startup (a
  visible 15 s window). If it fails, on the second failed attempt the client
  restores the working version on its own. This is the protection that was
  missing when a self-update left the app "sparita" with "già in esecuzione".
- **Periodic check, not only at startup.** A client left open for days never
  saw a new release: it now checks every 6 hours (and one minute after startup)
  and notifies via the tray, without modal dialogs. The **Aggiorna a
  <versione>…** item appears in the tray menu (in addition to the clickable
  version in the Status tab) and opens the same update flow.
- **The update folder no longer enters syncing.** `.nasbox-client-update` is
  inside `remote_prefix`, so without exclusion the published archive would end
  up downloaded into every client's NASBox folder and re-uploaded at every
  release (with the resulting conflict copies).
- **No more updates on top of the development repository.** If the folder in
  use is a git checkout, automatic update is disabled (it would overwrite the
  repository and uncommitted work); `NASBOX_UPDATE_FORCE=1` or
  `client_update_allow_dev_tree` force it.
- **`tools/publish_client.py`.** Prepares archive and manifest in one command,
  verifies the extracted bundle (including version) before publishing it and
  with `--upload` copies it to the NAS.

## 1.26.8 - 2026-11-15

- **Window frozen with a core at 100% during transfers.**
  `on_item_started()` rebuilt the set of queued paths (30,000 items) and
  re-sorted the entire list for **every single file** started: 38 ms per file,
  i.e. at most 26 files/s versus ~100 in a real transfer. The GUI thread could
  not keep up with the event queue, the window stopped responding and stayed
  with a core at 100% until the transfer ended. The path set is now cached
  (invalidated only when the list is replaced) and the table is redrawn at most
  every 250 ms, reusing the existing flush timer: **0.7 ms per file**, ~1500
  files/s. The freeze also occurred when the window was already closed to the
  tray, because it was the GUI thread falling behind.
- **Queue preview always failing.** `import stat` was missing in
  `scan_worker.py`: `_manifest_preview()` raised `NameError` on every pass (one
  per mirror update, 40 occurrences in a single day's log) and the queue always
  fell back to the full rsync dry-run, slower and heavier on the NAS.
- **Orphan `inotifywait` watchers.** If the client was terminated without an
  orderly shutdown (crash, SIGKILL, logout, session close) the watchers stayed
  alive for hours with parent 1, continuing to hold inotify watches on the whole
  tree and consume events. The child now receives `PR_SET_PDEATHSIG` and dies
  with the parent; the "padre già sparito prima del prctl" case is closed
  immediately.
- **Unusable transfer errors.** The detail also accumulated rsync chatter
  (`100 files...`, `receiving file list ...`, `sent ... bytes` summaries) and
  was truncated **from the start**: on a large tree the informational lines
  exhausted the 64 KB budget and the real error — which rsync prints at the
  end — was thrown away. Every failed transfer reported only `[ERROR] - receiving file list ...`, with no useful indication. Chatter is now filtered and
  the budget keeps the tail.

## 1.26.7 - 2026-11-15

- **Clicking tabs no longer drives the CPU to 100%.** `path_is_excluded`
  compared every path against ~60 glob patterns, on the full path and on each
  of its components: on a real folder that was ~60 million `fnmatch` calls per
  pass — 22 s of CPU on 100 GB / 63k files, just to return "niente da fare". It
  was the hidden cost behind opening the **Trasferimenti** tab (which
  recalculates the preview from the manifest) and behind every full sweep
  (startup, "Sincronizza ora", retry after an error). Patterns are now compiled
  once per set into two regex alternations (one for names, one for paths): same
  rules, **~23x faster** (22.3 s → 1.5 s on the real tree; 111k paths evaluated
  in 0.9 s). A test compares the new implementation with the previous one on 40
  paths × 3 pattern sets.

## 1.26.6 - 2026-11-15

- **Staging uploads now visible in log and history.** The fast path for a
  new-files-only batch (upload to private staging + atomic publish) emitted no
  per-file events: files arrived on the NAS but did not appear in `client.log`,
  `events.jsonl`, the **Log** tab or the transfer list. The client seemed idle
  right after publishing dozens of files. Every published file is now recorded
  as a normal `UPLOAD`, with size and `transfer_item_done` signal.

## 1.26.5 - 2026-11-15

- **Settings: conflict handling choice.** The policy introduced in 1.26.0
  (`conflict_policy`) was reachable only by editing `client.json` by hand.
  **Impostazioni → Conflitti tra due modifiche** now offers *Vince la versione
  più recente (automatico)* and *Chiedi sempre (crea la copia di conflitto)*,
  with the same explanatory note as the Conflitti tab. An unrecognized value in
  a configuration file falls back to the safe `"manual"` default instead of
  silently choosing a winner.
- **MANUALE:** the "Conflitti con cancellazioni" section describes the
  comparison between NAS tombstone date and local modification (newest wins)
  and points to the new option instead of having you edit JSON by hand.

## 1.26.4 - 2026-11-15

- **Conflicts: NAS deletion no longer deletes newer local changes.** If the NAS
  had deleted a file and the local copy was modified afterwards (comparison on
  tombstone date, not just content), the conflict was always resolved in favor
  of the NAS: with the new automatic resolution the local change ended up in
  history without warning. The newest version now wins, consistently with
  `conflict_policy`.
- **Conflicts: end of the infinite loop that blocked syncing.** A path present
  locally and simply absent on the NAS (never entered in the journal, or with a
  tombstone already removed by retention) was classified as "non regolare" and
  made the entire adoption batch fail on every pass: the same conflicts were
  regenerated every ~50 s, the client never converged and kept a core busy. An
  absent path is now adopted as a deletion; only directories/symlinks still
  block.
- **Performance: backoff retry after an error.** Every failed pass forced a
  full reread of the tree (and of the baseline) on the next tick, i.e. every
  second: on a large folder that meant a permanently busy core. Attempts are
  now spaced from 5 s up to the configured `poll_interval`, and "Sincronizza
  ora" skips the wait anyway.
- **Consistent preview and planning:** the preview (`ScanWorker`) also uses
  `conflict_policy`, so the transfer table no longer shows a direction different
  from the one the push will apply.

## 1.26.3 - 2026-11-15

- **Conflitti tab, visible progress:** resolution (single or "Risolvi tutto")
  now shows a progress bar and a counter, instead of only the static text
  "Risoluzione in corso…":
  - `Risoluzione X di Y…` during the local part;
  - `In attesa del trasferimento in corso…` when the transfer gate is busy;
  - `Pulizia sul NAS X di Y…` during removal of remote copies, with real
    progress for each file.
  The bar stays indeterminate until the first step arrives and hides at the
  end, leaving the summary in the status message.
## 1.26.2 - 2026-11-15

- **Conflitti tab:**
  - new **Risolvi tutto** button, which resolves all visible conflicts at once
    (respecting the search filter), keeping the original or the newest version
    when the original is missing;
  - all columns are now manually resizable by dragging the header border;
  - click the header to sort by path, number of alternatives, real size,
    modification date or source device. Sorting uses numeric/chronological keys,
    not formatted text, so `9 KB` no longer ends up after `10 MB`.

## 1.26.1 - 2026-11-15

- **Restart after update:** fixed the case where the client installed the new
  version but then did not restart. `os.execv()` preserves the PID and the file
  descriptor of the instance lock: the new image opened a second fd, `flock()`
  failed and the client exited immediately with "NASBox è già in esecuzione".
  The lock is now passed explicitly to the new image, which adopts it without
  reopening it. The restart is centralized in `updater.restart()` and is used by
  all three update points (startup, Status tab, main window).

## 1.26.0 - 2026-11-15

Conflicts "più recente vince" by default and protection from development churn.

- **Automatic conflict resolution:** new `conflict_policy` key (default
  `"newest"`). When both sides modified the same file, the client keeps the
  newest version at the original path and leaves the losing one in the
  `--backup` history (30-day retention), without creating a `(conflitto da ...)`
  copy to resolve manually. The choice order is causal clock, then mtime
  (nanoseconds only if both sides expose them), finally a deterministic
  tie-break on the digest: two clients converge on the same winner. `"manual"`
  restores the previous behavior.
- **`.git` never synced:** `.git`, `.hg` and `.svn` are now permanently
  excluded, not only via a removable pattern. A conflict copy inside
  `.git/refs` produced malformed refs and made the repository unusable.
- **Safer default exclusions:** test/lint caches (`.pytest_cache`,
  `.mypy_cache`, `.ruff_cache`, `.tox`, `htmlcov`, …) and LaTeX intermediates
  (`.aux`, `.fls`, `.synctex.gz`, `.toc`, `.bbl`, …) are no longer synced by
  default.
- **Log:** automatically resolved conflicts appear as `CONFLICT_AUTO` in the
  Log tab, with an indication of the winning version.
- **One-time cleanup:** new `tools/clean_conflicts.py` to archive existing local
  conflict copies and move the corresponding NAS versions to history, preventing
  the next pull from recreating them.

## 1.25.0 - 2026-11-14

Interactive system tray, NAS resource monitoring, enhanced conflict resolution,
dev exclusions and performance optimizations.

- **Interactive System Tray**:
  - Tooltip and dynamic header with real-time transfer speed and percentage.
  - Quick pause menu with presets (30m, 1h, 2h, until tomorrow at 08:00,
    indefinite).
  - Quick action "⚡ Sincronizza adesso".
  - "File recenti" submenu enriched with "📄 Apri file" and "📁 Mostra nella
    cartella".
- **NAS Resource and Status Monitoring**:
  - New dedicated panel in the Status tab with connection status (LAN/SSH),
    real-time NAS activity (A riposo, In upload, In sync da altro client).
  - NAS disk usage bar and real-time space monitoring via an extension of
    `--diagnostics`.
  - Sync progress bar visible during an active transfer.
- **Enhanced Conflict Center**:
  - Side-by-side comparison of metadata (size, date/time, source device) with
    automatic suggestion.
  - New explicit buttons: `Mantieni Originale`, `Usa Alternativa` and
    `Conserva entrambe` (`keep_both`) to archive the copy without data loss.
- **Dev Exclusions & Performance Optimization**:
  - Added `.venv`, `venv`, `__pycache__`, `node_modules`, `*.pyc`, `*.pyo`,
    `*.swp` to `DEFAULT_SYSTEM_EXCLUDES`.
  - Pruning of excluded directories during local scanning (`os.walk`) and
    skipping SHA-256 hash recalculation for files identical by mtime and size.
  - rsync preflight timeout made dynamic at 180s to prevent deletion stalls on
    low-power NAS.
- **Process Stability**:
  - Linked `inotifywait` lifecycle to the client process via
    `prctl(PR_SET_PDEATHSIG, SIGTERM)` on Linux, eliminating orphan process
    leaks.
  - Fixed ResourceWarning for pipe closing in `rsync_ops.py`.

## 1.24.1 - 2026-10-23

Automatic maintenance on the NAS side (server 3.23.0).

- The daemon's hourly pass now also runs `maintain_state_files`: it compacts
  the journal when it exceeds `JOURNAL_MAX_BYTES` (default 10 MB) **or**
  `JOURNAL_MAX_LINES` (default 50,000 lines), instead of waiting only for a push
  or an export; rotates `events.jsonl` when it exceeds `EVENTS_MAX_BYTES`
  (default 5 MB); deletes `server.log.1` and `events.jsonl.1` older than
  `LOG_RETENTION_DAYS` (default 30 days).
- Cleanup of temporary files left by an interrupted command (`prune-*`,
  `fs-want.*`, `fs-match.*`, `manifest.tsv.tmp.*`, `transfer-journal.tsv.*`):
  only after `STATE_TEMP_MAX_AGE_HOURS` (default 24 hours), so an in-progress
  command is never touched.
- `--status`, `--diagnostics` and `--print-config` expose sizes and thresholds
  for journal, logs and events; `server.conf.example` documents the new keys.
- Note: `manifest.tsv` is not a log and must not be deleted/rotated: it is the
  compact repository snapshot (about 8 MB in the current repository). The
  journal is `transfer-journal.tsv`, normally a few bytes after compaction.

## 1.24.0 - 2026-10-23

This release makes visible and manageable what was previously hidden, and
removes useless work from the NAS.

- **Conflicts truly protected:** fixed `CONFLICT_GLOB`. The old pattern
  contained spaces and `rsync` did not apply it as a single rule, so mirror
  `--delete-after` deleted conflict copies after a few minutes. The pattern is
  now `*conflitto*` and a test really runs `rsync` on temporary directories to
  prevent the bug from returning.
- **Conflict Center 2.0:** table with size, date and source device; path filter;
  recommended version preselected (newest content); diff preview for text
  files; metadata and clear messages for binaries; multi-select and "Risolvi
  selezionati (mantieni originale)"; badge in the Conflitti tab, in the tray and
  in the status card.
- **Safer and more responsive resolution:** promotion of the chosen version is
  an atomic rename (no double copy of the file), runs in the background, uses
  the transfer gate and cleanup of copies on the NAS happens under a single
  lease (`browse_delete_many`) instead of one lock per file. Conflict scanning
  uses `os.walk` with pruning of internal directories and does not rewrite the
  database when the group has not changed.
- **Anti conflict-storm guard:** after 3 conflicts for the same path in an hour,
  a single stable name is reused, so a continuously changing build tree does
  not accumulate dozens of full copies. New `conflict_storm_limit` and
  `conflict_storm_window_seconds` keys.
- **Authoritative mirror folders:** mirror destination subfolders are no longer
  downloaded from the NAS nor turned into conflicts; the local source is
  authoritative. This fundamentally solves the case of a LaTeX/Git/build folder
  replicated every 5 minutes that generated repeated conflicts. Local deletions
  continue to propagate only when propagation is active.
- **Lighter NAS (server 3.22.0):** `--manifest-export` and `--manifest-get` are
  now read-only: they render the manifest+journal view in streaming and no
  longer rewrite the entire manifest on every read. Compaction remains tied to
  the journal threshold and tombstone cleanup has a daily watermark. Export
  takes a shared lock for consistency.
- **Lighter NAS (client):** adaptive health check (5 minutes when the NAS is
  stable), server update check every 5 minutes, queue preview at 5 minutes
  when the window is not visible, full reconciliation every 2 hours instead of
  15 minutes (can be forced with "Sincronizza tutto ora"), metrics at 30
  seconds by default. New "NAS-friendly" profile in Impostazioni.
- **Configurable rsync compression:** automatic (disabled on direct LAN path,
  enabled on WAN/bastion), always on or always off. Less CPU on the NAS on fast
  networks.
- **Quick exclusion profiles:** LaTeX/documents, development/build, Office and
  system/NAS, addable with one click and removable individually. Designed to
  stop churn from `.aux`, `.log`, `.idx`, `.synctex.gz`, `.git/`,
  `node_modules/`, `build/` and similar.
- **More readable Status:** the main tab shows only what is needed day to day;
  lock, watcher, queue and pending are under "Mostra dettagli tecnici". Open
  conflicts appear as an actionable problem.
- **External folders:** new note explaining the "la sorgente è autoritativa"
  contract and deletion behavior.

## 1.23.15 - 2026-10-22

- Fixed the **Conflitti** tab remaining empty: conflict copies where the local
  version wins were created only on the NAS and not downloaded, so the local
  scan could not list them. The copy is now kept locally too (and,
  symmetrically, the losing local version too), so conflicts are always visible
  and resolvable from the client.
- New **"Elimina copie"** button in the Conflitti tab: moves all alternative
  versions to history without touching the original file.
- Conflict resolution and deletion also remove the copies from the NAS (in NAS
  history), so they do not reappear in archive mode.
- Mirrors exclude `(conflitto da ...)` copies: their `rsync --delete` no longer
  deletes them from the replicated folder before they can be reviewed.

## 1.23.14 - 2026-10-15

- New **per-file history**: from the History tab, "Versioni del file…" opens a
  timeline of the selected file that merges local and NAS versions, with direct
  restore.
- New **restore from conflict**: in the Conflitti tab, "Ripristina versione…"
  opens the history of the conflicted file and restores an earlier version as
  the original; conflict copies are moved to local history and the restored
  version is marked for sync.

## 1.23.13 - 2026-10-15

- New feature: **folder selection for syncing** (selective sync). From the
  Settings tab, "Scegli cartelle…" shows the tree of subfolders of the NASBox
  folder with checkboxes: unchecked folders stay out of syncing in both
  directions. The choice is anchored to the path (a folder with the same name
  elsewhere is not touched) and coexists with manual patterns. Excluding a
  folder does not delete what was already synced.

## 1.23.12 - 2026-10-15

- New feature: **sync scheduling**. In Settings you can define recurring
  windows (days + time) during which NASBox stays paused: it does not send, does
  not download, does not wait on the NAS and does not run mirrors. Windows can
  cross midnight (e.g. 22:00 → 07:00). Manual pause remains independent: the
  Pausa/Riprendi button and the tray reflect only the explicit pause, while the
  status shows the scheduled pause with the resume time. Useful for keeping the
  NAS free at night or during working hours.

## 1.23.11 - 2026-10-15

Reduced load on the NAS and improved client performance.

- Server 3.21.0: `--file-states-current`/`--file-states` searches for the
  requested paths in the manifest with a single `awk` instead of a pure-bash
  `while read` loop over the whole file. On a 67k-line/8.4 MB manifest that read
  cost ~10s per call, run once for every sync chunk; it is now under a second
  and significantly lightens every sync.
- Server 3.20.0: the hourly pruning pass no longer runs `date` once per file.
  Each version's timestamp is already in the name (UTC suffix) and is now
  converted to epoch with pure bash integer arithmetic; scanning a six-digit
  `.sync-trash` drops from minutes to a few seconds and system load from a fork
  storm to negligible. In addition, the pass records the oldest version seen
  and **skips the scan entirely** while no version can yet exceed retention
  (with a weekly safety limit): on a two-month archive with 90-day retention
  this means no scanning for weeks. Empty-folder cleanup runs only when the
  pass actually removed something, and `--wait-for-revision` no longer creates
  a subshell every second while waiting.
- Client: SSH multiplexing (ControlMaster) to reuse a single authenticated
  connection across the many short commands of a cycle. Fewer handshakes and,
  on the NAS, far fewer `sshd`/shell processes. Can be disabled in Impostazioni.
- Client: when the change feed confirms nothing has changed, pull no longer
  acquires the NAS lease nor repeats safety checks: eliminates the highest
  check cost of an idle client. The revision reported by the feed also avoids a
  redundant state read.
- Client: push chunks already known as "conservative" no longer attempt
  speculative staging planning (one lease and one batch of remote states less
  per chunk).
- Client: fixed quadratic growth in push. Staging candidate search and missing
  path resolution reread the entire baseline for every path; the baseline is
  now read once per pass.
- Client: SQLite state uses a persistent connection per thread and caches
  `device_id`, eliminating an open/commit/close cycle per reconciled file and
  one for every device ID read.

## 1.23.6 - 2026-09-19

- Prevented an asynchronous NAS connection change during a push, pull or scan
  cycle from leaving the cycle with a `None` or inconsistent connection: the
  change is applied to the next cycle.
- Documented the safe procedure for cleaning up conflict copies, avoiding the
  creation of nested conflicts while a client is active.

## 1.23.5 - 2026-09-19

- Fixed the conflict loop where the winning NAS version was saved correctly but
  was not adopted on the original local file: the client now downloads/adopts
  the NAS version, updates the baseline and causality, and keeps the local
  version under a conflict name.
- Conflict copy names are deterministic by content: a retry of the same
  conflict does not create duplicate copies without limit.

## 1.23.4 - 2026-09-01

- Staging publish recognizes batches that already arrived on the NAS with
  identical content, treats them as completed and removes the private residue
  without reporting a publish still pending.

## 1.23.3 - 2026-08-31

- Fixed the binary payload of staging publish when causal versions are enabled,
  preventing the push cycle from failing.

## 1.23.2 - 2026-08-30

- Added urgent tray warnings when the NAS becomes unreachable or the server
  daemon does not respond, with deduplication per state transition.
- Added a notification when the NAS connection is restored and reduced the
  daemon health check to one minute.

## 1.23.1 - 2026-08-30

- Fixed the client push cycle: a guard on a not-yet-defined result caused
  `push tick failed` every second after startup.

## 1.23.0 - 2026-08-30

- Added causal versions per path in the manifest and journal, with fallback to
  previous protocols and time comparison for legacy servers.
- The local scheduler applies aging/fairness and publishes a persistent queue
  with active operation, waits and diagnostic identifiers.
- Added bidirectional, local-only, NAS-only and archive modes without
  propagation of remote deletions.
- Unambiguous local renames of files and directories use a journaled atomic
  operation on the NAS; directory events no longer stay in the queue.
- Improved resumption of interrupted transfers with deterministic staging,
  output backpressure and `--append-verify` limited to private staging.
- Added tests for causality, modes, rename, recovery and large transfers.

## 1.22.1 - 2026-08-30

- Made sync status immediate in the NAS Monitor with a simple indicator for
  activity, queue, waiting and no transfers.

## 1.22.0 - 2026-08-30

- Added the remote change feed: clients wait for the manifest revision without
  continuously scanning the NAS tree, keeping polling as a fallback for legacy
  servers or connections.
- Remote mutations verify that the global lease belongs to the device sending
  the journal, deletion, staging publish or Browse operation.
- Added the NAS Monitor with aggregated read-only metrics, CPU/I/O counters,
  rolling charts and diagnostics for lock, queue, journal and manifest.
- Old staging not referenced by recoverable transactions is cleaned up with a
  per-pass limit, without interfering with active uploads.
- Restored the client test foundation, added protocol contracts, isolated
  fixtures, recovery tests and a load harness without real data.

## 1.21.4 - 2026-08-23

- Preview can no longer precede a local push: a sync request, a detected change
  or a durable queue suspends the dry-run until the real batch has been
  processed.
- Full scans save resolved paths in the durable queue; after a restart preview
  and push can no longer diverge by showing uploads that are not actually
  planned.

## 1.21.3 - 2026-08-23

- New-file-only batches use up to 500 paths per staging cycle, reducing SSH
  connections and repeated preflight during large imports. Already existing or
  unexpected paths keep conservative 100-file chunks.

## 1.21.2 - 2026-08-23

- At startup or after the watcher is recreated, a non-empty local folder
  requires a durable push reconciliation. Differences already present before
  startup can no longer appear in the preview without entering the real upload
  queue.

## 1.21.1 - 2026-08-23

- Fixed staging publish on NAS with second-precision `stat`: sub-second local
  timestamps are compared and stored at the available precision, without
  leaving unpublished private batches.

## 1.21.0 - 2026-08-23

- Batches consisting exclusively of new files are uploaded to private staging
  on the NAS without holding the global lock. Final publish verifies that
  destinations are still absent, moves the files and records a single atomic
  journal under a short lease.
- Publish has durable markers and crash recovery during marker, move or
  journal; it never overwrites a path that appeared in the meantime and keeps
  staging for retry when it cannot complete safely.
- Staging is excluded from sync, Browse and retention; an empty one after a
  successful publish is removed without blocking the transfer.

## 1.20.0 - 2026-08-23

- Remote checks reuse the digest already in the manifest when size and mtime on
  the NAS match; an external modification still requires a full SHA-256. Batches
  of many small files thus avoid thousands of redundant hashes.
- Targeted transfers do not run a second rsync checksum after the reconciliation
  plan: they only force already verified paths, without losing protection
  against conflicts.
- A push yields the local turn between already completed chunks, allowing
  pulls, mirrors and previews on the same PC to advance without waiting for the
  whole batch.
- The Transfers tab shows the real phase of the work. The NAS lease also exposes
  owner, phase and counters in `--status`/`--print-config`, to distinguish
  waiting, verification, transfer and commit.
- Strengthened recovery tests for NAS renames: a crash after the journal does
  not restore or lose the already moved file.

## 1.19.5 - 2026-08-23

- After an update started by the service, the client exits with a code that
  makes systemd restart with a new process. Avoids incomplete restart of the
  already running client, observed on client 122.

## 1.19.4 - 2026-08-23

- Local history cleanup now runs in the background: the window stays usable and
  shows progress during scanning, deletions and removal of empty directories.

## 1.19.3 - 2026-08-23

- An absent path adopted after a Browse deletion is no longer interpreted as an
  upload to record, avoiding retries and journaling errors after a remote
  removal.

## 1.19.2 - 2026-08-23

- NAS pruning no longer holds the transfer lock while scanning history: Browse
  and syncs remain available even with a very large history.
- Queued requests for the NAS lock time out correctly instead of remaining
  blocked indefinitely; the related ticket is removed on SSH close.
- A local deletion can remove from the NAS content identical to the baseline
  even if the NAS timestamp differs; content divergences remain protected.
  Deletions rejected by the NAS are no longer retried in a continuous loop.

## 1.19.1 - 2026-08-23

- Mirrors reject dangerous destinations and symlinks pointing outside the
  NASBox folder, avoiding accidental deletions during `rsync --delete`.
- Copies created to resolve conflicts and uploads completed before a crash are
  now recorded in the remote journal and distributed to the other PCs.
- Browse delete and rename operations on the server are recoverable after a
  crash and verify list writing for the journal.
- The menu launcher correctly replaces the NASBox service hidden in the tray
  with the visible interface.

## 1.19.0 - 2026-08-22

- Checked deletions on the server use atomic transactions with recovery after a
  crash between the move to trash and the journal.
- Push, pull and preview now share a global queue on the NAS with priority
  tickets, avoiding independent and closely spaced retries between different
  clients.

- Sync no longer stalls when a deleted folder leaves an empty directory on the
  NAS: those paths are ignored instead of interrupting the whole cycle with a
  "not a regular file" error.

- Replaced the proprietary license with the European Union Public Licence
  version 1.2 (EUPL-1.2).

## 1.18.1 - 2026-08-22

- Added a kernel-based local instance lock: a second client launch, manual or
  via systemd, exits before creating workers or NAS connections.

## 1.18.0 - 2026-08-22

- Files eligible for push must remain stable for a local interval shared by the
  batch; those still being written stay pending without using the NAS lock.
- Push, pull, mirror and preview go through a priority local scheduler, with
  real work favored over previews.
- Conflicts have persistent SQLite groups and a resolution that puts the
  original path back in the pending queue before propagation.
- The remote lock publishes device, host and acquisition time in the same SSH
  session, without a second query after contention.
- Added opt-in failpoints and subprocess tests to verify crashes after the
  move to trash.

## 1.17.0 - 2026-08-22

- Push, pull and preview queue share a backoff cooldown after NAS lock
  contention, avoiding independent and closely spaced retries.
- Status shows the number, age and last deferral reason of the persistent
  queue.
- Mirror watchers respect the same transfer exclusions, including `.git/` when
  configured.

## 1.16.1 - 2026-08-22

- Watcher events concerning only directories or non-transferable paths are
  removed from the pending queue without trying to acquire the NAS lock,
  avoiding closely spaced retry cycles during Git or similar operations.

## 1.15.2 - 2026-08-22

- A destructive pull no longer deletes new or unsent local changes when the
  watcher has not yet recorded the event: the client verifies the local
  baseline and defers the pull to the push.
- Restored and redistributed the `basicF-ITA` folder after the erroneous
  deletion caused by the race between a push blocked on the NAS lock and a
  remote pull.

## 1.16.0 - 2026-08-22

- Local changes are recorded in a persistent SQLite queue and remain to be sent
  even after lock contention, network error or restart.
- Added the **Conflitti** tab, which groups alternative versions, highlights
  cases to review and lets you choose which one to keep. Discarded versions end
  up in the recoverable local history.
- Added `TODO.md` with safety and efficiency features to reconsider later,
  without implicitly introducing them in the release.

## 1.15.1 - 2026-08-21

- Pull verifies manifested paths before using `--files-from` and conditionally
  repairs stale entries after an external deletion, avoiding infinite retries
  with rsync code 23.
- The Log tab shows a readable summary of rsync errors and keeps the full
  detail in the row's tooltip.

## 1.15.0 - 2026-08-21

- The Status tab shows whether change detection uses `inotify` or periodic
  scanning, highlighting the possible performance impact.
- Transfers deferred because of NAS lock contention are distinguished from
  unexpected lock errors; errors are also presented as SSH connection or rsync
  transfer when the detail allows it.

## 1.14.1 - 2026-08-21

- The systemd service keeps the client non-interactive even when it inherits a
  graphical session: the main window stays hidden and startup errors are
  logged without opening modal dialogs.

## 1.14.0 - 2026-08-21

- The client's systemd service shows no interactive dialogs during startup and
  automatically uses the offscreen Qt backend when it starts before the
  graphical session.
- Service automatic updates are installed without interactive confirmation and
  the NAS lock is shown with duration and owner when available.
- Server pruning is limited to a maximum number of versions per pass,
  preventing a very large history from monopolizing the lock for too long.
- Updated the required server protocol to version 3.11.0.

## 1.13.0 - 2026-08-21

- The server daemon no longer terminates valid transfers just because the
  global lock is old: `flock` is released when the SSH session closes.
- History pruning respects the global lock and is deferred during an active
  transfer.
- Cancellations, deletions from Sfoglia NAS and renames update the journal only
  after the filesystem move succeeds, with rollback if the journal cannot be
  written.
- Sfoglia NAS and external mirrors share coordination with push and pull;
  mirrors use interruptible transfers and delayed updates.
- Push imports release the remote lock between chunks and retries after
  contention use backoff with jitter.
- Updated the required server protocol to version 3.10.0.

## 1.12.1 - 2026-08-19

- Fixed the `name 'updater' is not defined` error when clicking the version in
  the header: the `updater` import was missing in `main_window.py`.

## 1.12.0 - 2026-08-19

- Added the **Cartelle esterne** tab: folders that live OUTSIDE the NASBox
  folder (e.g. the working folder) are automatically replicated inside NASBox,
  and from there they end up on the NAS and on the other PCs through the normal
  sync cycle.
- The mirror is one-way: the source folder remains authoritative and changes
  made to the copy elsewhere are overwritten on the next pass. Copies update
  almost immediately (inotify detection) with a safety re-sync every 5 minutes.

## 1.11.2 - 2026-08-16

- Made explicit the exit code used by `flock` when the NAS lock stays busy
  until timeout, preventing normal contention from being interpreted as a
  technical error.

## 1.11.1 - 2026-08-16

- Normal waiting for the NAS lock held by another PC is no longer presented as
  an error: NASBox explains that the sync was deferred, that no data was lost
  and that it will retry automatically.
- Real SSH or lock-support errors remain distinct and visible as problems to
  fix.

## 1.11.0 - 2026-08-16

- Added the full graphical wizard on the PC for local folder, SSH connection
  and server detection on NAS managed via shell only.
- The home separates connection, queue and transfers, shows the last sync and
  collects problems with corrective actions.
- Unified settings saving and made the layout usable on smaller windows and
  screens.
- Conflict cleanup lets you review and select files and moves them to the
  recoverable local history instead of deleting them directly.
- Simplified History, added explicit refresh and a clearer distinction between
  local and NAS versions.
- Made the Log filters readable and complete; added search, breadcrumbs and
  context menu to Sfoglia NAS.
- Corrected the meaning of remote retention `0`: versions are not deleted
  automatically.
- Added GitHub workflows for AppImage, Debian package and reproducible client
  update bundle.

## 1.10.35 - 2026-08-09

- Ignored in the queue local deletions of paths that no longer exist.

## 1.10.34 - 2026-08-09

- The transfer queue uses the NAS manifest and journal instead of two full
  `rsync --dry-run` scans at every interval.
- Pulls without new journal transactions no longer rerun `rsync`; a periodic
  full reconciliation remains to detect legacy or manual NAS changes.

## 1.10.33 - 2026-08-09

- Avoided full scans of the local tree during previews when the watcher has
  already detected the changed paths.
- Limited hash parallelism in full reconciliations to avoid CPU spikes and
  keep the desktop responsive.

## 1.10.32 - 2026-08-09

- Fixed the `Path is not defined` error during manual installation of client
  updates.

## 1.10.31 - 2026-08-09

- Made all columns of the Log table manually resizable.
- Set more readable initial widths for time, action, path and detail.

## 1.10.30 - 2026-08-08

- Removed just-completed files from the queue, keeping the original sequential
  numbering for files still waiting.

## 1.10.29 - 2026-08-08

- Restored sequential numbering of the queue: each file keeps its position,
  even when completed items are moved to the bottom.

## 1.10.28 - 2026-08-08

- Fixed the Transfers queue: numbering follows the displayed order and
  progress does not reach 100% while the last file is still in progress.

## 1.10.27 - 2026-08-08

- The Transfers queue sorts in-progress and pending items at the top, leaving
  completed ones at the bottom to make progress visible.
- In the Log tab `Percorso` uses the main space and `Dettaglio` stays compact.

## 1.10.26 - 2026-08-08

- Widened the main window and made the Log table more readable: path and
  detail now share the available space.

## 1.10.25 - 2026-08-08

- The update check stays on the same line as the version and runs
  automatically at most once an hour.
- The `sync-daemon` folder is excluded entirely from syncing, avoiding
  conflicts between package files and copies on the NAS.

## 1.9.0 - 2026-08-08

- New "Sfoglia NAS" tab: browses the remote folder as it is on the NAS,
  downloads individual files, renames or deletes files/folders. Renames and
  deletions always go through the same NAS trash/retention used by syncing
  (never a direct deletion) -- requires server package >= 3.8.0 (new commands
  `--browse-list`, `--browse-delete`, `--browse-rename`).
- rsync now automatically detects if the NAS uses a very old version
  (< 3.2.4) and in that case adds `--old-args`, avoiding a known bug of remote
  path corruption when client and NAS have very different rsync versions.
- The client installer (`install.sh`) now offers to copy the public SSH key to
  the NAS/bastion automatically (asks for the password once, never saved)
  instead of requiring manual `ssh-copy-id` in another terminal.
- Fixed a retry loop without backoff in PullWorker on fast-failing errors (it
  could retry every ~1s instead of respecting the configured interval).
- The local watcher now also detects in-progress writes (`modify`), not only
  file open/close: avoids starting an upload halfway through a slow write on a
  large file.
- The local volume check now also blocks non-destructive syncs if the local
  marker is missing but the repository was already associated, instead of
  silently skipping the check.
- Checksum calculation for a full sync (e.g. after copying a very large
  folder) now uses multiple threads in parallel instead of reading one file at
  a time.
- Realigned `server/sync-daemon-server.sh` in the repository with the version
  actually in use on the NAS (it was about two versions behind).

## 1.6.0 - 2026-08-07

- Added the repository UUID marker on the NAS (`.nasbox-root`), created by the
  server wizard and verified by the client.
- The client records the filesystem of the local folder outside the synced
  tree and blocks destructive operations if the volume changes or the NAS
  repository is not verified.
- Added deletion preflight and a limit on anomalous batches.
- Added explicit SSH host key verification with a dedicated `known_hosts`.
- Local deletions keep a tombstone in the sync state to distinguish absence,
  deletion and files never synced.
- Added protection for the local-modification/remote-deletion conflict.

## 1.5.6 - 2026-08-07

- Fixed the quit dialog being hidden when NASBox exits from the tray.
- Quit also interrupts the SSH session waiting for the NAS lock.

## 1.5.5 - 2026-08-07

- Added a percentage progress bar for the queue in the Speed panel.

## 1.5.4 - 2026-08-07

- Limited queue rendering to 500 rows to keep the interface responsive during
  very large syncs.

## 1.5.3 - 2026-08-07

- Transfers shows a summary of the last completed cycle even when the queue
  finishes before the preview.

## 1.5.2 - 2026-08-07

- Fixed manual sync being blocked by conflict checking across the entire local
  tree.
- The queue shows when it is waiting for the NAS lock held by another sync.
- Added real-time status and progress for transfers.

## 1.5.1 - 2026-08-07

- Manual sync also forces a check of local changes.
- Added visible feedback when requesting a sync and when closing the app.
- Added multi-select for restore and deletion in the local trash.
- Added project preparation for publication on GitHub with a non-commercial
  source-available license.

## 1.5.0

- Initial release of the NASBox graphical client and server package 3.4.0.
