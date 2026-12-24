// devrelay is a stand-in for the hub's terminal relay. Local tests only: one shared token, no accounts.
package main

import (
	"flag"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/Neel-thumar/linkwell-terminal/internal/relay"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:3900", "")
	flag.Parse()
	d := &relay.Dev{Token: os.Getenv("DEVRELAY_TOKEN")}
	if d.Token == "" {
		log.Fatal("set DEVRELAY_TOKEN")
	}
	h := d.Handler()
	go func() {
		for last := int64(0); ; time.Sleep(5 * time.Second) {
			if n := d.Bytes.Load(); n != last {
				log.Printf("to phone: %d bytes (+%d)", n, n-last)
				last = n
			}
		}
	}()
	log.Print("dev relay on ", *addr)
	log.Fatal(http.ListenAndServe(*addr, h))
}
