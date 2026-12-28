# Notizie automatiche

`notizie.py` legge i feed RSS, fa scegliere e riassumere gli articoli a un modello
linguistico e ti mostra le bozze. Quelle che approvi finiscono sul sito, con il
link alla fonte. Serve Python 3.11 o successivo, senza altri pacchetti.

Al modello arrivano solo il titolo e un estratto dell'articolo, al massimo 1.500
caratteri. Sul sito non finiscono né il testo integrale né le foto.

## Prima volta

Dalla cartella `notizie`, con il sito già compilato (`make build`):

    python3 notizie.py fonti       # controlla i feed, non costa nulla
    ../macchinazero -bot notizie   # crea l'account che pubblica, una volta sola
    python3 notizie.py chiave      # incolla la chiave API, non si vede
    python3 notizie.py confronta   # facoltativo: più modelli sugli stessi 10 articoli
    python3 notizie.py raccogli
    python3 notizie.py approva     # tiene accesa la pagina di approvazione

In un altro terminale `python3 notizie.py link` mostra l'indirizzo da aprire.

La chiave si salva in `llm.key`, leggibile solo da te ed esclusa da Git. Imposta
anche un limite di spesa sul sito del fornitore.

Lo script usa il `REDIS_URL` del sito. `make demo` usa un Redis temporaneo in
`/tmp/macchinazero.*/redis.sock`: per provare lì imposta `REDIS_URL` con quel
percorso e in `notizie.toml` scrivi `comando = ["../macchinazero", "-demo"]`.
Al riavvio della demo le notizie pubblicate si perdono.

## Approvare

Ogni bozza ha i pulsanti Pubblica e Scarta, e Modifica per correggere il testo.
Un riquadro giallo segnala numeri che non compaiono nell'estratto della fonte:
controllali prima di pubblicare. In fondo ci sono gli articoli scartati dall'AI,
con il motivo.

Per usare la pagina dal telefono, in `notizie.toml` metti in `[pagina]` l'indirizzo
LAN del computer. Il link contiene la chiave della pagina: non condividerlo. La
connessione non è cifrata, quindi usala solo sulla rete di casa e non aprirla su
Internet. Per cambiare la chiave elimina `pagina.key` e riavvia la pagina.

Quando ti fidi delle scelte, metti `approvazione = false`: le notizie escono da
sole, tranne quelle con un avviso.

Dopo aver cambiato il filtro puoi far rivalutare gli scarti dell'AI ancora nei feed:

    python3 notizie.py riesamina --fonte "Bikepacking.com"   # senza --fonte, tutte
    python3 notizie.py raccogli

## Farlo girare da solo

I file in `systemd/` raccolgono le notizie ogni tre ore, dalle 7 alle 22, e
tengono accesa la pagina. Controlla prima il percorso e `REDIS_URL` nei due file
`.service`.

    mkdir -p ~/.config/systemd/user
    cp systemd/* ~/.config/systemd/user/
    systemctl --user daemon-reload
    systemctl --user enable --now notizie-raccogli.timer notizie-approva.service
    loginctl enable-linger

Per vedere che cosa ha fatto: `journalctl --user -u notizie-raccogli` e
`python3 notizie.py stato`, che stima anche la spesa degli ultimi 30 giorni.

## Limiti

- `max_analisi_al_giorno` ferma le richieste al modello, quindi la spesa.
- Il sito accetta 20 post automatici in 24 ore. Gli altri restano in coda.
- Se il modello non risponde, gli articoli si riprovano al giro dopo.
- Le bozze non approvate scadono dopo 5 giorni.

## Fonti

Le fonti sono in `notizie.toml`. Prima di aggiungerne una leggi le sue condizioni
d'uso. Verifica del 28/12/2026:

| Fonte | Feed | Condizioni trovate |
|---|---|---|
| Vaielettrico | funziona | Copyright, nessuna regola sul riuso trovata in home page |
| InsideEVs Italia | funziona | I termini vietano di copiare e ripubblicare i contenuti: chiedere prima di aprire il sito |
| Bikeitalia | funziona | Copyright. robots.txt vieta l'addestramento di AI e ammette le risposte AI |
| BiciLive | funziona | Copyright, nessuna regola sul riuso trovata in home page |
| Bikepacking.com | funziona, in inglese | Vietato estrarre contenuti dalle pagine. Il feed è pubblico e senza condizioni proprie |
| SportOutdoor24 | funziona, sospesa | Riproduzione solo con autorizzazione scritta |
| Electrive | funziona, sospesa | Vietato inserire i contenuti in servizi online senza consenso scritto. robots.txt esclude i riassunti AI dall'uso per la ricerca |
| FIAB | funziona | Nessuna regola in home page |
| RFI (ferrovie) | solo titoli, esclusa | Riproduzione solo con consenso, salvo citazione |
| SiViaggia | funziona, esclusa | Vieta la riproduzione e l'estrazione dei contenuti con l'AI (art. 70-quater) |
| Life in Travel | nessun feed con articoli | Serve un'autorizzazione scritta |
| EuroVelo | nessun feed trovato | Testi riproducibili citando la fonte, foto escluse |
| Electroverse | nessun feed trovato | Nessuna regola sul riuso nei termini |
| greenMe | esclusa | Solo uso personale e non commerciale |

Un feed pubblico non è un permesso di riuso. Prima di aprire il sito conviene
scrivere alle fonti e far controllare l'uso dei riassunti a un professionista.

## Prove

    python3 -m unittest discover notizie

Feed, modello e sito sono finti: non servono chiavi e non si spende nulla.
