// Lighthouse serves authenticated Rhyaxon rendezvous and opaque circuits.
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/doc66666/Rhyaxon/internal/mesh"
)

func main() {
	state := flag.String("state", ".lighthouse", "private service directory")
	addr := flag.String("listen", "127.0.0.1:49285", "TCP and UDP listen address")
	init := flag.String("init", "", "create a new client access file for this IPv4:port and exit")
	tcpOnly := flag.Bool("tcp-only", false, "run without UDP rendezvous")
	flag.Parse()
	if *init != "" {
		if err := mesh.InitLighthouse(*state, *init); err != nil {
			log.Fatal(err)
		}
		log.Print("Created lighthouse.json in the private service directory. Distribute only this file to approved devices.")
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := mesh.ServeLighthouse(ctx, *state, *addr, !*tcpOnly); err != nil {
		log.Fatal(err)
	}
}
