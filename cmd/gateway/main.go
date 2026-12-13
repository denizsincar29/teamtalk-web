// Command gateway serves TeamTalk in a browser: логин своим аккаунтом,
// комната из пути URL, звук через WebSocket.
package main

import (
	"crypto/rand"
	"embed"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/denizsincar29/teamtalk-web/internal/tt"
	"github.com/gorilla/websocket"
)

//go:embed web
var webFS embed.FS

type session struct {
	User    string    `json:"user"`
	Pass    string    `json:"pass"`
	Nick    string    `json:"nick"`
	Channel string    `json:"channel"`
	Expires time.Time `json:"expires"`
}

type server struct {
	ttHost  string
	ttPort  int
	secure  bool
	aliases map[string]string

	mu    sync.Mutex
	sess  map[string]*session
	files map[string]downloadedFile

	// sessFile — куда сохранять сессии, чтобы перезапуск контейнера
	// не выкидывал людей на страницу входа.
	sessFile string
}

type downloadedFile struct {
	Path    string
	Name    string
	Expires time.Time
}

func newServer(host string, port int, secure bool) *server {
	s := &server{
		ttHost: host, ttPort: port, secure: secure,
		sess:  make(map[string]*session),
		files: make(map[string]downloadedFile),
	}
	s.sessFile = envOr("SESSION_FILE", "/data/sessions.json")
	s.loadSessions()
	return s
}

// loadSessions поднимает сохранённые сессии (если файл есть и читается).
func (s *server) loadSessions() {
	if s.sessFile == "" {
		return
	}
	b, err := os.ReadFile(s.sessFile)
	if err != nil {
		return
	}
	var saved map[string]*session
	if err := json.Unmarshal(b, &saved); err != nil {
		log.Printf("сессии: файл %s не разобран (%v)", s.sessFile, err)
		return
	}
	now := time.Now()
	kept := 0
	for tok, sess := range saved {
		if sess == nil || now.After(sess.Expires) {
			continue
		}
		s.sess[tok] = sess
		kept++
	}
	log.Printf("сессии: восстановлено %d из %s", kept, s.sessFile)
}

// saveSessions пишет сессии на диск. Вызывается под уже взятым s.mu.
func (s *server) saveSessionsLocked() {
	if s.sessFile == "" {
		return
	}
	b, err := json.Marshal(s.sess)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(s.sessFile), 0o700); err != nil {
		return
	}
	tmp := s.sessFile + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, s.sessFile)
}

func (s *server) token() string {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func (s *server) get(r *http.Request) *session {
	c, err := r.Cookie("ttw")
	if err != nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sess := s.sess[c.Value]
	if sess == nil || time.Now().After(sess.Expires) {
		if sess != nil {
			delete(s.sess, c.Value)
			s.saveSessionsLocked()
		}
		return nil
	}
	return sess
}

func (s *server) put(sess *session) string {
	tok := s.token()
	s.mu.Lock()
	s.sess[tok] = sess
	s.saveSessionsLocked()
	s.mu.Unlock()
	return tok
}

// channelFromPath turns "/Альянс/Подканал" into "Альянс/Подканал".
// "+" в пути трактуем как пробел (в query так работает сам Go, в пути — нет),
// а сегменты-алиасы из конфига разворачиваем в настоящие имена каналов.
func channelFromPath(p string, aliases map[string]string) string {
	p = strings.Trim(p, "/")
	if i := strings.Index(p, "?"); i >= 0 {
		p = p[:i]
	}
	if p == "" || p == "login" {
		return ""
	}
	p = strings.ReplaceAll(p, "+", " ")
	out := make([]string, 0, 4)
	for _, seg := range strings.Split(p, "/") {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		if target, ok := aliases[strings.ToLower(seg)]; ok {
			for _, t := range strings.Split(strings.Trim(target, "/"), "/") {
				if t = strings.TrimSpace(t); t != "" {
					out = append(out, t)
				}
			}
			continue
		}
		out = append(out, seg)
	}
	return strings.Join(out, "/")
}

// loadConfig читает JSON-конфиг: адреса сервера и английские алиасы каналов.
func loadConfig(path string) (map[string]string, error) {
	if path == "" {
		return nil, nil
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		log.Printf("конфиг %s не найден — алиасы каналов выключены", path)
		return nil, nil
	}
	if err != nil {
		// например, docker создал на месте файла каталог при пустом монтировании
		log.Printf("конфиг %s не прочитан (%v) — алиасы каналов выключены", path, err)
		return nil, nil
	}
	var cfg struct {
		Aliases map[string]string `json:"aliases"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		return nil, err
	}
	aliases := make(map[string]string, len(cfg.Aliases))
	for k, v := range cfg.Aliases {
		aliases[strings.ToLower(strings.TrimSpace(k))] = v
	}
	return aliases, nil
}

func (s *server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if s.get(r) == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	s.serveFile(w, "web/app.html", "text/html; charset=utf-8")
}

func (s *server) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	s.serveFile(w, "web/login.html", "text/html; charset=utf-8")
}

func (s *server) serveFile(w http.ResponseWriter, name, ctype string) {
	b, err := fs.ReadFile(webFS, name)
	if err != nil {
		http.NotFound(w, nil)
		return
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "no-store")
	w.Write(b)
}

type loginRequest struct {
	User    string `json:"user"`
	Pass    string `json:"pass"`
	Nick    string `json:"nick"`
	Channel string `json:"channel"`
}

// handleLogin проверяет учётку реальным входом на сервер TeamTalk.
func (s *server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var in loginRequest
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		jsonError(w, http.StatusBadRequest, "плохой запрос")
		return
	}
	in.User = strings.TrimSpace(in.User)
	in.Nick = strings.TrimSpace(in.Nick)
	if in.Nick == "" {
		in.Nick = in.User
	}
	in.Channel = channelFromPath(in.Channel, s.aliases)
	if in.User == "" || in.Pass == "" {
		jsonError(w, http.StatusBadRequest, "нужны логин и пароль")
		return
	}

	client, err := tt.New(tt.Options{
		Host: s.ttHost, Port: s.ttPort,
		Nickname: in.Nick + " (проверка)", Username: in.User, Password: in.Pass,
		ChannelID: 0,
	})
	if err != nil {
		jsonError(w, http.StatusBadGateway, err.Error())
		return
	}
	defer client.Close()

	deadline := time.After(15 * time.Second)
	for {
		select {
		case ev, ok := <-client.Events:
			if !ok {
				jsonError(w, http.StatusBadGateway, "сервер закрыл соединение")
				return
			}
			if ev.Kind != "status" {
				continue
			}
			switch {
			case strings.HasPrefix(ev.Text, "в канале"):
				tok := s.put(&session{
					User: in.User, Pass: in.Pass, Nick: in.Nick,
					Channel: in.Channel, Expires: time.Now().Add(12 * time.Hour),
				})
				http.SetCookie(w, &http.Cookie{
					Name: "ttw", Value: tok, Path: "/", HttpOnly: true,
					Secure: s.secure, SameSite: http.SameSiteLaxMode,
					MaxAge: 12 * 3600,
				})
				writeJSON(w, map[string]any{"ok": true, "nick": in.Nick, "channel": in.Channel})
				return
			case strings.HasPrefix(ev.Text, "сервер:"):
				jsonError(w, http.StatusUnauthorized, ev.Text)
				return
			}
		case <-deadline:
			jsonError(w, http.StatusGatewayTimeout, "сервер TeamTalk не ответил")
			return
		}
	}
}

// handleDownload отдаёт скачанный из канала файл по одноразовому токену.
func (s *server) handleDownload(w http.ResponseWriter, r *http.Request) {
	token := r.URL.Query().Get("t")
	s.mu.Lock()
	f, ok := s.files[token]
	if ok && time.Now().After(f.Expires) {
		delete(s.files, token)
		ok = false
	}
	s.mu.Unlock()
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(f.Name))
	http.ServeFile(w, r, f.Path)
}

func (s *server) handleSession(w http.ResponseWriter, r *http.Request) {
	sess := s.get(r)
	if sess == nil {
		jsonError(w, http.StatusUnauthorized, "нужен вход")
		return
	}
	writeJSON(w, map[string]any{"ok": true, "nick": sess.Nick, "user": sess.User, "channel": sess.Channel})
}

func (s *server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie("ttw"); err == nil {
		s.mu.Lock()
		delete(s.sess, c.Value)
		s.saveSessionsLocked()
		s.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: "ttw", Value: "", Path: "/", MaxAge: -1})
	writeJSON(w, map[string]any{"ok": true})
}

var upgrader = websocket.Upgrader{
	ReadBufferSize:  1 << 16,
	WriteBufferSize: 1 << 16,
	CheckOrigin:     func(r *http.Request) bool { return true },
}

// handleWS bridges the browser and a dedicated TeamTalk client.
func (s *server) handleWS(w http.ResponseWriter, r *http.Request) {
	sess := s.get(r)
	if sess == nil {
		http.Error(w, "нужен вход", http.StatusUnauthorized)
		return
	}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	client, err := tt.New(tt.Options{
		Host: s.ttHost, Port: s.ttPort,
		Nickname: sess.Nick, Username: sess.User, Password: sess.Pass,
		ChannelPath: sess.Channel,
	})
	if err != nil {
		conn.WriteJSON(map[string]any{"kind": "status", "text": "ошибка: " + err.Error()})
		return
	}
	defer client.Close()

	var writeMu sync.Mutex
	send := func(v any) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		return conn.WriteJSON(v)
	}

	// снимок состояния: дерево каналов, участники, файлы, текущий канал
	state := func() map[string]any {
		return map[string]any{
			"kind":     "state",
			"channels": client.Channels(),
			"users":    client.Users(),
			"files":    client.Files(),
			"current":  client.MyChannelID(),
			"me":       client.MyUserID(),
			"root":     client.RootID(),
		}
	}

	// сюда складываем скачанные файлы этой сессии
	tmpDir, err := os.MkdirTemp("", "ttweb-*")
	if err != nil {
		send(map[string]any{"kind": "status", "text": "нет временного каталога"})
		return
	}
	defer os.RemoveAll(tmpDir)

	// события TT → браузер
	go func() {
		for ev := range client.Events {
			if ev.Kind == "sync" || ev.Kind == "files" {
				if err := send(state()); err != nil {
					return
				}
				continue
			}
			if ev.Kind == "file_done" {
				name := filepath.Base(ev.Text)
				tok := s.token()
				s.mu.Lock()
				s.files[tok] = downloadedFile{Path: ev.Text, Name: name, Expires: time.Now().Add(30 * time.Minute)}
				s.mu.Unlock()
				if err := send(map[string]any{"kind": "file_ready", "name": name, "url": "/api/file?t=" + tok}); err != nil {
					return
				}
				continue
			}
			if err := send(ev); err != nil {
				return
			}
		}
	}()

	// звук TT → браузер: всегда моно-16 бит, иначе стерео-поток в браузере
	// проигрывается вдвое медленнее и с провалом по тону
	go func() {
		sentFmt := false
		for f := range client.Audio {
			pcm := f.PCM
			if f.Channels > 1 {
				frames := len(pcm) / 2 / f.Channels
				mono := make([]byte, frames*2)
				for i := 0; i < frames; i++ {
					var sum int
					for ch := 0; ch < f.Channels; ch++ {
						off := (i*f.Channels + ch) * 2
						sum += int(int16(binary.LittleEndian.Uint16(pcm[off:])))
					}
					binary.LittleEndian.PutUint16(mono[i*2:], uint16(int16(sum/f.Channels)))
				}
				pcm = mono
			}
			if !sentFmt {
				if err := send(map[string]any{"kind": "fmt", "rate": f.Rate, "channels": 1}); err != nil {
					return
				}
				sentFmt = true
			}
			writeMu.Lock()
			err := conn.WriteMessage(websocket.BinaryMessage, pcm)
			writeMu.Unlock()
			if err != nil {
				return
			}
		}
	}()

	// первичный снимок, как только клиент вошёл в канал
	go func() {
		for range time.Tick(300 * time.Millisecond) {
			if client.MyChannelID() != 0 {
				if err := send(state()); err != nil {
					return
				}
				return
			}
		}
	}()

	// браузер → TT: бинарные кадры = Int16 моно 48 кГц, текст = команды
	for {
		mt, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		if mt == websocket.BinaryMessage {
			if len(data) >= 2 {
				_ = client.SendPCM(data, 48000, 1)
			}
			continue
		}
		var cmd struct {
			Cmd  string `json:"cmd"`
			ID   int32  `json:"id"`
			Text string `json:"text"`
		}
		if err := json.Unmarshal(data, &cmd); err != nil {
			continue
		}
		switch cmd.Cmd {
		case "join":
			if cmd.ID != 0 {
				if err := client.JoinChannel(cmd.ID); err != nil {
					send(map[string]any{"kind": "status", "text": "канал: " + err.Error()})
				}
			}
		case "download":
			var target tt.FileInfo
			for _, f := range client.Files() {
				if f.ID == cmd.ID {
					target = f
					break
				}
			}
			if target.ID == 0 {
				send(map[string]any{"kind": "status", "text": "файл не найден"})
				continue
			}
			name := filepath.Base(target.Name)
			if name == "" || name == "." || name == "/" {
				name = "file"
			}
			path := filepath.Join(tmpDir, name)
			if err := client.DownloadFile(target, path); err != nil {
				send(map[string]any{"kind": "status", "text": "файл: " + err.Error()})
			} else {
				send(map[string]any{"kind": "status", "text": "скачиваю " + name})
			}
		case "text":
			if err := client.SendChannelMessage(cmd.Text); err != nil {
				send(map[string]any{"kind": "status", "text": "чат: " + err.Error()})
			}
		case "pm":
			if err := client.SendPrivateMessage(cmd.ID, cmd.Text); err != nil {
				send(map[string]any{"kind": "status", "text": "личное: " + err.Error()})
			} else {
				nick := ""
				for _, u := range client.Users() {
					if u.ID == cmd.ID {
						nick = u.Nick
						break
					}
				}
				send(map[string]any{"kind": "pm_sent", "user_id": cmd.ID, "nick": nick, "text": cmd.Text})
			}
		case "refresh":
			send(state())
		}
	}
}

// envOr возвращает значение переменной окружения или запасное.
func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}

func jsonError(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": msg})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(v)
}

func main() {
	addr := flag.String("addr", envOr("LISTEN", "127.0.0.1:8090"), "адрес и порт")
	host := flag.String("tt-host", envOr("TT_HOST", "denizsincar.ru"), "хост сервера TeamTalk")
	port := flag.Int("tt-port", envInt("TT_PORT", 10333), "TCP/UDP порт TeamTalk")
	secure := flag.Bool("secure-cookie", envOr("SECURE_COOKIE", "true") != "false", "ставить Secure на cookie (за HTTPS)")
	configPath := flag.String("config", envOr("CONFIG", ""), "JSON-конфиг с алиасами каналов")
	flag.Parse()

	aliases, err := loadConfig(*configPath)
	if err != nil {
		log.Fatalf("конфиг: %v", err)
	}
	s := newServer(*host, *port, *secure)
	s.aliases = aliases

	mux := http.NewServeMux()
	mux.HandleFunc("/login", s.handleLoginPage)
	mux.HandleFunc("/api/login", s.handleLogin)
	mux.HandleFunc("/api/session", s.handleSession)
	mux.HandleFunc("/api/logout", s.handleLogout)
	mux.HandleFunc("/api/file", s.handleDownload)
	mux.HandleFunc("/ws", s.handleWS)
	mux.HandleFunc("/app.js", func(w http.ResponseWriter, r *http.Request) {
		s.serveFile(w, "web/app.js", "text/javascript; charset=utf-8")
	})
	mux.HandleFunc("/worklet.js", func(w http.ResponseWriter, r *http.Request) {
		s.serveFile(w, "web/worklet.js", "text/javascript; charset=utf-8")
	})
	mux.HandleFunc("/app.css", func(w http.ResponseWriter, r *http.Request) {
		s.serveFile(w, "web/app.css", "text/css; charset=utf-8")
	})
	mux.HandleFunc("/", s.handleIndex)

	log.Printf("гейтвей на %s, сервер %s:%d", *addr, *host, *port)
	if err := http.ListenAndServe(*addr, mux); err != nil {
		log.Fatal(err)
	}
}
