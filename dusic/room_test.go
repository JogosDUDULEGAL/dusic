package dusic

import (
	"fmt"
	"strings"
	"testing"
)

var testSongs = []Song{
	{ID: "a", Title: "Primeira", Artists: []string{"Artista A"}, Year: 1980},
	{ID: "b", Title: "Segunda", Artists: []string{"Artista B"}, Year: 2000},
	{ID: "c", Title: "Terceira", Artists: []string{"Artista C"}, Year: 2020},
	{ID: "d", Title: "Quarta", Artists: []string{"Artista D"}, Year: 1990},
	{ID: "e", Title: "Quinta", Artists: []string{"Artista E"}, Year: 2005},
	{ID: "f", Title: "Sexta", Artists: []string{"Artista F"}, Year: 2010},
	{ID: "g", Title: "Sétima", Artists: []string{"Artista G"}, Year: 2015},
}

func configuredRoom(t *testing.T) *Room {
	t.Helper()
	r := NewRoomWithSongs("TEST", testSongs)
	if _, reason := r.AddPlayer("p1", "Ana", true); reason != "" {
		t.Fatal(reason)
	}
	if _, reason := r.AddPlayer("p2", "Bia", false); reason != "" {
		t.Fatal(reason)
	}
	if reason := r.SetProfile("p1", "Ana", PinColors[0]); reason != "" {
		t.Fatal(reason)
	}
	if reason := r.SetProfile("p2", "Bia", PinColors[1]); reason != "" {
		t.Fatal(reason)
	}
	return r
}

func TestScoreGuess(t *testing.T) {
	cases := []struct {
		guess, distance, points int
	}{{2000, 0, 100}, {1999, 1, 90}, {2010, 10, 0}, {1987, 13, 0}}
	for _, tc := range cases {
		d, p := ScoreGuess(2000, tc.guess)
		if d != tc.distance || p != tc.points {
			t.Fatalf("palpite %d: obtido (%d,%d), esperado (%d,%d)", tc.guess, d, p, tc.distance, tc.points)
		}
	}
}

func TestProfileRequiresUniqueColor(t *testing.T) {
	r := NewRoomWithSongs("TEST", testSongs)
	_, _ = r.AddPlayer("p1", "Ana", true)
	_, _ = r.AddPlayer("p2", "Bia", false)
	if got := r.SetProfile("p1", "Ana", PinColors[0]); got != "" {
		t.Fatal(got)
	}
	if got := r.SetProfile("p2", "Bia", PinColors[0]); got != "cor_em_uso" {
		t.Fatalf("esperava cor_em_uso, recebeu %q", got)
	}
	if r.CanStart("p1") {
		t.Fatal("não deve iniciar enquanto todos não escolherem uma cor")
	}
}

func TestPinColorCombinationsScaleWithRoomSize(t *testing.T) {
	r := NewRoom("TEST")
	for i := 1; i <= 11; i++ {
		id := fmt.Sprintf("p%d", i)
		if _, reason := r.AddPlayer(id, fmt.Sprintf("Pessoa %d", i), i == 1); reason != "" {
			t.Fatalf("jogador %d: %s", i, reason)
		}
	}
	if got := r.SetProfile("p1", "Pessoa 1", PinColors[0]); got != "cor_invalida" {
		t.Fatalf("uma cor para 11 jogadores = %q", got)
	}
	first := PinColors[0] + "," + PinColors[1]
	if got := r.SetProfile("p1", "Pessoa 1", first); got != "" {
		t.Fatalf("combinação válida: %s", got)
	}
	if got := r.SetProfile("p2", "Pessoa 2", PinColors[1]+","+PinColors[0]); got != "cor_em_uso" {
		t.Fatalf("combinação invertida deveria estar ocupada: %q", got)
	}
}

func TestRoomAllowsAtMostThirtyNinePlayers(t *testing.T) {
	r := NewRoom("TEST")
	for i := 1; i <= MaxPlayers; i++ {
		if _, reason := r.AddPlayer(fmt.Sprintf("p%d", i), fmt.Sprintf("Pessoa %d", i), i == 1); reason != "" {
			t.Fatalf("jogador %d: %s", i, reason)
		}
	}
	if _, reason := r.AddPlayer("p40", "Pessoa 40", false); reason != "sala_cheia" {
		t.Fatalf("quadragésimo jogador = %q", reason)
	}
	if _, valid := normalizePinColor(strings.Join(PinColors[:4], ","), MaxPlayers); !valid {
		t.Fatal("39 jogadores deveriam usar quatro cores")
	}
}

func TestSevenRoundFlowAndRanking(t *testing.T) {
	r := configuredRoom(t)
	if !r.Start("p1") {
		t.Fatal("anfitrião deveria iniciar")
	}
	if !r.Ready("p1") || !r.Ready("p2") || r.Phase != PhaseSong {
		t.Fatalf("fase após prontidão = %s", r.Phase)
	}

	guesses := [][2]int{{1980, 1979}, {1998, 2000}, {2010, 2020}, {1989, 1990}, {2005, 2004}, {2008, 2010}, {2015, 2012}}
	for round, pair := range guesses {
		if !r.AdvanceSong("p1") || !r.AdvanceSong("p2") || r.Phase != PhaseGuess {
			t.Fatalf("rodada %d não entrou em palpites", round+1)
		}
		if !r.SubmitGuess("p1", pair[0]) || !r.SubmitGuess("p2", pair[1]) || r.Phase != PhaseReveal {
			t.Fatalf("rodada %d não revelou", round+1)
		}
		if !r.AdvanceReveal("p1") || !r.AdvanceReveal("p2") {
			t.Fatalf("rodada %d não avançou", round+1)
		}
	}
	if r.Phase != PhaseFinal {
		t.Fatalf("fase final = %s", r.Phase)
	}
	view := r.ViewForPlayer("p1")
	ranking := view["ranking"].([]map[string]any)
	if ranking[0]["nickname"] != "Bia" || ranking[0]["score"] != 650 {
		t.Fatalf("ranking inesperado: %#v", ranking)
	}
}

func TestNewGameDrawsSevenUniqueSongs(t *testing.T) {
	r := NewRoom("TEST")
	if len(r.SongDeck) != GameRounds {
		t.Fatalf("baralho com %d músicas, esperado %d", len(r.SongDeck), GameRounds)
	}
	seen := map[string]bool{}
	for _, song := range r.SongDeck {
		if seen[song.ID] {
			t.Fatalf("música repetida na mesma partida: %s", song.ID)
		}
		seen[song.ID] = true
	}
}

func TestResumeKeepsPlayerOnSongScreen(t *testing.T) {
	r := configuredRoom(t)
	r.SetSession("p1", "segredo")
	if !r.Start("p1") || !r.Ready("p1") || !r.Ready("p2") {
		t.Fatal("não iniciou")
	}
	if !r.AdvanceSong("p1") {
		t.Fatal("não registrou avanço")
	}
	r.Disconnect("p1")
	id, name := r.Resume("segredo")
	if id != "p1" || name != "Ana" {
		t.Fatalf("sessão não retomada: %q %q", id, name)
	}
	view := r.ViewForPlayer("p1")
	if view["phase"] != string(PhaseSong) || view["myAdvanced"] != true {
		t.Fatalf("estado perdido ao retomar: %#v", view)
	}
}
