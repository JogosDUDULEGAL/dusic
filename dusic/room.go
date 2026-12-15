package dusic

import (
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"math/rand"
	"sort"
	"strings"
	"sync"
)

type Phase string

const (
	GameRounds              = 7
	MaxPlayers              = 39
	PhaseLobby        Phase = "lobby"
	PhaseInstructions Phase = "instructions"
	PhaseSong         Phase = "song"
	PhaseGuess        Phase = "guess"
	PhaseReveal       Phase = "reveal"
	PhaseFinal        Phase = "final"
)

type Song struct {
	ID      string   `json:"id"`
	Title   string   `json:"title"`
	Artists []string `json:"artists"`
	Year    int      `json:"year"`
}

type Player struct {
	ID           string
	SessionToken string
	Nickname     string
	PinColor     string
	Host         bool
	Connected    bool
	Ready        bool
	Advanced     bool
	Guess        *int
	Score        int
}

type PlayerResult struct {
	PlayerID string `json:"playerId"`
	Nickname string `json:"nickname"`
	PinColor string `json:"pinColor"`
	Guess    int    `json:"guess"`
	Distance int    `json:"distance"`
	Points   int    `json:"points"`
	Total    int    `json:"total"`
}

type RoundResult struct {
	Round   int            `json:"round"`
	Song    Song           `json:"song"`
	Players []PlayerResult `json:"players"`
}

type Room struct {
	mu       sync.RWMutex
	Code     string
	Players  map[string]*Player
	Order    []string
	Phase    Phase
	Round    int
	SongDeck []Song
	Current  Song
	Results  []RoundResult
	Revision int
}

//go:embed songs.json
var songsJSON []byte

var (
	songPool                 = loadSongs()
	songMinYear, songMaxYear = yearBounds(songPool)
)

func loadSongs() []Song {
	var songs []Song
	if err := json.Unmarshal(songsJSON, &songs); err != nil {
		panic("dusic: base de músicas inválida: " + err.Error())
	}
	if len(songs) < GameRounds {
		panic("dusic: base de músicas precisa ter ao menos 7 faixas")
	}
	return songs
}

func yearBounds(songs []Song) (int, int) {
	minYear, maxYear := songs[0].Year, songs[0].Year
	for _, song := range songs[1:] {
		if song.Year < minYear {
			minYear = song.Year
		}
		if song.Year > maxYear {
			maxYear = song.Year
		}
	}
	return minYear, maxYear
}

func shuffledSongDeck(size int) []Song {
	unique := make([]Song, 0, len(songPool))
	seen := make(map[string]bool, len(songPool))
	for _, song := range songPool {
		key := song.ID
		if key == "" {
			key = strings.ToLower(song.Title + "\x00" + strings.Join(song.Artists, "\x00"))
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		unique = append(unique, song)
	}
	if len(unique) < size {
		panic("dusic: músicas únicas insuficientes para a partida")
	}
	rand.Shuffle(len(unique), func(i, j int) { unique[i], unique[j] = unique[j], unique[i] })
	return append([]Song(nil), unique[:size]...)
}

func NewRoom(code string) *Room {
	return &Room{
		Code:     code,
		Players:  map[string]*Player{},
		Phase:    PhaseLobby,
		SongDeck: shuffledSongDeck(GameRounds),
	}
}

func NewRoomWithSongs(code string, songs []Song) *Room {
	return &Room{Code: code, Players: map[string]*Player{}, Phase: PhaseLobby, SongDeck: append([]Song(nil), songs...)}
}

func (r *Room) AddPlayer(id, nickname string, host bool) (*Player, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.Phase != PhaseLobby {
		return nil, "partida_em_andamento"
	}
	if len(r.Order) >= MaxPlayers {
		return nil, "sala_cheia"
	}
	nickname = strings.TrimSpace(nickname)
	if nickname == "" || len([]rune(nickname)) > 20 {
		return nil, "nome_invalido"
	}
	if r.nicknameUsedLocked(nickname, "") {
		return nil, "nome_duplicado"
	}
	p := &Player{ID: id, Nickname: nickname, Host: host || len(r.Order) == 0, Connected: true}
	r.Players[id] = p
	r.Order = append(r.Order, id)
	return p, ""
}

func (r *Room) SetSession(playerID, token string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if p := r.Players[playerID]; p != nil {
		p.SessionToken = token
	}
}

func (r *Room) Resume(token string) (string, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if token == "" {
		return "", ""
	}
	for _, id := range r.Order {
		p := r.Players[id]
		if p == nil || p.SessionToken == "" || subtle.ConstantTimeCompare([]byte(p.SessionToken), []byte(token)) != 1 {
			continue
		}
		p.Connected = true
		if !r.hasConnectedHostLocked() {
			p.Host = true
		}
		return p.ID, p.Nickname
	}
	return "", ""
}

func (r *Room) SetProfile(playerID, nickname, color string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.Phase != PhaseLobby {
		return "perfil_bloqueado"
	}
	p := r.Players[playerID]
	if p == nil {
		return "jogador_nao_encontrado"
	}
	nickname = strings.TrimSpace(nickname)
	color, validColor := normalizePinColor(color, len(r.Order))
	if nickname == "" || len([]rune(nickname)) > 20 {
		return "nome_invalido"
	}
	if r.nicknameUsedLocked(nickname, playerID) {
		return "nome_duplicado"
	}
	if !validColor {
		return "cor_invalida"
	}
	for id, other := range r.Players {
		if id != playerID && other.PinColor == color {
			return "cor_em_uso"
		}
	}
	p.Nickname = nickname
	p.PinColor = color
	return ""
}

func validPinColor(color string) bool {
	for _, allowed := range PinColors {
		if color == allowed {
			return true
		}
	}
	return false
}

func requiredPinColors(playerCount int) int {
	required := (playerCount-1)/10 + 1
	if required < 1 {
		return 1
	}
	if required > 4 {
		return 4
	}
	return required
}

func normalizePinColor(color string, playerCount int) (string, bool) {
	parts := strings.Split(strings.ToLower(color), ",")
	if len(parts) != requiredPinColors(playerCount) {
		return "", false
	}
	indices := make([]int, 0, len(parts))
	seen := map[string]bool{}
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if seen[part] || !validPinColor(part) {
			return "", false
		}
		seen[part] = true
		for i, allowed := range PinColors {
			if part == allowed {
				indices = append(indices, i)
				break
			}
		}
	}
	sort.Ints(indices)
	canonical := make([]string, len(indices))
	for i, index := range indices {
		canonical[i] = PinColors[index]
	}
	return strings.Join(canonical, ","), true
}

var PinColors = []string{"#4f8cff", "#7c5cff", "#2dd4bf", "#22c55e", "#facc15", "#fb923c", "#fb7185", "#e879f9", "#f8fafc", "#94a3b8"}

func (r *Room) nicknameUsedLocked(nickname, exceptID string) bool {
	for id, p := range r.Players {
		if id != exceptID && strings.EqualFold(strings.TrimSpace(p.Nickname), nickname) {
			return true
		}
	}
	return false
}

func (r *Room) IsHost(playerID string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.Players[playerID] != nil && r.Players[playerID].Host
}

func (r *Room) CanStart(playerID string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.canStartLocked(playerID)
}

func (r *Room) canStartLocked(playerID string) bool {
	p := r.Players[playerID]
	if p == nil || !p.Host || r.Phase != PhaseLobby || len(r.Order) < 2 {
		return false
	}
	used := map[string]bool{}
	for _, id := range r.Order {
		q := r.Players[id]
		if q == nil {
			return false
		}
		canonical, valid := normalizePinColor(q.PinColor, len(r.Order))
		if !valid || used[canonical] {
			return false
		}
		used[canonical] = true
	}
	return true
}

func (r *Room) Start(playerID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.canStartLocked(playerID) {
		return false
	}
	r.Phase = PhaseInstructions
	r.Round = 0
	r.Results = nil
	r.Revision++
	for _, p := range r.Players {
		p.Ready = false
		p.Advanced = false
		p.Guess = nil
		p.Score = 0
	}
	return true
}

func (r *Room) Ready(playerID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	p := r.Players[playerID]
	if p == nil || r.Phase != PhaseInstructions {
		return false
	}
	p.Ready = true
	if r.allPlayersLocked(func(q *Player) bool { return q.Ready }) {
		r.beginRoundLocked(1)
	}
	return true
}

func (r *Room) beginRoundLocked(round int) {
	r.Round = round
	r.Current = r.SongDeck[round-1]
	r.Phase = PhaseSong
	r.Revision++
	for _, p := range r.Players {
		p.Advanced = false
		p.Guess = nil
	}
}

func (r *Room) AdvanceSong(playerID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	p := r.Players[playerID]
	if p == nil || r.Phase != PhaseSong {
		return false
	}
	p.Advanced = true
	if r.allPlayersLocked(func(q *Player) bool { return q.Advanced }) {
		r.Phase = PhaseGuess
		for _, q := range r.Players {
			q.Advanced = false
		}
	}
	return true
}

func (r *Room) SubmitGuess(playerID string, year int) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	p := r.Players[playerID]
	if p == nil || r.Phase != PhaseGuess || year < songMinYear || year > songMaxYear {
		return false
	}
	p.Guess = &year
	if r.allPlayersLocked(func(q *Player) bool { return q.Guess != nil }) {
		r.finishRoundLocked()
	}
	return true
}

func ScoreGuess(actual, guess int) (distance, points int) {
	distance = actual - guess
	if distance < 0 {
		distance = -distance
	}
	points = 100 - distance*10
	if points < 0 {
		points = 0
	}
	return distance, points
}

func (r *Room) finishRoundLocked() {
	result := RoundResult{Round: r.Round, Song: r.Current}
	for _, id := range r.Order {
		p := r.Players[id]
		distance, points := ScoreGuess(r.Current.Year, *p.Guess)
		p.Score += points
		result.Players = append(result.Players, PlayerResult{
			PlayerID: p.ID, Nickname: p.Nickname, PinColor: p.PinColor,
			Guess: *p.Guess, Distance: distance, Points: points, Total: p.Score,
		})
		p.Advanced = false
	}
	r.Results = append(r.Results, result)
	r.Phase = PhaseReveal
}

func (r *Room) AdvanceReveal(playerID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	p := r.Players[playerID]
	if p == nil || r.Phase != PhaseReveal {
		return false
	}
	p.Advanced = true
	if r.allPlayersLocked(func(q *Player) bool { return q.Advanced }) {
		if r.Round >= GameRounds {
			r.Phase = PhaseFinal
			return true
		}
		r.beginRoundLocked(r.Round + 1)
	}
	return true
}

func (r *Room) ReturnToLobby(playerID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	p := r.Players[playerID]
	if p == nil || !p.Host || r.Phase != PhaseFinal {
		return false
	}
	r.SongDeck = shuffledSongDeck(GameRounds)
	r.Phase = PhaseLobby
	r.Round = 0
	r.Current = Song{}
	r.Results = nil
	r.Revision++
	for _, q := range r.Players {
		q.Ready = false
		q.Advanced = false
		q.Guess = nil
		q.Score = 0
	}
	return true
}

func (r *Room) allPlayersLocked(test func(*Player) bool) bool {
	if len(r.Order) == 0 {
		return false
	}
	for _, id := range r.Order {
		p := r.Players[id]
		if p == nil || !test(p) {
			return false
		}
	}
	return true
}

func (r *Room) PlayerIDs() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return append([]string(nil), r.Order...)
}

func (r *Room) Disconnect(playerID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p := r.Players[playerID]
	if p == nil {
		return
	}
	p.Connected = false
	if p.Host {
		for _, id := range r.Order {
			if q := r.Players[id]; q != nil && q.Connected {
				p.Host = false
				q.Host = true
				break
			}
		}
	}
}

func (r *Room) Leave(playerID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p := r.Players[playerID]
	if p == nil {
		return
	}
	p.SessionToken = ""
	if r.Phase != PhaseLobby {
		p.Connected = false
		return
	}
	delete(r.Players, playerID)
	for i, id := range r.Order {
		if id == playerID {
			r.Order = append(r.Order[:i], r.Order[i+1:]...)
			break
		}
	}
	if p.Host && len(r.Order) > 0 {
		r.Players[r.Order[0]].Host = true
	}
}

func (r *Room) Kick(hostID, targetID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	host, target := r.Players[hostID], r.Players[targetID]
	if r.Phase != PhaseLobby || host == nil || !host.Host || target == nil || hostID == targetID {
		return false
	}
	target.SessionToken = ""
	delete(r.Players, targetID)
	for i, id := range r.Order {
		if id == targetID {
			r.Order = append(r.Order[:i], r.Order[i+1:]...)
			break
		}
	}
	return true
}

func (r *Room) hasConnectedHostLocked() bool {
	for _, p := range r.Players {
		if p.Host && p.Connected {
			return true
		}
	}
	return false
}

func (r *Room) ViewForPlayer(playerID string) map[string]any {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p := r.Players[playerID]
	if p == nil {
		return nil
	}
	players := make([]map[string]any, 0, len(r.Order))
	for _, id := range r.Order {
		q := r.Players[id]
		players = append(players, map[string]any{
			"id": q.ID, "nickname": q.Nickname, "pinColor": q.PinColor,
			"host": q.Host, "connected": q.Connected, "ready": q.Ready,
			"advanced": q.Advanced, "guessed": q.Guess != nil, "score": q.Score,
		})
	}
	view := map[string]any{
		"phase": string(r.Phase), "code": r.Code, "round": r.Round,
		"revision": r.Revision, "players": players, "myID": playerID,
		"host": p.Host, "canStart": r.canStartLocked(playerID),
		"pinColors": PinColors, "myAdvanced": p.Advanced, "myReady": p.Ready,
		"myGuess": p.Guess, "totalRounds": GameRounds,
		"minYear": songMinYear, "maxYear": songMaxYear,
		"pinColorCount": requiredPinColors(len(r.Order)), "maxPlayers": MaxPlayers,
	}
	if r.Phase == PhaseSong || r.Phase == PhaseGuess || r.Phase == PhaseReveal {
		view["song"] = map[string]any{"id": r.Current.ID, "title": r.Current.Title, "artists": r.Current.Artists}
	}
	if r.Phase == PhaseReveal && len(r.Results) > 0 {
		view["result"] = r.Results[len(r.Results)-1]
	}
	if r.Phase == PhaseFinal {
		view["results"] = r.Results
		ranking := append([]map[string]any(nil), players...)
		sort.SliceStable(ranking, func(i, j int) bool {
			return ranking[i]["score"].(int) > ranking[j]["score"].(int)
		})
		view["ranking"] = ranking
	}
	return view
}
