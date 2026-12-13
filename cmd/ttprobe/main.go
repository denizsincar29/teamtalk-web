package main

/*
#cgo CFLAGS: -I${SRCDIR}/../../third_party
#cgo LDFLAGS: -L${SRCDIR}/../../third_party/lib -lTeamTalk5 -Wl,-rpath,${SRCDIR}/../../third_party/lib
#include <stdlib.h>
#include "TeamTalk.h"

static int msg_event(TTMessage* m) { return m->nClientEvent; }
static int msg_source(TTMessage* m) { return m->nSource; }
static const char* msg_error(TTMessage* m) { return m->clienterrormsg.szErrorMsg; }
static int msg_errno(TTMessage* m) { return m->clienterrormsg.nErrorNo; }
static const char* msg_user_nick(TTMessage* m) { return m->user.szNickname; }
static const char* msg_channel_name(TTMessage* m) { return m->channel.szName; }
static const char* msg_text(TTMessage* m) { return m->textmessage.szMessage; }
static const char* msg_channel_from(TTMessage* m) { return m->textmessage.szFromUsername; }
*/
import "C"

import (
	"fmt"
	"log"
	"os"
	"strconv"
	"unsafe"

	"time"
)

func cs(s string) *C.char { return C.CString(s) }

func main() {
	host := "tt5us.bearware.dk"
	if len(os.Args) > 1 {
		host = os.Args[1]
	}
	port := 10333
	if len(os.Args) > 2 {
		if p, err := strconv.Atoi(os.Args[2]); err == nil {
			port = p
		}
	}
	nick := "ttweb-probe"
	user, pass := os.Getenv("TT_USER"), os.Getenv("TT_PASS")
	if len(os.Args) > 3 {
		nick = os.Args[3]
	}
	if len(os.Args) > 4 {
		user = os.Args[4]
	}
	if len(os.Args) > 5 {
		pass = os.Args[5]
	}

	tt := C.TT_InitTeamTalkPoll()
	if tt == nil {
		log.Fatal("TT_InitTeamTalkPoll вернул NULL")
	}
	defer C.TT_CloseTeamTalk(tt)

	log.Printf("подключаюсь к %s:%d как %q", host, port, nick)
	if C.TT_Connect(tt, cs(host), C.INT32(port), C.INT32(port), 0, 0, 0) == 0 {
		log.Fatal("TT_Connect не принят")
	}

	deadline := time.Now().Add(20 * time.Second)
	loggedIn := false
	for time.Now().Before(deadline) {
		wait := C.INT32(300)
		var msg C.TTMessage
		if C.TT_GetMessage(tt, &msg, &wait) == 0 {
			continue
		}
		ev := int(C.msg_event(&msg))
		switch ev {
		case C.CLIENTEVENT_CON_SUCCESS:
			log.Printf("TCP+UDP соединение установлено, логинюсь")
			if C.TT_DoLogin(tt, cs(nick), cs(user), cs(pass)) < 0 {
				log.Fatal("TT_DoLogin вернул -1")
			}
		case C.CLIENTEVENT_CON_FAILED:
			log.Fatal("соединение не удалось")
		case C.CLIENTEVENT_CMD_MYSELF_LOGGEDIN:
			loggedIn = true
			root := int(C.TT_GetRootChannelID(tt))
			log.Printf("залогинен, root-канал %d, вхожу", root)
			if C.TT_DoJoinChannelByID(tt, C.INT32(root), cs("")) < 0 {
				log.Fatal("TT_DoJoinChannelByID вернул -1")
			}
		case C.CLIENTEVENT_CMD_ERROR:
			log.Printf("ошибка сервера: %s (код %d)", C.GoString(C.msg_error(&msg)), int(C.msg_errno(&msg)))
		case C.CLIENTEVENT_CMD_USER_JOINED:
			if int(C.msg_source(&msg)) == int(C.TT_GetMyUserID(tt)) {
				log.Printf("я вошёл в канал, мой user id %d", int(C.TT_GetMyUserID(tt)))
			} else {
				log.Printf("юзер вошёл: %s", C.GoString(C.msg_user_nick(&msg)))
			}
		case C.CLIENTEVENT_CMD_USER_LEFT:
			log.Printf("юзер вышел: %s", C.GoString(C.msg_user_nick(&msg)))
		case C.CLIENTEVENT_CMD_CHANNEL_NEW:
			log.Printf("новый канал: %s", C.GoString(C.msg_channel_name(&msg)))
		case C.CLIENTEVENT_CMD_USER_TEXTMSG:
			log.Printf("текст от %s: %s", C.GoString(C.msg_channel_from(&msg)), C.GoString(C.msg_text(&msg)))
		default:
			log.Printf("событие %d (source %d)", ev, int(C.msg_source(&msg)))
		}
	}
	if !loggedIn {
		log.Fatal("не залогинился за 20 секунд")
	}
	time.Sleep(5 * time.Second)
	_ = unsafe.Sizeof(0)
	fmt.Println("ok")
}
