package main

import (
	"crypto/rand"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/EduardoPassosdeQueiroz/dusic/dusic"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

var (
	writeMu  = sync.Mutex{}
	upgrader = websocket.Upgrader{CheckOrigin: func(r *http.Request) bool {
		origin := r.Header.Get("Origin")
		return origin == "" || strings.HasSuffix(origin, "://"+r.Host)
	}}
)

type WSMessage struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data,omitempty"`
}

type JoinMsg struct {
	Name  string `json:"name"`
	Code  string `json:"code"`
	Token string `json:"token"`
}

func generateCode() string {
	const chars = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	code, seed := make([]byte, 4), make([]byte, 4)
	if _, err := rand.Read(seed); err != nil {
		return "MUSIC"
	}
	for i := range code {
		code[i] = chars[int(seed[i])%len(chars)]
	}
	return string(code)
}

func writeJSON(conn *websocket.Conn, value any) error {
	writeMu.Lock()
	defer writeMu.Unlock()
	_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	return conn.WriteJSON(value)
}

var (
	dusicRooms   = make(map[string]*dusic.Room)
	dusicRoomsMu sync.RWMutex

	dusicConns       = make(map[string]*websocket.Conn)
	dusicConnsMu     sync.RWMutex
	dusicBroadcastMu sync.Mutex
)

func createDusicRoom() *dusic.Room {
	dusicRoomsMu.Lock()
	defer dusicRoomsMu.Unlock()
	for {
		code := generateCode()
		if _, exists := dusicRooms[code]; !exists {
			room := dusic.NewRoom(code)
			dusicRooms[code] = room
			return room
		}
	}
}

func getDusicRoom(code string) *dusic.Room {
	dusicRoomsMu.RLock()
	defer dusicRoomsMu.RUnlock()
	return dusicRooms[code]
}

func broadcastDusicView(room *dusic.Room) {
	dusicBroadcastMu.Lock()
	defer dusicBroadcastMu.Unlock()
	dusicConnsMu.RLock()
	defer dusicConnsMu.RUnlock()
	for _, id := range room.PlayerIDs() {
		conn := dusicConns[id]
		if conn == nil {
			continue
		}
		if view := room.ViewForPlayer(id); view != nil {
			if err := writeJSON(conn, view); err != nil {
				log.Printf("dusic: erro ao atualizar %s: %v", id, err)
			}
		}
	}
}

func dusicError(conn *websocket.Conn, code string) {
	_ = writeJSON(conn, map[string]string{"error": code})
}

func handleDusicWebSocket(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		log.Printf("dusic: upgrade error: %v", err)
		return
	}
	conn.SetReadLimit(4096)

	var room *dusic.Room
	var playerID string
	defer func() {
		_ = conn.Close()
		if playerID == "" {
			return
		}
		dusicConnsMu.Lock()
		current := dusicConns[playerID] == conn
		if current {
			delete(dusicConns, playerID)
			if room != nil {
				room.Disconnect(playerID)
			}
		}
		dusicConnsMu.Unlock()
		if current && room != nil {
			broadcastDusicView(room)
		}
	}()

	for {
		_, payload, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var msg WSMessage
		if json.Unmarshal(payload, &msg) != nil {
			continue
		}
		if playerID != "" {
			dusicConnsMu.RLock()
			current := dusicConns[playerID] == conn
			dusicConnsMu.RUnlock()
			if !current {
				return
			}
		}

		switch msg.Type {
		case "join":
			if playerID != "" {
				continue
			}
			var join JoinMsg
			_ = json.Unmarshal(msg.Data, &join)
			join.Name = strings.TrimSpace(join.Name)
			join.Code = strings.ToUpper(strings.TrimSpace(join.Code))

			var previous *websocket.Conn
			if join.Token != "" {
				room = getDusicRoom(join.Code)
				if room == nil {
					dusicError(conn, "sessao_expirada")
					return
				}
				playerID, join.Name = room.Resume(join.Token)
				if playerID == "" {
					dusicError(conn, "sessao_expirada")
					return
				}
				dusicConnsMu.Lock()
				previous = dusicConns[playerID]
				dusicConns[playerID] = conn
				dusicConnsMu.Unlock()
			} else {
				if join.Name == "" || len([]rune(join.Name)) > 20 {
					dusicError(conn, "nome_invalido")
					continue
				}
				if join.Code == "" {
					room = createDusicRoom()
				} else {
					room = getDusicRoom(join.Code)
					if room == nil {
						dusicError(conn, "sala_nao_encontrada")
						continue
					}
				}
				playerID = uuid.New().String()
				if _, reason := room.AddPlayer(playerID, join.Name, join.Code == ""); reason != "" {
					dusicError(conn, reason)
					playerID, room = "", nil
					continue
				}
				join.Token = uuid.New().String()
				room.SetSession(playerID, join.Token)
				dusicConnsMu.Lock()
				dusicConns[playerID] = conn
				dusicConnsMu.Unlock()
			}

			if previous != nil && previous != conn {
				_ = writeJSON(previous, map[string]string{"type": "sessionReplaced"})
				_ = previous.Close()
			}
			_ = writeJSON(conn, map[string]any{
				"type": "joined", "code": room.Code, "token": join.Token,
				"name": join.Name, "host": room.IsHost(playerID),
			})
			broadcastDusicView(room)

		case "ping":
			_ = writeJSON(conn, map[string]string{"type": "pong"})
		case "updateProfile":
			var profile struct {
				Nickname string `json:"nickname"`
				Color    string `json:"color"`
			}
			if room != nil && json.Unmarshal(msg.Data, &profile) == nil {
				if reason := room.SetProfile(playerID, profile.Nickname, profile.Color); reason != "" {
					dusicError(conn, reason)
				} else {
					broadcastDusicView(room)
				}
			}
		case "start":
			if room != nil && room.Start(playerID) {
				broadcastDusicView(room)
			}
		case "ready":
			if room != nil && room.Ready(playerID) {
				broadcastDusicView(room)
			}
		case "advanceSong":
			if room != nil && room.AdvanceSong(playerID) {
				broadcastDusicView(room)
			}
		case "guess":
			var guess struct {
				Year int `json:"year"`
			}
			if room != nil && json.Unmarshal(msg.Data, &guess) == nil && room.SubmitGuess(playerID, guess.Year) {
				broadcastDusicView(room)
			}
		case "advanceReveal":
			if room != nil && room.AdvanceReveal(playerID) {
				broadcastDusicView(room)
			}
		case "returnLobby":
			if room != nil && room.ReturnToLobby(playerID) {
				broadcastDusicView(room)
			}
		case "kick":
			var target struct {
				PlayerID string `json:"playerID"`
			}
			if room != nil && json.Unmarshal(msg.Data, &target) == nil && room.Kick(playerID, target.PlayerID) {
				dusicConnsMu.RLock()
				kicked := dusicConns[target.PlayerID]
				dusicConnsMu.RUnlock()
				if kicked != nil {
					dusicError(kicked, "removido")
					_ = kicked.Close()
				}
				broadcastDusicView(room)
			}
		case "leave":
			if room != nil {
				room.Leave(playerID)
				broadcastDusicView(room)
			}
			return
		}
	}
}

func main() {
	fs := http.FileServer(http.Dir("static"))
	http.Handle("/static/", http.StripPrefix("/static/", fs))
	http.HandleFunc("/ws", handleDusicWebSocket)
	http.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok"))
	})
	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, "static/index.html")
	})
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	log.Printf("Dusic rodando em http://localhost:%s", port)
	log.Fatal(http.ListenAndServe(":"+port, nil))
}
