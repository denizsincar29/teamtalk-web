// Package tt wraps the BearWare TeamTalk 5 SDK: one client instance per
// browser session, audio as raw PCM in both directions, plus каналы,
// участники, текстовый чат и файлы канала.
package tt

/*
#cgo CFLAGS: -I${SRCDIR}/../../third_party
#cgo LDFLAGS: -L${SRCDIR}/../../third_party/lib -lTeamTalk5 -Wl,-rpath,${SRCDIR}/../../third_party/lib
#include <stdlib.h>
#include <string.h>
#include <stdio.h>
#include "TeamTalk.h"

static int msg_event(TTMessage* m) { return m->nClientEvent; }
static int msg_source(TTMessage* m) { return m->nSource; }
static const char* msg_user_nick(TTMessage* m) { return m->user.szNickname; }
static int msg_user_id(TTMessage* m) { return m->user.nUserID; }
static int msg_user_channel(TTMessage* m) { return m->user.nChannelID; }
static int msg_chan_id(TTMessage* m) { return m->channel.nChannelID; }
static int msg_chan_parent(TTMessage* m) { return m->channel.nParentID; }
static const char* msg_chan_name(TTMessage* m) { return m->channel.szName; }
static const char* msg_text(TTMessage* m) { return m->textmessage.szMessage; }
static const char* msg_text_from(TTMessage* m) { return m->textmessage.szFromUsername; }
static int msg_text_type(TTMessage* m) { return m->textmessage.nMsgType; }
static int msg_text_channel(TTMessage* m) { return m->textmessage.nChannelID; }
static int msg_text_from_id(TTMessage* m) { return m->textmessage.nFromUserID; }
static int do_send_private_text(TTInstance* tt, int touserid, const char* text) {
    TextMessage m;
    memset(&m, 0, sizeof(m));
    m.nMsgType = MSGTYPE_USER;
    m.nToUserID = touserid;
    snprintf(m.szMessage, TT_STRLEN, "%s", text);
    return TT_DoTextMessage(tt, &m);
}
static int msg_file_id(TTMessage* m) { return m->remotefile.nFileID; }
static int msg_file_channel(TTMessage* m) { return m->remotefile.nChannelID; }
static long long msg_file_size(TTMessage* m) { return (long long)m->remotefile.nFileSize; }
static const char* msg_file_name(TTMessage* m) { return m->remotefile.szFileName; }
static const char* msg_file_user(TTMessage* m) { return m->remotefile.szUsername; }
static const char* msg_error(TTMessage* m) { return m->clienterrormsg.szErrorMsg; }
static int msg_errno(TTMessage* m) { return m->clienterrormsg.nErrorNo; }
static long udp_recv(TTInstance* tt) { ClientStatistics s; if (!TT_GetClientStatistics(tt, &s)) return -1; return (long)s.nUdpBytesRecv; }
static long udp_sent(TTInstance* tt) { ClientStatistics s; if (!TT_GetClientStatistics(tt, &s)) return -1; return (long)s.nUdpBytesSent; }

static const char* user_nick_by_id(TTInstance* tt, int uid) {
    static User u;
    if (!TT_GetUser(tt, uid, &u)) return "";
    return u.szNickname;
}
static int msg_transfer_id(TTMessage* m) { return m->filetransfer.nTransferID; }
static int msg_transfer_status(TTMessage* m) { return m->filetransfer.nStatus; }
static int do_recv_file(TTInstance* tt, int chanid, int fileid, const char* path) {
    return TT_DoRecvFile(tt, chanid, fileid, path);
}

static int do_send_channel_text(TTInstance* tt, int chanid, const char* text) {
    TextMessage m;
    memset(&m, 0, sizeof(m));
    m.nMsgType = MSGTYPE_CHANNEL;
    m.nChannelID = chanid;
    snprintf(m.szMessage, TT_STRLEN, "%s", text);
    return TT_DoTextMessage(tt, &m);
}
*/
import "C"

import (
	"errors"
	"fmt"
	"log"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
	"unsafe"
)

func cs(s string) *C.char { return C.CString(s) }

// Frame is one block of raw 16-bit PCM.
type Frame struct {
	Rate     int
	Channels int
	PCM      []byte
}

// Channel is a node of the server's channel tree.
type Channel struct {
	ID     int32  `json:"id"`
	Parent int32  `json:"parent"`
	Name   string `json:"name"`
}

// UserInfo is one participant.
type UserInfo struct {
	ID      int32  `json:"id"`
	Nick    string `json:"nick"`
	Channel int32  `json:"channel"`
}

// FileInfo is a file stored in a channel.
type FileInfo struct {
	ID      int32  `json:"id"`
	Channel int32  `json:"channel"`
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	From    string `json:"from"`
}

// Event is a coarse state change pushed to the browser.
type Event struct {
	// status | sync | files | text | join | left | loggedin | loggedout | moved
	Kind      string `json:"kind"`
	Text      string `json:"text,omitempty"`
	Nick      string `json:"nick,omitempty"`
	UserID    int32  `json:"user_id,omitempty"`
	ChannelID int32  `json:"channel_id,omitempty"`
	FromID    int32  `json:"from_id,omitempty"`
	Direct    bool   `json:"direct,omitempty"`
}

// Client is a single TeamTalk client instance.
type Client struct {
	tt unsafe.Pointer

	mu     sync.Mutex
	closed bool

	Audio  chan Frame
	Events chan Event

	chansMu sync.RWMutex
	chans   map[int32]chanInfo
	root    int32

	stateMu sync.RWMutex
	users   map[int32]UserInfo
	files   map[int32]FileInfo

	dirty    bool
	lastSync time.Time

	transfers map[int32]transferInfo // transferID → файл и путь
}

type transferInfo struct {
	FileID int32
	Path   string
}

type chanInfo struct {
	Name   string
	Parent int32
}

// Options describes how to log in and where to sit.
type Options struct {
	Host      string
	Port      int
	Nickname  string
	Username  string
	Password  string
	ChannelID int32 // 0 = root
	ChannelPW string
	// ChannelPath is a slash-separated channel path ("Альянс/Подканал"),
	// resolved after login once the channel list has arrived.
	ChannelPath string
}

// New connects, logs in and joins a channel. It returns once the instance is
// created; login progress is reported on Events.
func New(opt Options) (*Client, error) {
	c := &Client{
		Audio:     make(chan Frame, 64),
		Events:    make(chan Event, 64),
		chans:     make(map[int32]chanInfo),
		users:     make(map[int32]UserInfo),
		files:     make(map[int32]FileInfo),
		transfers: make(map[int32]transferInfo),
	}
	c.tt = C.TT_InitTeamTalkPoll()
	if c.tt == nil {
		return nil, errors.New("TT_InitTeamTalkPoll вернул NULL")
	}
	// Виртуальные звуковые устройства обязательны и на сервере без звуковой
	// карты: без них SDK не запускает ни декодирование входящего голоса
	// (вместо звука приходят блоки тишины), ни кодирование отправляемого.
	C.TT_InitSoundInputDevice(c.tt, C.INT32(C.TT_SOUNDDEVICE_ID_TEAMTALK_VIRTUAL))
	C.TT_InitSoundOutputDevice(c.tt, C.INT32(C.TT_SOUNDDEVICE_ID_TEAMTALK_VIRTUAL))
	host := cs(opt.Host)
	defer C.free(unsafe.Pointer(host))
	if C.TT_Connect(c.tt, host, C.INT32(opt.Port), C.INT32(opt.Port), 0, 0, 0) == 0 {
		C.TT_CloseTeamTalk(c.tt)
		return nil, errors.New("TT_Connect не принят")
	}
	go c.loop(opt)
	return c, nil
}

// loop is the only goroutine that talks to the TT instance's event queue.
func (c *Client) loop(opt Options) {
	defer close(c.Audio)
	defer close(c.Events)

	loggedIn := false
	joined := false
	loginAt := time.Time{}
	for {
		c.mu.Lock()
		closed := c.closed
		c.mu.Unlock()
		if closed {
			return
		}

		var msg C.TTMessage
		wait := C.INT32(100)
		if C.TT_GetMessage(c.tt, &msg, &wait) == 0 {
			// каналы приходят пачкой сразу после логина: даём им 600 мс
			if loggedIn && !joined && !loginAt.IsZero() && time.Since(loginAt) > 600*time.Millisecond {
				loginAt = time.Time{}
				id := opt.ChannelID
				if id == 0 && opt.ChannelPath != "" {
					if resolved, err := c.ResolvePath(opt.ChannelPath); err == nil {
						id = resolved
					} else {
						c.emit(Event{Kind: "status", Text: "канал не найден: " + err.Error()})
					}
				}
				if id == 0 {
					id = c.RootID()
				}
				C.TT_DoJoinChannelByID(c.tt, C.INT32(id), cs(opt.ChannelPW))
			}
			// изменения копим и отдаём браузеру пачкой
			if c.markedDirty() && time.Since(c.lastSyncTime()) > 200*time.Millisecond {
				c.setSynced()
				c.emit(Event{Kind: "sync"})
			}
			continue
		}
		switch int(C.msg_event(&msg)) {
		case C.CLIENTEVENT_CON_SUCCESS:
			C.TT_DoLogin(c.tt, cs(opt.Nickname), cs(opt.Username), cs(opt.Password))
		case C.CLIENTEVENT_CON_FAILED, C.CLIENTEVENT_CON_LOST, C.CLIENTEVENT_CON_CRYPT_ERROR:
			log.Printf("SDK: соединение закрыто, событие %d", int(C.msg_event(&msg)))
			c.emit(Event{Kind: "status", Text: "соединение с сервером потеряно"})
			return
		case C.CLIENTEVENT_CMD_MYSELF_LOGGEDIN:
			loggedIn = true
			loginAt = time.Now()
			c.chansMu.Lock()
			c.root = int32(C.TT_GetRootChannelID(c.tt))
			c.chansMu.Unlock()
			c.touch()
			c.emit(Event{Kind: "status", Text: "вошёл на сервер, захожу в канал"})
		case C.CLIENTEVENT_CMD_ERROR:
			c.emit(Event{Kind: "status", Text: fmt.Sprintf("сервер: %s (%d)",
				C.GoString(C.msg_error(&msg)), int(C.msg_errno(&msg)))})
		case C.CLIENTEVENT_CMD_USER_LOGGEDIN:
			uid := int32(C.msg_user_id(&msg))
			c.emit(Event{Kind: "loggedin", Nick: c.nickOrID(C.GoString(C.msg_user_nick(&msg)), uid),
				UserID: uid})
		case C.CLIENTEVENT_CMD_USER_LOGGEDOUT:
			uid := int32(C.msg_user_id(&msg))
			nick := c.nickOrID(C.GoString(C.msg_user_nick(&msg)), uid)
			c.dropUser(uid)
			c.emit(Event{Kind: "loggedout", Nick: nick, UserID: uid})
		case C.CLIENTEVENT_CMD_USER_JOINED:
			who := C.GoString(C.msg_user_nick(&msg))
			uid := int32(C.msg_user_id(&msg))
			chanID := int32(C.msg_user_channel(&msg))
			c.setUser(UserInfo{ID: uid, Nick: who, Channel: chanID})
			// слушаем каждого участника отдельно: микс TT_MUXED_USERID
			// подмешивает и наш собственный голос — получается эхо
			if uid != int32(C.TT_GetMyUserID(c.tt)) {
				C.TT_DoSubscribe(c.tt, C.INT32(uid), C.SUBSCRIBE_VOICE)
				C.TT_EnableAudioBlockEventEx(c.tt, C.INT32(uid), C.STREAMTYPE_VOICE,
					(*C.AudioFormat)(nil), 1)
			}
			c.emit(Event{Kind: "join", Nick: c.nickOrID(who, uid), UserID: uid, ChannelID: chanID})
			if !joined && who == opt.Nickname {
				joined = true
				c.emit(Event{Kind: "status", Text: "в канале, звук пошёл"})
			}
		case C.CLIENTEVENT_CMD_USER_UPDATE:
			uid := int32(C.msg_user_id(&msg))
			nick := C.GoString(C.msg_user_nick(&msg))
			chanID := int32(C.msg_user_channel(&msg))
			old, existed := c.user(uid)
			c.setUser(UserInfo{ID: uid, Nick: nick, Channel: chanID})
			if existed && old.Channel != chanID && chanID != 0 {
				c.emit(Event{Kind: "moved", Nick: nick, UserID: uid, ChannelID: chanID})
			}
		case C.CLIENTEVENT_CMD_USER_LEFT:
			uid := int32(C.msg_user_id(&msg))
			chanID := int32(C.msg_user_channel(&msg))
			c.dropUser(uid)
			c.emit(Event{Kind: "left", Nick: c.nickOrID(C.GoString(C.msg_user_nick(&msg)), uid),
				UserID: uid, ChannelID: chanID})
		case C.CLIENTEVENT_CMD_CHANNEL_NEW:
			id := int32(C.msg_chan_id(&msg))
			info := chanInfo{Name: C.GoString(C.msg_chan_name(&msg)), Parent: int32(C.msg_chan_parent(&msg))}
			c.chansMu.Lock()
			c.chans[id] = info
			c.chansMu.Unlock()
			c.touch()
			if os.Getenv("TT_DEBUG") != "" {
				log.Printf("канал id=%d parent=%d name=%q", id, info.Parent, info.Name)
			}
		case C.CLIENTEVENT_CMD_CHANNEL_REMOVE:
			c.chansMu.Lock()
			delete(c.chans, int32(C.msg_chan_id(&msg)))
			c.chansMu.Unlock()
			c.touch()
		case C.CLIENTEVENT_CMD_CHANNEL_UPDATE:
			c.chansMu.Lock()
			c.chans[int32(C.msg_chan_id(&msg))] = chanInfo{
				Name:   C.GoString(C.msg_chan_name(&msg)),
				Parent: int32(C.msg_chan_parent(&msg)),
			}
			c.chansMu.Unlock()
			c.touch()
		case C.CLIENTEVENT_CMD_FILE_NEW:
			f := FileInfo{
				ID:      int32(C.msg_file_id(&msg)),
				Channel: int32(C.msg_file_channel(&msg)),
				Name:    C.GoString(C.msg_file_name(&msg)),
				Size:    int64(C.msg_file_size(&msg)),
				From:    C.GoString(C.msg_file_user(&msg)),
			}
			c.stateMu.Lock()
			c.files[f.ID] = f
			c.stateMu.Unlock()
			c.emit(Event{Kind: "files", ChannelID: f.Channel})
		case C.CLIENTEVENT_CMD_FILE_REMOVE:
			c.stateMu.Lock()
			delete(c.files, int32(C.msg_file_id(&msg)))
			c.stateMu.Unlock()
			c.emit(Event{Kind: "files", ChannelID: int32(C.msg_file_channel(&msg))})
		case C.CLIENTEVENT_FILETRANSFER:
			tid := int32(C.msg_transfer_id(&msg))
			status := int(C.msg_transfer_status(&msg))
			if os.Getenv("TT_DEBUG") != "" {
				log.Printf("передача %d: статус %d", tid, status)
			}
			c.stateMu.Lock()
			info, ok := c.transfers[tid]
			if status == int(C.FILETRANSFER_FINISHED) || status == int(C.FILETRANSFER_ERROR) || status == int(C.FILETRANSFER_CLOSED) {
				delete(c.transfers, tid)
			}
			c.stateMu.Unlock()
			if !ok {
				continue
			}
			if status == int(C.FILETRANSFER_FINISHED) {
				c.emit(Event{Kind: "file_done", ChannelID: info.FileID, Text: info.Path})
			}
		case C.CLIENTEVENT_CMD_USER_TEXTMSG:
			direct := int(C.msg_text_type(&msg)) == int(C.MSGTYPE_USER)
			c.emit(Event{Kind: "text", Nick: c.nickOrID(C.GoString(C.msg_text_from(&msg)), int32(C.msg_text_from_id(&msg))),
				Text:      C.GoString(C.msg_text(&msg)),
				FromID:    int32(C.msg_text_from_id(&msg)),
				ChannelID: int32(C.msg_text_channel(&msg)),
				Direct:    direct})
		case C.CLIENTEVENT_USER_AUDIOBLOCK:
			if int32(C.msg_source(&msg)) == int32(C.TT_GetMyUserID(c.tt)) {
				break // себя не слушаем
			}
			blk := C.TT_AcquireUserAudioBlock(c.tt, C.STREAMTYPE_VOICE, C.INT32(C.msg_source(&msg)))
			if blk == nil {
				continue
			}
			n := int(blk.nSamples) * int(blk.nChannels) * 2
			if n > 0 && blk.lpRawAudio != nil {
				pcm := C.GoBytes(blk.lpRawAudio, C.int(n))
				f := Frame{Rate: int(blk.nSampleRate), Channels: int(blk.nChannels), PCM: pcm}
				select {
				case c.Audio <- f:
				default: // браузер не успевает — кадр теряем, звук не копим
				}
			}
			C.TT_ReleaseUserAudioBlock(c.tt, blk)
		default:
			if os.Getenv("TT_DEBUG") != "" {
				log.Printf("событие SDK %d", int(C.msg_event(&msg)))
			}
		}
	}
}

func (c *Client) emit(e Event) {
	select {
	case c.Events <- e:
	default:
	}
}

func (c *Client) setUser(u UserInfo) {
	c.stateMu.Lock()
	c.users[u.ID] = u
	c.stateMu.Unlock()
	c.touch()
}

// nickOrID подставляет ник из состояния, если в событии он не пришёл,
// и «участник #N» — если ника нет вовсе. Так в интерфейс не уходит пустота.
func (c *Client) nickOrID(nick string, uid int32) string {
	if strings.TrimSpace(nick) != "" {
		return nick
	}
	if u, ok := c.user(uid); ok && strings.TrimSpace(u.Nick) != "" {
		return u.Nick
	}
	// в событии и в нашем состоянии пусто — спрашиваем сам SDK
	c.mu.Lock()
	n := C.GoString(C.user_nick_by_id(c.tt, C.int(uid)))
	c.mu.Unlock()
	if strings.TrimSpace(n) != "" {
		return n
	}
	return fmt.Sprintf("участник #%d", uid)
}

// user возвращает сохранённого участника.
func (c *Client) user(id int32) (UserInfo, bool) {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	u, ok := c.users[id]
	return u, ok
}

func (c *Client) dropUser(id int32) {
	c.stateMu.Lock()
	delete(c.users, id)
	c.stateMu.Unlock()
	c.touch()
}

func (c *Client) touch() {
	c.stateMu.Lock()
	c.dirty = true
	c.stateMu.Unlock()
}

func (c *Client) markedDirty() bool {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	return c.dirty
}

func (c *Client) lastSyncTime() time.Time {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	return c.lastSync
}

func (c *Client) setSynced() {
	c.stateMu.Lock()
	c.dirty = false
	c.lastSync = time.Now()
	c.stateMu.Unlock()
}

// RootID returns the root channel id (0 until logged in).
func (c *Client) RootID() int32 {
	c.chansMu.RLock()
	defer c.chansMu.RUnlock()
	return c.root
}

// Channels returns the channel tree sorted by name.
func (c *Client) Channels() []Channel {
	c.chansMu.RLock()
	defer c.chansMu.RUnlock()
	out := make([]Channel, 0, len(c.chans))
	for id, info := range c.chans {
		out = append(out, Channel{ID: id, Parent: info.Parent, Name: info.Name})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Parent != out[j].Parent {
			return out[i].Parent < out[j].Parent
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

// Users returns participants sorted by nickname.
func (c *Client) Users() []UserInfo {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	out := make([]UserInfo, 0, len(c.users))
	for _, u := range c.users {
		out = append(out, u)
	}
	sort.Slice(out, func(i, j int) bool {
		return strings.ToLower(out[i].Nick) < strings.ToLower(out[j].Nick)
	})
	return out
}

// Files returns files visible in the channels.
func (c *Client) Files() []FileInfo {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	out := make([]FileInfo, 0, len(c.files))
	for _, f := range c.files {
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Channel != out[j].Channel {
			return out[i].Channel < out[j].Channel
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

// MyChannelID returns the channel the client currently sits in.
func (c *Client) MyChannelID() int32 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return int32(C.TT_GetMyChannelID(c.tt))
}

// MyUserID returns the client's own user id.
func (c *Client) MyUserID() int32 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return int32(C.TT_GetMyUserID(c.tt))
}

// JoinChannel moves the client into another channel.
func (c *Client) JoinChannel(id int32) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errors.New("клиент закрыт")
	}
	if C.TT_DoJoinChannelByID(c.tt, C.INT32(id), cs("")) < 0 {
		return errors.New("TT_DoJoinChannelByID отказал")
	}
	return nil
}

// SendChannelMessage posts a text message to the client's current channel.
func (c *Client) SendChannelMessage(text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return errors.New("пустое сообщение")
	}
	if len([]rune(text)) > 500 {
		return errors.New("слишком длинное сообщение")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errors.New("клиент закрыт")
	}
	chanID := C.TT_GetMyChannelID(c.tt)
	if chanID == 0 {
		return errors.New("нет канала")
	}
	body := cs(text)
	defer C.free(unsafe.Pointer(body))
	if C.do_send_channel_text(c.tt, chanID, body) < 0 {
		return errors.New("TT_DoTextMessage отказал")
	}
	return nil
}

// UploadFile кладёт локальный файл в текущий канал.
func (c *Client) UploadFile(path string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errors.New("клиент закрыт")
	}
	p := cs(path)
	defer C.free(unsafe.Pointer(p))
	id := C.TT_DoSendFile(c.tt, C.INT32(C.TT_GetMyChannelID(c.tt)), p)
	if id < 0 {
		return errors.New("TT_DoSendFile отказал")
	}
	if os.Getenv("TT_DEBUG") != "" {
		log.Printf("TT_DoSendFile: передача %d", int(id))
	}
	return nil
}

// DownloadFile просит сервер отдать файл канала на диск по указанному пути.
// По завершении приходит событие Kind="file_done" с тем же путём.
func (c *Client) DownloadFile(f FileInfo, path string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errors.New("клиент закрыт")
	}
	p := cs(path)
	defer C.free(unsafe.Pointer(p))
	tid := C.do_recv_file(c.tt, C.INT32(f.Channel), C.INT32(f.ID), p)
	if tid < 0 {
		return errors.New("TT_DoRecvFile отказал")
	}
	c.stateMu.Lock()
	c.transfers[int32(tid)] = transferInfo{FileID: f.ID, Path: path}
	c.stateMu.Unlock()
	return nil
}

// SendPrivateMessage отправляет личное сообщение участнику.
func (c *Client) SendPrivateMessage(to int32, text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return errors.New("пустое сообщение")
	}
	if len([]rune(text)) > 500 {
		return errors.New("слишком длинное сообщение")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errors.New("клиент закрыт")
	}
	body := cs(text)
	defer C.free(unsafe.Pointer(body))
	if C.do_send_private_text(c.tt, C.INT32(to), body) < 0 {
		return errors.New("TT_DoTextMessage отказал")
	}
	return nil
}

// ResolvePath maps "Кабинет/Подканал" (slashes, any depth) to a channel id.
// An empty path means the root channel.
func (c *Client) ResolvePath(path string) (int32, error) {
	c.chansMu.RLock()
	defer c.chansMu.RUnlock()
	if c.root == 0 {
		return 0, errors.New("каналы ещё не получены")
	}
	cur := c.root
	for _, seg := range strings.Split(strings.Trim(path, "/"), "/") {
		seg = strings.TrimSpace(seg)
		if seg == "" {
			continue
		}
		found := int32(0)
		for id, info := range c.chans {
			if info.Parent != cur {
				continue
			}
			if strings.EqualFold(info.Name, seg) || info.Name == seg {
				found = id
				break
			}
		}
		if found == 0 {
			return 0, fmt.Errorf("канал %q не найден", seg)
		}
		cur = found
	}
	return cur, nil
}

// UDPStats возвращает, сколько байт ушло и пришло по UDP (для диагностики).
func (c *Client) UDPStats() (recv, sent int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return int64(C.udp_recv(c.tt)), int64(C.udp_sent(c.tt))
}

// InitVirtualSoundInput opens the SDK's dummy capture device so that the
// normal voice-transmission path can be used (no real microphone needed).
func (c *Client) InitVirtualSoundInput() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return C.TT_InitSoundInputDevice(c.tt, C.INT32(C.TT_SOUNDDEVICE_ID_TEAMTALK_VIRTUAL)) != 0
}

// EnableVoiceTransmission turns the classic "transmit microphone" state on/off.
func (c *Client) EnableVoiceTransmission(on bool) bool {
	v := C.TTBOOL(0)
	if on {
		v = 1
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return C.TT_EnableVoiceTransmission(c.tt, v) != 0
}

// SendPCM queues microphone audio for transmission. The SDK encodes it.
func (c *Client) SendPCM(pcm []byte, rate, channels int) error {
	if len(pcm) == 0 {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errors.New("клиент закрыт")
	}
	var blk C.AudioBlock
	blk.nStreamID = 1
	blk.nSampleRate = C.INT32(rate)
	blk.nChannels = C.INT32(channels)
	blk.nSamples = C.INT32(len(pcm) / 2 / channels)
	blk.lpRawAudio = C.CBytes(pcm)
	defer C.free(blk.lpRawAudio)
	if C.TT_InsertAudioBlock(c.tt, &blk) == 0 {
		return errors.New("TT_InsertAudioBlock отказал")
	}
	return nil
}

// Close disconnects and frees the instance. Safe to call twice.
func (c *Client) Close() {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	c.closed = true
	tt := c.tt
	c.mu.Unlock()

	C.TT_DoLogout(tt)
	time.Sleep(50 * time.Millisecond)
	C.TT_CloseTeamTalk(tt)
}
