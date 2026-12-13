package main

/*
#cgo CFLAGS: -I${SRCDIR}/../../third_party
#cgo LDFLAGS: -L${SRCDIR}/../../third_party/lib -lTeamTalk5 -Wl,-rpath,${SRCDIR}/../../third_party/lib
#include <stdlib.h>
#include "TeamTalk.h"

static long udp_recv(TTInstance* tt) { ClientStatistics s; if (!TT_GetClientStatistics(tt, &s)) return -1; return (long)s.nUdpBytesRecv; }
static unsigned int blk_types(AudioBlock* b) { return (unsigned int)b->uStreamTypes; }
static int blk_samples(AudioBlock* b) { return (int)b->nSamples; }
static int msg_event(TTMessage* m) { return m->nClientEvent; }
static int msg_source(TTMessage* m) { return m->nSource; }
static const char* msg_user_nick(TTMessage* m) { return m->user.szNickname; }
static int msg_user_id(TTMessage* m) { return m->user.nUserID; }
static unsigned int subs_of(TTInstance* tt, int uid) { User u; if (!TT_GetUser(tt, uid, &u)) return 0; return (unsigned int)u.uLocalSubscriptions; }
static const char* msg_channel_name(TTMessage* m) { return m->channel.szName; }
*/
import "C"

import (
	"encoding/binary"
	"fmt"
	"log"
	"os"
	"strconv"
	"time"
	"unsafe"
)

func cs(s string) *C.char { return C.CString(s) }

// writeWAV пишет 16-битный моно WAV из сырых сэмплов.
func writeWAV(path string, rate int, pcm []byte) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	data := len(pcm)
	byteRate := rate * 2
	hdr := make([]byte, 44)
	copy(hdr[0:], "RIFF")
	binary.LittleEndian.PutUint32(hdr[4:], uint32(36+data))
	copy(hdr[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(hdr[16:], 16)
	binary.LittleEndian.PutUint16(hdr[20:], 1)
	binary.LittleEndian.PutUint16(hdr[22:], 1)
	binary.LittleEndian.PutUint32(hdr[24:], uint32(rate))
	binary.LittleEndian.PutUint32(hdr[28:], uint32(byteRate))
	binary.LittleEndian.PutUint16(hdr[32:], 2)
	binary.LittleEndian.PutUint16(hdr[34:], 16)
	copy(hdr[36:], "data")
	binary.LittleEndian.PutUint32(hdr[40:], uint32(data))
	if _, err := f.Write(hdr); err != nil {
		return err
	}
	_, err = f.Write(pcm)
	return err
}

func main() {
	host := "denizsincar.ru"
	port := 10333
	nick := "ttweb-audio"
	seconds := 8
	if len(os.Args) > 1 {
		host = os.Args[1]
	}
	if len(os.Args) > 2 {
		if p, err := strconv.Atoi(os.Args[2]); err == nil {
			port = p
		}
	}
	if len(os.Args) > 3 {
		nick = os.Args[3]
	}
	if len(os.Args) > 4 {
		if s, err := strconv.Atoi(os.Args[4]); err == nil {
			seconds = s
		}
	}
	user, pass := os.Getenv("TT_USER"), os.Getenv("TT_PASS")

	tt := C.TT_InitTeamTalkPoll()
	if tt == nil {
		log.Fatal("TT_InitTeamTalkPoll: nil")
	}
	defer C.TT_CloseTeamTalk(tt)

	if C.TT_Connect(tt, cs(host), C.INT32(port), C.INT32(port), 0, 0, 0) == 0 {
		log.Fatal("TT_Connect не принят")
	}
	log.Printf("вход virtual: %v, вход default: %v, выход virtual: %v, выход default: %v",
		C.TT_InitSoundInputDevice(tt, C.INT32(C.TT_SOUNDDEVICE_ID_TEAMTALK_VIRTUAL)) != 0,
		C.TT_InitSoundInputDevice(tt, 0) != 0,
		C.TT_InitSoundOutputDevice(tt, C.INT32(C.TT_SOUNDDEVICE_ID_TEAMTALK_VIRTUAL)) != 0,
		C.TT_InitSoundOutputDevice(tt, 0) != 0)
	log.Printf("подключаюсь к %s:%d", host, port)

	var pcm []byte
	rate := 48000
	blocks := 0
	deadline := time.Now().Add(time.Duration(seconds+30) * time.Second)
	failed := false
	joined := false
	startRecord := time.Time{}
	for time.Now().Before(deadline) {
		var msg C.TTMessage
		wait := C.INT32(200)
		if C.TT_GetMessage(tt, &msg, &wait) == 0 {
			if joined && !startRecord.IsZero() && time.Since(startRecord) > time.Duration(seconds)*time.Second {
				break
			}
			continue
		}
		switch int(C.msg_event(&msg)) {
		case C.CLIENTEVENT_CON_SUCCESS:
			if C.TT_DoLogin(tt, cs(nick), cs(user), cs(pass)) < 0 {
				log.Fatal("TT_DoLogin: -1")
			}
		case C.CLIENTEVENT_CON_FAILED, C.CLIENTEVENT_CON_LOST:
			log.Fatal("соединение потеряно")
		case C.CLIENTEVENT_CMD_MYSELF_LOGGEDIN:
			root := int(C.TT_GetRootChannelID(tt))
			C.TT_DoJoinChannelByID(tt, C.INT32(root), cs(""))
			log.Printf("залогинен, вхожу в root %d", root)
		case C.CLIENTEVENT_CMD_ERROR:
			log.Printf("ошибка сервера (source %d)", int(C.msg_source(&msg)))
			failed = true
		case C.CLIENTEVENT_CMD_USER_JOINED:
			who := C.GoString(C.msg_user_nick(&msg))
			log.Printf("юзер вошёл: %q (source %d, я %d)", who, int(C.msg_source(&msg)), int(C.TT_GetMyUserID(tt)))
			// подписываемся на голос каждого, кто в канале: микс учитывает подписки
			uid := C.msg_user_id(&msg)
			C.TT_DoSubscribe(tt, C.INT32(uid), C.SUBSCRIBE_VOICE)
			C.TT_EnableAudioBlockEventEx(tt, C.INT32(uid), C.STREAMTYPE_VOICE,
				(*C.AudioFormat)(nil), 1)
			log.Printf("подписался на %q (id %d), подписки=%#x", who, int(uid), uint32(C.subs_of(tt, uid)))
			if !joined && who == nick {
				joined = true
				startRecord = time.Now()
				ok := C.TT_EnableAudioBlockEventEx(tt, C.TT_MUXED_USERID, C.STREAMTYPE_VOICE,
					(*C.AudioFormat)(nil), 1)
				log.Printf("я в канале, приём микса: %v", ok != 0)
			}
		default:
			log.Printf("событие %d (source %d)", int(C.msg_event(&msg)), int(C.msg_source(&msg)))
		case C.CLIENTEVENT_USER_AUDIOBLOCK:
			blk := C.TT_AcquireUserAudioBlock(tt, C.STREAMTYPE_VOICE, C.INT32(C.msg_source(&msg)))
			if blk == nil {
				continue
			}
			if int(blk.nSampleRate) > 0 {
				rate = int(blk.nSampleRate)
			}
			n := int(blk.nSamples) * int(blk.nChannels) * 2
			if n > 0 && blk.lpRawAudio != nil {
				types := uint32(C.blk_types(blk))
				if blocks < 6 || types != 0 {
					log.Printf("блок: source=%d сэмплов=%d типы=%#x", int(C.msg_source(&msg)), int(C.blk_samples(blk)), types)
				}
				if types != 0 {
					pcm = append(pcm, C.GoBytes(blk.lpRawAudio, C.int(n))...)
				}
				blocks++
			}
			C.TT_ReleaseUserAudioBlock(tt, blk)
		}
		if joined && !startRecord.IsZero() && time.Since(startRecord) > time.Duration(seconds)*time.Second {
			break
		}
	}
	if failed {
		log.Fatal("сервер вернул ошибку")
	}
	log.Printf("блоков: %d, байт PCM: %d, частота: %d, длительность: %.1f с",
		blocks, len(pcm), rate, float64(len(pcm)/2)/float64(rate))
	rv := C.udp_recv(tt)
	log.Printf("UDP принято за сессию: %d байт", int64(rv))
	if err := writeWAV("/tmp/tt-mux.wav", rate, pcm); err != nil {
		log.Fatalf("wav: %v", err)
	}
	fmt.Println("ok")
	_ = unsafe.Sizeof(0)
}
