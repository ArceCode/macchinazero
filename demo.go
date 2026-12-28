package main

import (
	"fmt"
	"sort"
	"time"

	"github.com/gomodule/redigo/redis"
)

// Demo records go through the same submission path, including real thread
// indexes. The sample names have random, discarded credentials.
func (s *store) seed() error {
	if s.prefix != "mzdemo:" {
		return fmt.Errorf("refusing to seed a live namespace")
	}
	if exists, err := redis.Bool(s.do("EXISTS", s.prefix+"seq")); err != nil || exists {
		return err
	}
	now := time.Now().Unix()
	names := []string{"marta", "paolop", "bitwise", "livia", "nico", "fede", "ada64", "gabriele", "turingia", "teo", "bytecode", "sara"}
	for _, name := range names {
		if _, err := s.run(accounts, "founder", now-100*86400, name, digest(token())); err != nil {
			return err
		}
	}
	for i, sub := range []string{"cicloturismo", "gravel", "elettriche", "camper", "cammini"} {
		for j, op := range []string{"propose", "back", "back"} {
			if _, err := s.run(communities, op, now-15*86400, names[i+j], sub, 2); err != nil {
				return err
			}
		}
	}
	stories := []struct {
		title, link, sub, text string
		score, ago             int
		topics
	}{
		{"La nuova ciclovia del Garda apre altri dieci chilometri", "https://example.org/ciclovia-garda", "", "", 128, 73, topics{"bici", "veneto", false}},
		{"Colonnine in autostrada: quante sono e dove", "https://example.org/colonnine-autostrada", "", "", 94, 49, topics{"elettrico", "italia", false}},
		{"Roma-Palermo con un’elettrica da 50 kWh", "", "", "**Percorso:** Roma – Napoli – Villa San Giovanni – Palermo\n\n**Distanza:** 930 km\n\n**Giorni:** 2\n\n## Soste\nCassino, 25 minuti. Lagonegro, 40 minuti. Villa San Giovanni, 30 minuti prima del traghetto.\n\n## Costi\nRicariche 74 euro, traghetto 42 euro.\n\n## Problemi\nUna colonnina fuori servizio a Lagonegro.", 76, 116, topics{"elettrico", "sicilia", true}},
		{"La Via degli Dei a piedi, da Bologna a Firenze", "", "", "**Percorso:** Bologna – Monzuno – Passo della Futa – Fiesole – Firenze\n\n**Distanza:** 130 km\n\n**Giorni:** 5\n\n## Soste\nMonzuno, Madonna dei Fornelli, Monte di Fò, San Piero a Sieve.\n\n## Costi\nAlloggi 180 euro, pasti 120 euro.\n\n## Problemi\nPoca acqua sul tratto della Futa: meglio partire con due litri.", 48, 96, topics{"piedi", "toscana", true}},
		{"La mappa ufficiale delle ciclovie turistiche", "https://example.org/mappa-ciclovie", "", "", 57, 38, topics{"bici", "italia", false}},
		{"Dove andate questo fine settimana?", "", "", "Percorsi, idee a metà e gite finite male sono tutti benvenuti.", 63, 147, topics{"", "", false}},
		{"Bici in treno: le regole regione per regione", "https://example.org/bici-treno", "cicloturismo", "", 87, 312, topics{"bici", "italia", false}},
		{"Da Napoli a Palermo in nave di notte: com’è andata", "https://example.org/nave-notte", "", "", 31, 118, topics{"altri-mezzi", "sicilia", false}},
		{"Come leggere una curva di ricarica", "https://example.org/curva-ricarica", "", "", 42, 105, topics{"elettrico", "", false}},
		{"La Via Francigena in gravel, tappa per tappa", "https://example.org/francigena-gravel", "gravel", "", 39, 133, topics{"bici", "toscana", false}},
		{"Traghetti e auto elettriche: cosa chiedono le compagnie", "https://example.org/traghetti", "elettriche", "", 34, 122, topics{"elettrico", "sardegna", false}},
		{"Borse da telaio: quali avete tenuto dopo un anno?", "", "gravel", "Le mie si sono consumate sulle cuciture. Cosa usate per i viaggi di una settimana?", 29, 124, topics{"bici", "", false}},
		{"Il Passo dello Stelvio chiuso alle auto per un giorno", "https://example.org/stelvio", "", "", 17, 86, topics{"bici", "lombardia", false}},
		{"Prese industriali nei campeggi: la guida agli adattatori", "https://example.org/adattatori", "elettriche", "", 11, 156, topics{"elettrico", "europa", false}},
		{"Alberghi con deposito bici in Puglia", "", "cicloturismo", "Cerco posti con una stanza chiusa per le bici tra Bari e Lecce. Avete indirizzi provati?", 8, 180, topics{"bici", "puglia", false}},
		{"Quanto si consuma davvero in salita", "https://example.org/consumi-salita", "", "", 5, 210, topics{"elettrico", "", false}},
		{"Quale attrezzo portate sempre?", "", "", "Io torno sempre allo smagliacatena e a due metri di nastro. Cosa vi ha salvato il viaggio?", 1, 9, topics{"bici", "", false}},
	}
	replies := []string{
		"Fatto la settimana scorsa. Il tratto lungo il lago è bello, ma nel weekend c’è molta gente.",
		"Ho provato anch’io lo stesso percorso e mi torna. Il vento contrario cambia più del dislivello.",
		"Con quale temperatura? In inverno i tempi di ricarica si allungano parecchio.",
		"Circa otto gradi. Ho scaldato la batteria prima di arrivare e ha aiutato.",
		"Sarebbe utile lo stesso racconto con i bambini a bordo e soste più lunghe.",
		"Attenzione al cantiere dopo il ponte: la deviazione è segnalata solo in una direzione.",
		"Una cosa imparata a mie spese: avere sempre un’alternativa a venti chilometri.",
		"Qualcuno di Torino vuole provarlo insieme a maggio?",
		"Il bar della stazione ha una pompa e le chiavi. Gentilissimi.",
		"Se lo rifai, scrivi i costi: sono la parte che non si trova mai.",
		"Piccola aggiunta: il traghetto della sera costa meno e c’è più posto per le bici.",
		"Tornato oggi. La soluzione più semplice regge benissimo.",
	}
	// Replay in timestamp order so publication cursors and New agree.
	type event struct {
		at           int64
		story, reply int
	}
	var events []event
	counts := []int{12, 7, 9, 5, 3, 11, 6, 2, 4, 2, 5, 0, 1, 3, 0, 1, 0}
	for i, story := range stories {
		ts := now - int64(story.ago*60)
		for j := 0; j <= counts[i]; j++ {
			when := ts + int64(j)*(now-ts)/int64(counts[i]+1)
			events = append(events, event{when, i, j - 1})
		}
	}
	sort.SliceStable(events, func(i, j int) bool { return events[i].at < events[j].at })
	roots := make([]int64, len(stories))
	parents := make([]int64, len(stories))
	for _, event := range events {
		i, j := event.story, event.reply
		if j < 0 {
			story := stories[i]
			it := &item{Sub: story.sub, topics: story.topics, content: content{story.title, story.link, story.text}}
			if _, err := s.insert(it, names[i%len(names)], "", "", event.at); err != nil {
				return err
			}
			if _, err := s.do("HSET", s.prefix+"i:"+num(it.ID), "score", story.score); err != nil {
				return err
			}
			roots[i], parents[i] = it.ID, it.ID
			continue
		}
		if j == 4 || j == 5 || j == 6 || j == 7 || j == 10 {
			parents[i] = roots[i]
		}
		msg := &item{Root: roots[i], Parent: parents[i], content: content{Text: replies[(j+i*3)%len(replies)]}}
		if _, err := s.insert(msg, names[(i+j+3)%len(names)], "", "", event.at); err != nil {
			return err
		}
		parents[i] = msg.ID
	}
	for _, name := range names {
		if _, err := s.do("HSET", s.prefix+"u:"+name, "founder", 0, "mod", 0, "balance", 16); err != nil {
			return err
		}
		if _, err := s.do("ZREM", s.prefix+"site-founders", name); err != nil {
			return err
		}
	}
	return nil
}
