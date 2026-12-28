package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/caden-cjs/mortise/discovery"
	"github.com/caden-cjs/mortise/internal/webconsole"
	"github.com/libp2p/go-libp2p/core/peer"
)

func runDiscovery(args []string, out, diag io.Writer) int {
	flags := flag.NewFlagSet("discover", flag.ContinueOnError)
	flags.SetOutput(diag)
	webEnabled := flags.Bool("web", false, "start the read-only web console")
	bindIP := flags.String("web-bind", "", "bind the web console to an explicit RFC1918 IPv4 address (requires --web)")
	if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 || *bindIP != "" && !*webEnabled {
		fmt.Fprintln(diag, "usage: mortise discover [--web [--web-bind RFC1918_IPV4]]")
		return 2
	}
	if err := webconsole.ValidateBindIP(*bindIP); err != nil {
		fmt.Fprintln(diag, "--web-bind must be a private RFC1918 IPv4 address")
		return 2
	}
	var writeMu sync.Mutex
	service, err := discovery.NewService(os.Getenv("MORTISE_NETWORK_PSK"), func(id peer.ID) {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = json.NewEncoder(out).Encode(map[string]string{"status": "joined", "peerId": id.String()})
	})
	if err != nil {
		fmt.Fprintln(diag, err)
		return 2
	}
	var web *webconsole.Server
	var state *webconsole.State
	if *webEnabled {
		state = webconsole.NewState("")
		service.SetConnectionHandler(func(id peer.ID, online bool, count int) {
			status := "left"
			if online {
				status = "joined"
			}
			state.ChangePeer(webconsole.Peer{PeerID: id.String(), Online: online, Connections: count, LastSeen: time.Now().UTC()}, status)
		})
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := service.Start(ctx); err != nil {
		fmt.Fprintln(diag, err)
		return 1
	}
	if ctx.Err() != nil {
		_ = shutdownDiscovery(service)
		return 0
	}
	if *webEnabled {
		local := service.AddrInfo().ID.String()
		state.SetLocalPeerID(local)
		copyPeers := func() {
			peers := service.PeerSnapshots()
			projected := make([]webconsole.Peer, 0, len(peers))
			for _, candidate := range peers {
				projected = append(projected, webconsole.Peer{PeerID: candidate.PeerID, Online: candidate.Online, Connections: candidate.Connections, LastSeen: candidate.LastSeen})
			}
			state.SetPeers(projected)
		}
		copyPeers()
		web, err = webconsole.Listen(state, *bindIP)
		if err != nil {
			_ = shutdownDiscovery(service)
			fmt.Fprintln(diag, "failed to start local web console")
			return 1
		}
		fmt.Fprintf(diag, "web console: %s\n", web.URL())
		go func() {
			ticker := time.NewTicker(time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					copyPeers()
				}
			}
		}()
	}
	writeMu.Lock()
	err = json.NewEncoder(out).Encode(map[string]string{"status": "ready", "peerId": service.AddrInfo().ID.String()})
	writeMu.Unlock()
	if err != nil {
		if web != nil {
			shutdownWeb(web)
		}
		_ = shutdownDiscovery(service)
		return 1
	}
	code := 0
	if web == nil {
		<-ctx.Done()
	} else {
		select {
		case <-ctx.Done():
		case err := <-web.Done():
			if err != nil {
				fmt.Fprintln(diag, "local web console stopped unexpectedly")
				code = 1
			}
		}
	}
	if web != nil {
		if err := shutdownWeb(web); err != nil {
			fmt.Fprintln(diag, "failed to stop local web console")
			code = 1
		}
	}
	if err := shutdownDiscovery(service); err != nil {
		fmt.Fprintln(diag, "failed to close discovery service")
		return 1
	}
	return code
}

func shutdownWeb(server *webconsole.Server) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return server.Close(ctx)
}

func shutdownDiscovery(service *discovery.Service) error {
	done := make(chan error, 1)
	go func() { done <- service.Close() }()
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	select {
	case err := <-done:
		return err
	case <-timer.C:
		return context.DeadlineExceeded
	}
}
