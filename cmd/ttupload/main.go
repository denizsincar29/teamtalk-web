// Command ttupload кладёт файл в канал TeamTalk — для проверки вкладки «Файлы».
package main

import (
	"flag"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/denizsincar29/teamtalk-web/internal/tt"
)

func main() {
	path := flag.String("file", "", "файл для загрузки")
	host := flag.String("host", "denizsincar.ru", "")
	flag.Parse()
	if *path == "" {
		log.Fatal("нужен -file")
	}
	if _, err := os.Stat(*path); err != nil {
		log.Fatal(err)
	}

	c, err := tt.New(tt.Options{
		Host: *host, Port: 10333,
		Nickname: os.Getenv("TT_NICK"), Username: os.Getenv("TT_USER"), Password: os.Getenv("TT_PASS"),
	})
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()

	for ev := range c.Events {
		if ev.Kind == "status" && ev.Text == "в канале, звук пошёл" {
			break
		}
	}

	if err := c.UploadFile(*path); err != nil {
		log.Fatal(err)
	}
	name := filepath.Base(*path)
	log.Printf("отправил %s, ждём появления в канале", name)

	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		for _, f := range c.Files() {
			if f.Name == name {
				log.Printf("файл в канале: %s, %d байт, канал %d", f.Name, f.Size, f.Channel)
				return
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	log.Print("файл не появился в списке (проверьте права на загрузку)")
}
