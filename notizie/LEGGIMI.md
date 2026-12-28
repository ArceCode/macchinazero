# Notizie automatiche

`notizie.py` legge i feed RSS, fa scegliere e riassumere gli articoli a un modello
linguistico e consegna le bozze al sito. Quelle che un moderatore approva escono
in Home, con il link alla fonte. Serve Python 3.11 o successivo, senza altri pacchetti.

Al modello arrivano solo titolo, indirizzo, date e un estratto dell'articolo, al
massimo 1.500 caratteri. Sul sito non finiscono né il testo integrale né le foto.

## Prima volta

Dalla cartella `notizie`, con il sito già compilato (`make build`):

    python3 notizie.py fonti       # controlla i feed, non costa nulla
    ../macchinazero -bot notizie   # crea l'account che pubblica, una volta sola
    python3 notizie.py chiave      # incolla la chiave API, non si vede
    python3 notizie.py confronta   # facoltativo: più modelli sugli stessi 10 articoli
    python3 notizie.py raccogli    # poi apri /bozze sul sito

La chiave si salva in `llm.key`, leggibile solo da te ed esclusa da Git. Imposta
anche un limite di spesa sul sito del fornitore.

Lo script usa il `REDIS_URL` del sito. `make demo` usa un Redis temporaneo in
`/tmp/macchinazero.*/redis.sock`: per provare lì imposta `REDIS_URL` con quel
percorso e in `notizie.toml` scrivi `comando = ["../macchinazero", "-demo"]`.
Al riavvio della demo le notizie pubblicate si perdono. Le bozze ancora da approvare
tornano al `raccogli` successivo.

## Approvare

Le bozze sono sul sito, nella pagina `/bozze`. La vede solo chi modera la Home: i
fondatori del sito, come `operator`, e gli admin che nominano. Dopo l'accesso un
avviso in alto dice quante notizie aspettano. Il link è anche nella pagina Account.

Ogni bozza ha i pulsanti Pubblica e Scarta, e Modifica per correggere il testo.
Un riquadro segnala i numeri che non compaiono nell'estratto della fonte e le date
future che la fonte cita e la bozza no: controllali prima di pubblicare. Le bozze scartate si possono ripristinare in fondo alla
pagina. Se due moderatori scelgono insieme, vale la prima scelta.

`raccogli` consegna le bozze e legge le decisioni prese sul sito, quindi `stato` è
aggiornato all'ultimo giro. Le bozze che erano nella vecchia pagina di approvazione
passano al sito da sole al primo `raccogli`, quelle già scartate no.

`python3 notizie.py scarti` mostra gli articoli scartati dall'AI, con il motivo.

Quando ti fidi delle scelte, metti `approvazione = false`: le notizie escono da
sole, tranne quelle con un avviso.

Dopo aver cambiato il filtro puoi far rivalutare gli scarti dell'AI ancora nei feed:

    python3 notizie.py riesamina --fonte "Bikepacking.com"   # senza --fonte, tutte
    python3 notizie.py raccogli

## Farlo girare da solo

I file in `systemd/` raccolgono le notizie ogni tre ore, dalle 7 alle 22, e tengono
acceso `notizie.py ascolta`, che serve al pulsante Raccogli notizie di `/bozze`.
Controlla prima il percorso e `REDIS_URL` nei due file `.service`.

Il pulsante lascia solo una richiesta: il sito non avvia programmi e non conosce la
chiave API. Lo script la vede entro due secondi e raccoglie. La pagina mostra se una
raccolta è in corso, com'è andata l'ultima e quante analisi restano per oggi. Due
raccolte non si sovrappongono mai, neanche con quella automatica, e quelle a mano
contano nello stesso `max_analisi_al_giorno`.

    mkdir -p ~/.config/systemd/user
    cp systemd/* ~/.config/systemd/user/
    systemctl --user daemon-reload
    systemctl --user enable --now notizie-raccogli.timer notizie-ascolta.service
    loginctl enable-linger

Per vedere che cosa ha fatto: `journalctl --user -u notizie-raccogli -u notizie-ascolta` e
`python3 notizie.py stato`, che stima anche la spesa degli ultimi 30 giorni.

## Limiti

- `max_analisi_al_giorno` ferma le richieste al modello, quindi la spesa.
- Il sito accetta 20 post automatici in 24 ore. Gli altri restano in coda.
- Se il modello non risponde, gli articoli si riprovano al giro dopo.
- Le bozze non approvate scadono dopo 5 giorni.

## Fonti

Le fonti sono in `notizie.toml`. Prima di aggiungerne una leggi le sue condizioni
d'uso. Verifica del 28/12/2026:

**Permettono il riuso citando la fonte (attive)**

| Fonte | Lettura | Condizioni |
|---|---|---|
| Provincia di Trento, piste ciclabili | elenco delle notizie | [CC BY 4.0](https://www.provincia.tn.it/Informative/Note-legali-e-crediti) |
| EuroVelo | elenco delle notizie | [Testi riproducibili citando la fonte](https://en.eurovelo.com/terms-and-conditions), foto escluse |
| Commissione europea, trasporti | feed | [CC BY 4.0](https://commission.europa.eu/legal-notice_en), indicando le modifiche |
| ECF, federazione europea dei ciclisti | elenco delle notizie | [Riproduzione permessa citando la fonte](https://www.ecf.com/en/-legal-statement/) |
| GOV.UK, solo ricarica elettrica e sentieri | feed di due ricerche | [Open Government Licence v3.0](https://www.gov.uk/help/terms-conditions), con la formula di citazione. Permette anche modifiche e uso commerciale |

Il credito richiesto si aggiunge da solo in fondo al riassunto.

**Nessuna regola sul riuso trovata, quindi incerte (attive, solo titolo e link)**

Con `solo_titolo = true` il sito pubblica un titolo scritto da noi e "Leggi
l'articolo su...", senza riassunto. Il modello legge comunque l'estratto per
scegliere la notizia. Un titolo uguale all'originale viene rifiutato.

| Fonte | Che cosa si è letto |
|---|---|
| Vaielettrico | Copyright in home page, nulla nella privacy policy |
| Bikeitalia | Copyright, nulla nella privacy policy. robots.txt vieta l'addestramento di AI e ammette le risposte AI |
| BiciLive | Copyright in home page |
| FIAB | Nessuna indicazione in home page |

**Vietano il riuso o chiedono un'autorizzazione (sospese o escluse)**

| Fonte | Motivo |
|---|---|
| InsideEVs Italia | I termini vietano di copiare e ripubblicare |
| Bikepacking.com | I termini vietano di estrarre contenuti |
| SportOutdoor24, Electrive, Life in Travel | Serve un'autorizzazione scritta |
| SiViaggia | Vieta anche l'estrazione con l'AI |
| greenMe | Solo uso personale e non commerciale |
| RFI, Regione Piemonte | Serve un consenso, salvo citazione |
| Regioni Lombardia e Toscana | Serve un'autorizzazione |
| Regioni Veneto e Sicilia, Bike in Umbria | Solo uso non commerciale |

**Riuso permesso, ma non aggiunte**

| Fonte | Licenza | Motivo |
|---|---|---|
| Ministero dei trasporti | CC BY 3.0 | Nel feed cantieri, PNRR e bonus: nulla per chi viaggia in bici o in elettrico |
| Regione Emilia-Romagna | CC BY 4.0 | Il feed mescola concorsi, welfare e agricoltura |
| GOV.UK, ministero dei trasporti e ufficio veicoli elettrici | OGL v3.0 | Statistiche, nomine e moduli per gli operatori |
| Commissione europea, clima | CC BY 4.0 | Quasi solo mercato delle emissioni e conferenze |
| weeklyOSM | CC0 | Rassegna per chi disegna le mappe, non notizie di viaggio |
| Statens vegvesen (Norvegia) | Testi citando la fonte | Quasi solo cantieri locali, in norvegese |

**Cercate per i viaggi a piedi e non aggiunte:** Provincia di Trento, turismo (quasi solo sci e
sport), itinerari culturali del Consiglio d'Europa (riunioni e cerimonie), associazione europea
degli escursionisti e Regione Lazio (nessuna regola sul riuso trovata).

**Da verificare meglio:** Ministero del Turismo (la frase sulla licenza parla di "dati", e il
feed riporta anche articoli di giornale), ministero francese dell'ecologia (note legali non
raggiungibili), ministero spagnolo dei trasporti (sito non raggiungibile), MITECO, Città
metropolitana di Bologna e osservatorio europeo EAFO (senza feed). Back on Track ed
Electroverse non hanno regole sul riuso.

Un feed pubblico non è un permesso di riuso. Prima di aprire il sito conviene
far controllare l'uso delle fonti a un professionista.

## Prove

    python3 -m unittest discover notizie

Feed, modello e sito sono finti: non servono chiavi e non si spende nulla.
