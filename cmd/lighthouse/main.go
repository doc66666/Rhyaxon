// Lighthouse serves authenticated Rhyaxon rendezvous and opaque circuits.
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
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
	revoke := flag.Bool("revoke", false, "read one lighthouse code on stdin and revoke future registration")
	invite := flag.Bool("invite", false, "issue a reusable 24h lighthouse code and exit")
	flag.Parse()
	if *revoke {
		in := bufio.NewScanner(os.Stdin)
		if !in.Scan() {
			log.Fatal("expected one lighthouse code on stdin")
		}
		if err := mesh.RevokeLighthouseEntry(*state, in.Text()); err != nil {
			log.Fatal(err)
		}
		return
	}
	if *invite {
		code, until, err := mesh.IssueLighthouseEntry(*state)
		if err != nil {
			log.Fatal(err)
		}
		log.Printf("可供多台设备重复使用，有效至 %s", until.Local().Format("2006-01-02 15:04:05 MST"))
		fmt.Println(code)
		return
	}
	if *init != "" {
		if err := mesh.InitLighthouse(*state, *init); err != nil {
			log.Fatal(err)
		}
		log.Print("Created lighthouse.json in the private service directory. Keep it on the server. Use -invite to issue a shared registration code.")
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := mesh.ServeLighthouse(ctx, *state, *addr, !*tcpOnly); err != nil {
		log.Fatal(err)
	}
}
