"""python3 -m unittest discover notizie

Feed, modello e sito sono finti e girano in locale: nessuna chiave, nessun costo.
"""
import contextlib
import email.utils
import http.server
import io
import json
import re
import sys
import tempfile
import threading
import time
import unittest
import unittest.mock
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import notizie as n

SITO = """import json, sys
from pathlib import Path
limite = Path(__file__).with_name('limite').exists()
esiti = Path(__file__).with_name('esiti')
esiti = json.loads(esiti.read_text()) if esiti.exists() else {}
bozze = '-draft' in sys.argv
if '-report-collection' in sys.argv:
    with open(Path(__file__).with_name('rapporti'), 'a') as f:
        f.write(sys.stdin.read() + chr(10))
    sys.exit()
with open(Path(__file__).with_name('ricevute'), 'a') as f:
    for riga in sys.stdin:
        p = json.loads(riga)
        f.write(riga)
        stato = esiti.get(p['url'], 'pending') if bozze else 'limit' if limite else 'published'
        print(json.dumps({'url': p['url'], 'status': stato, 'path': '/p/1'}))
"""

BUONA = {"pubblica": True, "motivo": "utile", "titolo": "Nuova ciclovia sul Garda",
         "riassunto": "Sul lago apre un tratto protetto di 12 km per chi pedala.", "tema": "bici", "zona": "veneto"}


def rss(voci):
    return ("<rss version='2.0'><channel>" + "".join(
        f"<item><title>{t}</title><link>{u}</link><description><![CDATA[{d}]]></description>"
        f"<pubDate>{email.utils.formatdate(q)}</pubDate></item>" for t, u, d, q in voci) + "</channel></rss>").encode()


class Prova(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.dir = Path(tmp.name)
        self.risposte, self.richieste, self.codice = [], [], 200
        self.feed = rss([("Garda, 12 km di pista", "https://a.example/1?utm_source=x", "<p>Aperti <b>12 km</b> di pista.</p>", time.time())])
        prova = self

        class Finto(http.server.BaseHTTPRequestHandler):
            def log_message(self, *a):
                pass

            def do_GET(self):
                self.send_response(200)
                self.end_headers()
                self.wfile.write(prova.feed)

            def do_POST(self):
                corpo = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
                prova.richieste.append((dict(self.headers), corpo))
                self.send_response(prova.codice)
                self.end_headers()
                r = prova.risposte.pop(0) if prova.risposte else BUONA
                r = r if isinstance(r, str) else json.dumps(r)
                if "output_config" in corpo:
                    d = {"content": [{"type": "thinking", "thinking": ""}, {"type": "text", "text": r}],
                         "usage": {"input_tokens": 100, "output_tokens": 20}}
                else:
                    d = {"choices": [{"message": {"content": r}}], "usage": {"prompt_tokens": 100, "completion_tokens": 20, "cost": 0.0001}}
                self.wfile.write(json.dumps(d).encode())

        s = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Finto)
        threading.Thread(target=s.serve_forever, daemon=True).start()
        self.addCleanup(s.server_close)
        self.addCleanup(s.shutdown)
        self.base = f"http://127.0.0.1:{s.server_port}"
        (self.dir / "sito.py").write_text(SITO)
        (self.dir / "llm.key").write_text("segreta\n")

    def cfg(self, approvazione=True, fornitore="anthropic", tetto=60):
        f = self.dir / "notizie.toml"
        f.write_text(f"""approvazione = {str(approvazione).lower()}
pausa_secondi = 0
max_analisi_al_giorno = {tetto}
[sito]
comando = ["{sys.executable}", "{self.dir}/sito.py"]
[llm]
fornitore = "{fornitore}"
modello = "prova"
confronto = ["uno/a", "due/b"]
url = "{self.base}/llm"
[[fonti]]
nome = "Prova"
feed = "{self.base}/feed"
""")
        return n.Impostazioni(f)

    def raccogli(self, cfg):
        with contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(io.StringIO()):
            n.raccogli(cfg)
        return self.righe(cfg)

    def righe(self, cfg):
        db = n.apri_archivio(cfg.archivio)
        try:
            return [dict(r) for r in db.execute("SELECT * FROM articoli ORDER BY id")]
        finally:
            db.close()

    def ricevute(self):
        f = self.dir / "ricevute"
        return [json.loads(r) for r in f.read_text().splitlines()] if f.exists() else []

    def test_elenchi_uguali_al_sito(self):
        go = (Path(__file__).resolve().parent.parent / "topics.go").read_text()
        temi, zone = (re.findall(r'"([^"]+)"', re.search(r"var %s = \[\]string\{(.*?)\}" % nome, go, re.S)[1])
                      for nome in ("themes", "zones"))
        self.assertEqual(temi, n.TEMI + ["altri-mezzi"])
        self.assertEqual(zone, n.ZONE)

    def test_configurazione_consegnata(self):
        cfg = n.Impostazioni(Path(__file__).with_name("notizie.toml"))
        self.assertTrue(cfg.approvazione)
        self.assertTrue(cfg.fonti and cfg.modello)

    def test_aspetta_approvazione_e_non_ripete(self):
        cfg = self.cfg()
        r, = self.raccogli(cfg)
        self.assertEqual((r["stato"], r["avviso"]), ("bozza", ""))
        self.assertEqual([b["title"] for b in self.ricevute()], [BUONA["titolo"]])
        self.feed = self.feed.replace(b"utm_source=x", b"utm_source=y")
        self.assertEqual(len(self.raccogli(cfg)), 1)
        self.assertEqual(len(self.richieste), 1)

    def test_formato_richieste(self):
        for fornitore in ("anthropic", "gemini", "openai", "openrouter"):
            cfg = self.cfg(fornitore=fornitore)
            n.chiedi(cfg, "segreta", {"fonte": "F", "url": "https://a.example/routes/x", "titolo": "T", "estratto": "E"}, [])
        a, g, o, r = self.richieste
        self.assertEqual(a[0]["X-Api-Key"], "segreta")
        self.assertEqual(a[1]["output_config"]["format"]["type"], "json_schema")
        self.assertEqual(g[0]["Authorization"], "Bearer segreta")
        self.assertIn("max_tokens", g[1])
        self.assertIn("/routes/x", g[1]["messages"][1]["content"])
        self.assertIn("max_completion_tokens", o[1])
        self.assertTrue(r[1]["response_format"]["json_schema"]["strict"])

    def test_confronto(self):
        cfg = self.cfg(fornitore="openrouter")
        self.risposte = [BUONA, "non so"]
        with contextlib.redirect_stdout(io.StringIO()):
            n.cmd_confronta(cfg)
        self.assertEqual([r[1]["model"] for r in self.richieste], ["uno/a", "due/b"])
        pagina = (self.dir / "confronto.html").read_text()
        self.assertIn(BUONA["titolo"], pagina)
        self.assertIn("risposta non valida", pagina)
        self.assertEqual(self.righe(cfg), [])

    def test_pubblica_da_solo_ma_trattiene_gli_avvisi(self):
        self.feed = rss([(f"Titolo {i} 12 km", f"https://a.example/{i}", "Testo", time.time()) for i in range(2)])
        self.risposte = [BUONA, {**BUONA, "riassunto": "Costa 99 euro."}]
        stati = [r["stato"] for r in self.raccogli(self.cfg(approvazione=False))]
        self.assertEqual(stati, ["pubblicata", "bozza"])
        self.assertEqual([("source" in r, r["theme"]) for r in self.ricevute()], [(True, "bici"), (False, "bici")])

    def test_limite_del_sito_lascia_in_coda(self):
        (self.dir / "limite").touch()
        cfg = self.cfg(approvazione=False)
        self.assertEqual(self.raccogli(cfg)[0]["stato"], "approvata")
        (self.dir / "limite").unlink()
        self.assertEqual(self.raccogli(cfg)[0]["stato"], "pubblicata")

    def test_tetto_giornaliero(self):
        self.feed = rss([(f"T{i}", f"https://a.example/{i}", "Testo", time.time()) for i in range(5)])
        self.raccogli(self.cfg(tetto=2))
        self.assertEqual(len(self.richieste), 2)

    def test_risposte_non_valide(self):
        self.risposte = ["non so"] * 3
        cfg = self.cfg()
        self.assertEqual(self.raccogli(cfg), [])
        self.raccogli(cfg)
        self.assertEqual(self.raccogli(cfg)[0]["stato"], "scartata_ai")

    def test_riesamina_solo_gli_scarti_della_fonte(self):
        self.feed = rss([(f"T{i} 12", f"https://a.example/{i}", "Testo", time.time()) for i in range(2)])
        self.risposte = [{"pubblica": False, "motivo": "no"}, BUONA]
        cfg = self.cfg()
        self.assertEqual([r["stato"] for r in self.raccogli(cfg)], ["scartata_ai", "bozza"])
        with contextlib.redirect_stdout(io.StringIO()):
            n.cmd_riesamina(cfg, "Altra")
            self.assertEqual(len(self.righe(cfg)), 2)
            n.cmd_riesamina(cfg, "Prova")
        self.assertEqual([r["stato"] for r in self.righe(cfg)], ["bozza"])
        self.assertEqual([r["stato"] for r in self.raccogli(cfg)], ["bozza", "bozza"])
        self.assertEqual(len(self.richieste), 3)

    def test_errori_del_modello(self):
        cfg = self.cfg()
        self.codice = 503
        self.assertEqual(self.raccogli(cfg), [])
        self.codice = 401
        with self.assertRaisesRegex(n.Errore, "401"):
            self.raccogli(cfg)
        self.codice = 200
        self.assertEqual(len(self.raccogli(cfg)), 1)

    def test_controlli_sul_testo(self):
        art = {"titolo": "Titolo", "estratto": "uno due tre quattro cinque sei sette otto nove dieci undici dodici tredici"}
        for campi in ({"riassunto": art["estratto"]}, {"tema": "auto"}, {"titolo": ""}, {"titolo": "x" * 141}, {"riassunto": None}):
            with self.assertRaises(ValueError):
                n.controlla(json.dumps({**BUONA, **campi}), art)
        self.assertEqual(n.controlla(json.dumps({**BUONA, "zona": "marte"}), art)["zona"], "")
        self.assertIn("12", n.controlla(json.dumps(BUONA), art)["avviso"])
        inglese = {"titolo": "Route", "estratto": "A 1,200 km route with 6.5% climbs"}
        italiano = {**BUONA, "riassunto": "Un percorso di 1.200 km con salite al 6,5%."}
        self.assertEqual(n.controlla(json.dumps(italiano), inglese)["avviso"], "")
        self.assertEqual(n.numeri("1,200 6.5 1,234.5 1,234,567 2026"), n.numeri("1.200 6,5 1.234,5 1.234.567 2026"))
        self.assertNotEqual(n.numeri("5,9"), n.numeri("59"))
        self.assertEqual(n.numeri("1.234,5"), {"1234.5"})
        self.assertFalse(n.controlla('```json\n{"pubblica": false, "motivo": "gara"}\n```', art)["pubblica"])

    def test_feed(self):
        ieri = time.time() - 30 * n.GIORNO
        self.feed = rss([("Vecchio", "https://a.example/v", "x", ieri), ("Js", "javascript:alert(1)", "x", time.time())])
        self.assertEqual(self.raccogli(self.cfg()), [])
        atom = b"""<feed xmlns='http://www.w3.org/2005/Atom'><entry><title>A</title><link href='https://b.example/1'/>
            <summary>S</summary><updated>2026-12-28T10:00:00+01:00</updated></entry></feed>"""
        a, = n.leggi_feed(atom)
        self.assertEqual((a["url"], a["estratto"], a["data"]), ("https://b.example/1", "S", 1798448400))
        for cattivo in (b"<html/>", b"no", b"<!DOCTYPE x [<!ENTITY a 'b'>]><rss/>"):
            with self.assertRaises(n.Errore):
                n.leggi_feed(cattivo)
        self.assertEqual(n.testo("<p>a &amp; b</p><script>x</script>c"), "a & b c")

    def test_pagine_senza_feed(self):
        trento = """<span class="card-meta">Mercoled\u00ec, 23 Dicembre 2026</span><br><a href="https://t.example/a" title="x">
            <h2 class="card-title"> Ciclovia &amp; lago </h2></a><p class="abstract">Lavori\n consegnati</p>
            <span class="card-meta">senza articolo</span>"""
        a, = n.leggi_pagina(trento.encode(), "trento")
        self.assertEqual((a["url"], a["titolo"], a["estratto"]), ("https://t.example/a", "Ciclovia & lago", "Lavori consegnati"))
        self.assertEqual(time.strftime("%F", time.gmtime(a["data"])), "2026-12-23")
        voce = """<article class="x"><a href="https://e.example/%d"><img><h%d>T%d</h%d> <div class="date">%s</div>
            <p class="excerpt">E</p></a></article>"""
        due = n.leggi_pagina((voce % (1, 1, 1, 1, "December 1, 2026") + voce % (2, 2, 2, 2, "Nov 5, 2026")).encode(), "eurovelo")
        self.assertEqual([(a["url"][-1], time.strftime("%F", time.gmtime(a["data"]))) for a in due],
                         [("1", "2026-12-01"), ("2", "2026-11-05")])
        ecf = """<a href="https://f.example/?newstype=1">News</a><div class="x"><a href="en/news/%s/"><div class="lazy-bg"></div>
            <div class="y">Nome Cognome  <i class="bi bi-dot"></i>%s</div><div class="tit4 text-black">Titolo %s </div>
            <div class="content-midtext gray" style="z">Estratto %s\n </div></a></div>"""
        due = n.leggi_pagina((ecf % ("a", "21 Dec 2026", "A", "A") + ecf % ("b", "4 Nov 2026", "B", "B")).encode(), "ecf",
                             "https://f.example/en/news/")
        self.assertEqual([(a["url"], a["titolo"], a["estratto"], time.strftime("%F", time.gmtime(a["data"]))) for a in due],
                         [("https://f.example/en/news/a/", "Titolo A", "Estratto A", "2026-12-21"),
                          ("https://f.example/en/news/b/", "Titolo B", "Estratto B", "2026-11-04")])
        self.assertIsNone(n.data_scritta("ieri"))
        with self.assertRaisesRegex(n.Errore, "cambiata"):
            n.leggi_pagina(b"<html></html>", "trento")

    def test_credito_e_archivio_precedente(self):
        cfg = self.cfg(approvazione=False)
        with contextlib.closing(n.apri_archivio(cfg.archivio)) as db:
            db.executescript("ALTER TABLE articoli DROP COLUMN credito")
        cfg.fonti[0]["credito"] = "Fonte: Ente, CC BY 4.0."
        self.raccogli(cfg)
        self.assertEqual(self.ricevute()[0]["summary"], BUONA["riassunto"] + " Fonte: Ente, CC BY 4.0.")
        with self.assertRaisesRegex(ValueError, "troppo lungo"):
            n.controlla(json.dumps({**BUONA, "riassunto": "a" * 595}),
                        {"titolo": "T", "estratto": "E", "credito": "Fonte: Ente"})

    def test_solo_titolo_e_link(self):
        cfg = self.cfg()
        self.assertEqual(self.raccogli(cfg)[0]["riassunto"], BUONA["riassunto"])
        cfg.fonti[0]["solo_titolo"] = True
        self.feed = rss([("Garda, 12 km di pista", "https://a.example/2", "Testo", time.time())])
        self.risposte = [{**BUONA, "titolo": "Garda: 12 km di pista!"}, {**BUONA, "riassunto": ""}]
        self.assertEqual([r["riassunto"] for r in self.raccogli(cfg)], ["Leggi l’articolo su Prova."])
        cfg.approvazione = False
        self.raccogli(cfg)
        self.assertEqual([(r["link_only"], r["summary"]) for r in self.ricevute() if "source" in r][-1],
                         (True, "Leggi l’articolo su Prova."))
        self.assertEqual([r["summary"] for r in self.ricevute() if "source" not in r], ["Leggi l’articolo su Prova."])

    def test_date_future(self):
        ora = n.calendar.timegm((2026, 12, 28, 12, 0, 0))
        art = {"fonte": "F", "url": "https://a.example/1", "titolo": "Nuove colonnine in autostrada", "data": ora - n.GIORNO,
               "estratto": "Le 8 colonnine entrano in funzione l'11 gennaio, dopo i lavori iniziati il 3 novembre."}
        with unittest.mock.patch.object(n.time, "time", lambda: ora):
            def avviso(riassunto, **campi):
                return n.controlla(json.dumps({**BUONA, "riassunto": riassunto}), {**art, **campi})["avviso"]
            self.assertIn("11 gennaio", avviso("Sono attive nuove colonnine."))
            self.assertNotIn("novembre", avviso("Sono attive nuove colonnine."))
            self.assertEqual(avviso("Le colonnine apriranno l'11 gennaio."), "")
            self.assertEqual(avviso("Le colonnine apriranno l'11 gennaio 2027."), "")
            self.assertIn("2026", avviso("Le colonnine apriranno l'11 gennaio 2026."))
            self.assertIn("2028", avviso("Apriranno l'11 gennaio 2027, le altre il 3 maggio 2028."))
            self.assertIn("2027", avviso("Apriranno l'11 gennaio 2027.", data=None))
            self.assertIn("11 gennaio", avviso("Sono attive.", estratto="They open on January 11th, 2027."))
            for passata in ("Aperte dall'11 gennaio 2026.", "Aperte dal 20 dicembre.", "Servono 3 settimane.", "Il 31 febbraio."):
                self.assertEqual(avviso("Sono attive.", estratto=passata), "")
            n.chiedi(self.cfg(), "segreta", art, [])
            n.chiedi(self.cfg(), "segreta", {**art, "data": None}, [])
        uno, due = [json.loads(r[1]["messages"][0]["content"]) for r in self.richieste]
        self.assertEqual((uno["oggi"], uno["pubblicato"]), ("2026-12-28 (lunedì)", "2026-12-27 (domenica)"))
        self.assertEqual(due["pubblicato"], "sconosciuta")

    def rapporti(self):
        return [json.loads(r) for r in (self.dir / "rapporti").read_text().splitlines()]

    def test_stato_della_raccolta(self):
        self.feed = rss([(f"T{i} 12", f"https://a.example/{i}", "Testo", time.time()) for i in range(3)])
        self.risposte = [BUONA, {"pubblica": False, "motivo": "no"}]
        cfg = self.cfg(tetto=2)
        cfg.fonti.append({"nome": "Rotta", "feed": "http://127.0.0.1:1/"})
        self.raccogli(cfg)
        r = self.rapporti()
        self.assertEqual([x["state"] for x in r], ["running"] * 4 + ["done"])
        self.assertEqual([(x["checked"], x["total"]) for x in r[1:4]], [(0, 3), (1, 3), (2, 3)])
        self.assertEqual((r[-1]["drafts"], r[-1]["discarded"], r[-1]["used"], r[-1]["limit"]), (1, 1, 2, 2))
        self.assertIn("Rotta", r[-1]["message"])
        self.assertIn("limite giornaliero: 1", r[-1]["message"])
        self.assertTrue(time.time() < r[-1]["resets"] <= time.time() + 25 * 3600)
        self.assertNotIn("segreta", json.dumps(r))

    def test_raccolta_fallita_senza_dettagli(self):
        self.codice = 401
        with self.assertRaisesRegex(n.Errore, "content"):  # La risposta del fornitore resta nel registro.
            self.raccogli(self.cfg())
        r = self.rapporti()[-1]
        self.assertEqual(r["state"], "failed")
        self.assertNotIn("content", r["message"])
        self.assertIn("401", r["message"])

    def test_raccolte_non_sovrapposte(self):
        cfg = self.cfg()
        with n.blocco(cfg, "raccolta"), contextlib.redirect_stderr(io.StringIO()):
            with self.assertRaises(n.Occupato):
                n.raccogli(cfg)
            self.assertEqual(n.main(["--config", str(cfg.percorso), "raccogli"]), 0)
        self.assertFalse((self.dir / "rapporti").exists())
        self.assertEqual(self.richieste, [])

    def test_ascolta(self):
        cfg = self.cfg()
        volte = []

        def finto(comando, **k):
            if comando[-1] != "-await-collection":
                return vero(comando, **k)
            volte.append(comando)
            if len(volte) == 3:
                raise KeyboardInterrupt
            return n.subprocess.CompletedProcess(comando, 1 if len(volte) == 1 else 0, "", "giù")
        vero = n.subprocess.run
        with unittest.mock.patch.object(n.subprocess, "run", finto), unittest.mock.patch.object(n.time, "sleep"), \
                contextlib.redirect_stdout(io.StringIO()), contextlib.redirect_stderr(io.StringIO()), \
                self.assertRaises(KeyboardInterrupt):
            n.cmd_ascolta(cfg)
        self.assertEqual([r["stato"] for r in self.righe(cfg)], ["bozza"])

    def test_decisioni_del_sito(self):
        self.feed = rss([(f"T{i} 12", f"https://a.example/{i}", "Testo", time.time()) for i in range(6)])
        cfg = self.cfg()
        cfg.fonti[0]["credito"] = "Fonte: Ente."
        self.assertEqual({r["stato"] for r in self.raccogli(cfg)}, {"bozza"})
        b = self.ricevute()[0]
        self.assertEqual((b["source"], b["original"], b["credit"], b["link_only"]), ("Prova", "T0 12", "Fonte: Ente.", False))
        self.assertAlmostEqual(b["expires"], time.time() + 5 * n.GIORNO, delta=60)
        esiti = ["published", "rejected", "expired", "duplicate", "pending", "full"]
        (self.dir / "esiti").write_text(json.dumps({f"https://a.example/{i}": e for i, e in enumerate(esiti)}))
        self.assertEqual([r["stato"] for r in self.raccogli(cfg)],
                         ["pubblicata", "scartata", "scaduta", "doppione", "bozza", "bozza"])
        self.raccogli(cfg)
        self.assertEqual([r["url"][-1] for r in self.ricevute()[-2:]], ["4", "5"])
        self.assertEqual(len(self.ricevute()), 14)

    def test_sito_non_aggiornato(self):
        cfg = self.cfg()
        cfg.comando = [sys.executable, "-c", "import sys; sys.exit('flag provided but not defined: -draft')"]
        with self.assertRaisesRegex(n.Errore, "not defined"):
            self.raccogli(cfg)
        self.assertEqual(self.righe(cfg)[0]["stato"], "bozza")


if __name__ == "__main__":
    unittest.main()
