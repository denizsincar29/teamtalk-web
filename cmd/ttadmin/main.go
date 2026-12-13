// Command ttadmin создаёт на сервере TeamTalk учётку для веб-гейтвея.
package main

/*
#cgo CFLAGS: -I${SRCDIR}/../../third_party
#cgo LDFLAGS: -L${SRCDIR}/../../third_party/lib -lTeamTalk5 -Wl,-rpath,${SRCDIR}/../../third_party/lib
#include <stdlib.h>
#include <string.h>
#include <stdio.h>
#include "TeamTalk.h"

static int msg_event(TTMessage* m) { return m->nClientEvent; }
static const char* msg_error(TTMessage* m) { return m->clienterrormsg.szErrorMsg; }
static int msg_errno(TTMessage* m) { return m->clienterrormsg.nErrorNo; }

static void fill_account(UserAccount* a, const char* user, const char* pass, const char* note, unsigned int rights) {
    memset(a, 0, sizeof(*a));
    snprintf(a->szUsername, TT_STRLEN, "%s", user);
    snprintf(a->szPassword, TT_STRLEN, "%s", pass);
    snprintf(a->szNote, TT_STRLEN, "%s", note);
    a->uUserType = USERTYPE_DEFAULT;
    a->uUserRights = rights;
}
*/
import "C"

import (
	"crypto/rand"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"encoding/base64"
)

func main() {
	host := "denizsincar.ru"
	port := 10333
	adminUser := os.Getenv("TT_USER")
	adminPass := os.Getenv("TT_PASS")
	newUser := "webguest"
	note := "web gateway"

	// права: мультилогин, видеть всех, передавать голос, текст в юзера и в канал
	rights := uint32(0x00000001 | 0x00000002 | 0x00001000 | 0x00400000 | 0x00800000)

	pass := os.Getenv("TT_NEWPASS")
	if pass == "" {
		buf := make([]byte, 18)
		if _, err := rand.Read(buf); err != nil {
			log.Fatal(err)
		}
		pass = base64.RawURLEncoding.EncodeToString(buf)
	}

	tt := C.TT_InitTeamTalkPoll()
	if tt == nil {
		log.Fatal("TT_InitTeamTalkPoll: nil")
	}
	defer C.TT_CloseTeamTalk(tt)

	if C.TT_Connect(tt, C.CString(host), C.INT32(port), C.INT32(port), 0, 0, 0) == 0 {
		log.Fatal("TT_Connect не принят")
	}

	deadline := time.Now().Add(30 * time.Second)
	done := false
	for time.Now().Before(deadline) && !done {
		var msg C.TTMessage
		wait := C.INT32(200)
		if C.TT_GetMessage(tt, &msg, &wait) == 0 {
			continue
		}
		switch int(C.msg_event(&msg)) {
		case C.CLIENTEVENT_CON_SUCCESS:
			C.TT_DoLogin(tt, C.CString("ttadmin"), C.CString(adminUser), C.CString(adminPass))
		case C.CLIENTEVENT_CON_FAILED, C.CLIENTEVENT_CON_LOST:
			log.Fatal("соединение не удалось")
		case C.CLIENTEVENT_CMD_MYSELF_LOGGEDIN:
			var acc C.UserAccount
			C.fill_account(&acc, C.CString(newUser), C.CString(pass), C.CString(note), C.uint(rights))
			if C.TT_DoNewUserAccount(tt, &acc) < 0 {
				log.Fatal("TT_DoNewUserAccount вернул -1")
			}
			log.Printf("отправил запрос на создание %q", newUser)
		case C.CLIENTEVENT_CMD_SUCCESS:
			if C.msg_event(&msg) == C.CLIENTEVENT_CMD_SUCCESS {
				log.Printf("учётка %q создана", newUser)
				done = true
			}
		case C.CLIENTEVENT_CMD_ERROR:
			log.Fatalf("сервер: %s (%d)", C.GoString(C.msg_error(&msg)), int(C.msg_errno(&msg)))
		}
	}
	if !done {
		log.Fatal("сервер не подтвердил создание учётки")
	}

	path := filepath.Join(os.Getenv("HOME"), ".config", "teamtalk-web", "webguest.env")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		log.Fatal(err)
	}
	body := fmt.Sprintf("TT_USER=%s\nTT_PASS=%s\n", newUser, pass)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("готово: %s (пароль в %s)\n", newUser, path)
}
