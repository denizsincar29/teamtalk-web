// Command ttsend проверяет передачу звука в канал: шлёт тон и печатает отказы SDK.
package main

import (
	"flag"
	"log"
	"math"
	"os"
	"time"

	"github.com/denizsincar29/teamtalk-web/internal/tt"
)

func main() {
	host := flag.String("host", "denizsincar.ru", "")
	port := flag.Int("port", 10333, "")
	secs := flag.Int("secs", 10, "")
	classicVoice := flag.Bool("classic", false, "включить обычную передачу голоса (без InsertAudioBlock)")
	flag.Parse()

	c, err := tt.New(tt.Options{
		Host: *host, Port: *port,
		Nickname: os.Getenv("TT_NICK"), Username: os.Getenv("TT_USER"), Password: os.Getenv("TT_PASS"),
	})
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()

	deadline := time.After(15 * time.Second)
waitJoin:
	for {
		select {
		case ev := <-c.Events:
			log.Printf("%s: %s", ev.Kind, ev.Text)
			if ev.Kind == "status" && ev.Text == "в канале, звук пошёл" {
				break waitJoin
			}
		case <-deadline:
			log.Fatal("не вошёл в канал")
		}
	}

	if *classicVoice {
		// классический путь: устройство ввода + TT_EnableVoiceTransmission
		log.Printf("виртуальный вход: %v", c.InitVirtualSoundInput())
		log.Printf("передача голоса включена: %v", c.EnableVoiceTransmission(true))
		time.Sleep(6 * time.Second)
		c.EnableVoiceTransmission(false)
		return
	}

	time.Sleep(2 * time.Second)
	rv, sd := c.UDPStats()
	log.Printf("UDP до передачи: принято %d, отправлено %d", rv, sd)

	rate, f := 48000, 440.0
	blockMs := 100
	nSamples := rate * blockMs / 1000
	// параллельно слушаем микс: если наш тон вернулся — передача работает
	peak := make(chan int, 1)
	go func() {
		best := 0
		deadline := time.After(time.Duration(*secs+4) * time.Second)
		for {
			select {
			case fr, ok := <-c.Audio:
				if !ok {
					peak <- best
					return
				}
				for i := 0; i+1 < len(fr.PCM); i += 2 {
					v := int(int16(uint16(fr.PCM[i]) | uint16(fr.PCM[i+1])<<8))
					if v < 0 {
						v = -v
					}
					if v > best {
						best = v
					}
				}
			case <-deadline:
				peak <- best
				return
			}
		}
	}()
	buf := make([]byte, nSamples*2)
	ok, fail := 0, 0
	start := time.Now()
	for time.Since(start) < time.Duration(*secs)*time.Second {
		n := int(time.Since(start).Seconds() * float64(rate))
		for i := 0; i < nSamples; i++ {
			v := int16(16000 * math.Sin(2*math.Pi*f*float64(n+i)/float64(rate)))
			buf[i*2] = byte(uint16(v))
			buf[i*2+1] = byte(uint16(v) >> 8)
		}
		if err := c.SendPCM(buf, rate, 1); err != nil {
			fail++
		} else {
			ok++
		}
		time.Sleep(time.Duration(blockMs) * time.Millisecond)
	}
	log.Printf("кадров принято SDK: %d, отказано: %d", ok, fail)
	rv2, sd2 := c.UDPStats()
	log.Printf("UDP после передачи: принято %d (+%d), отправлено %d (+%d)", rv2, rv2-rv, sd2, sd2-sd)
	log.Printf("пик в миксе канала: %d из 32767", <-peak)
}
