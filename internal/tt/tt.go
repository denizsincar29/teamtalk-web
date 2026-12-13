// Package tt wraps the BearWare TeamTalk 5 SDK: one client instance per
// browser session, audio as raw PCM in both directions.
package tt

/*
#cgo CFLAGS: -I${SRCDIR}/../../third_party
#cgo LDFLAGS: -L${SRCDIR}/../../third_party/lib -lTeamTalk5 -Wl,-rpath,${SRCDIR}/../../third_party/lib
#include <stdlib.h>
#include "TeamTalk.h"

static int msg_event(TTMessage* m) { return m->nClientEvent; }
static int msg_source(TTMessage* m) { return m->nSource; }
static const char* msg_user_nick(TTMessage* m) { return m->user.szNickname; }
static const char* msg_channel_name(TTMessage* m) { return m->channel.szName; }
static const char* msg_text(TTMessage* m) { return m->textmessage.szMessage; }
static const char* msg_text_from(TTMessage* m) { return m->textmessage.szFromUsername; }
static const char* msg_error(TTMessage* m) { return m->clienterrormsg.szErrorMsg; }
static int msg_errno(TTMessage* m) { return m->clienterrormsg.nErrorNo; }
static long udp_recv(TTInstance* tt) { ClientStatistics s; if (!TT_GetClientStatistics(tt, &s)) return -1; return (long)s.nUdpBytesRecv; }
static long udp_sent(TTInstance* tt) { ClientStatistics s; if (!TT_GetClientStatistics(tt, &s)) return -1; return (long)s.nUdpBytesSent; }
static int msg_chan_id(TTMessage* m) { return m->channel.nChannelID; }
static int msg_chan_parent(TTMessage* m) { return m->channel.nParentID; }
*/
import "C"

import (
	"errors"
	"fmt"
	"log"
	"os"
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

// Event is a coarse state change pushed to the browser.
type Event struct {
	Kind   string `json:"kind"` // status | user | text
	Text   string `json:"text,omitempty"`
	Nick   string `json:"nick,omitempty"`
	Joined bool   `json:"joined,omitempty"`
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
		Audio:  make(chan Frame, 64),
		Events: make(chan Event, 64),
		chans:  make(map[int32]chanInfo),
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
			c.emit(Event{Kind: "status", Text: "вошёл на сервер, захожу в канал"})
		case C.CLIENTEVENT_CMD_ERROR:
			c.emit(Event{Kind: "status", Text: fmt.Sprintf("сервер: %s (%d)",
				C.GoString(C.msg_error(&msg)), int(C.msg_errno(&msg)))})
		case C.CLIENTEVENT_CMD_USER_JOINED:
			who := C.GoString(C.msg_user_nick(&msg))
			c.emit(Event{Kind: "user", Nick: who, Joined: true})
			if !joined && who == opt.Nickname {
				joined = true
				ok := C.TT_EnableAudioBlockEventEx(c.tt, C.TT_MUXED_USERID, C.STREAMTYPE_VOICE,
					(*C.AudioFormat)(nil), 1)
				if ok == 0 {
					c.emit(Event{Kind: "status", Text: "не удалось включить приём звука"})
				} else {
					c.emit(Event{Kind: "status", Text: "в канале, звук пошёл"})
				}
			}
		case C.CLIENTEVENT_CMD_USER_LEFT:
			c.emit(Event{Kind: "user", Nick: C.GoString(C.msg_user_nick(&msg)), Joined: false})
		case C.CLIENTEVENT_CMD_CHANNEL_NEW:
			id := int32(C.msg_chan_id(&msg))
			c.chansMu.Lock()
			info := chanInfo{Name: C.GoString(C.msg_channel_name(&msg)), Parent: int32(C.msg_chan_parent(&msg))}
			c.chans[id] = info
			c.chansMu.Unlock()
			if os.Getenv("TT_DEBUG") != "" {
				log.Printf("канал id=%d parent=%d name=%q", id, info.Parent, info.Name)
			}
		case C.CLIENTEVENT_CMD_USER_TEXTMSG:
			c.emit(Event{Kind: "text", Nick: C.GoString(C.msg_text_from(&msg)),
				Text: C.GoString(C.msg_text(&msg))})
		case C.CLIENTEVENT_USER_AUDIOBLOCK:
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
		}
		_ = loggedIn
	}
}

func (c *Client) emit(e Event) {
	select {
	case c.Events <- e:
	default:
	}
}

// RootID returns the root channel id (0 until logged in).
func (c *Client) RootID() int32 {
	c.chansMu.RLock()
	defer c.chansMu.RUnlock()
	return c.root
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
