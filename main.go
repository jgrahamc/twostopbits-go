// Command twostopbits runs the Two Stop Bits web site.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"github.com/jgrahamc/twostopbits-go/internal/site"
	"github.com/jgrahamc/twostopbits-go/internal/store"
)

func main() {
	addr := flag.String("addr", ":8080", "address to listen on")
	data := flag.String("data", "www", "data directory")
	archive := flag.Bool("archive", true, "look for copies of stories in the Internet Archive")
	oversubmit := flag.Bool("enforce-oversubmit", false, "limit how fast new users can post, for when spam is a problem")
	flag.Parse()

	st, err := store.Open(*data)
	if err != nil {
		log.Fatal(err)
	}
	s, err := site.New(st, site.Options{Archive: *archive, EnforceOversubmit: *oversubmit})
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	s.Run(ctx)

	srv := &http.Server{
		Addr: *addr, Handler: s,
		ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute,
		MaxHeaderBytes: 64 << 10,
	}
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		<-ctx.Done()
		stop() // a second signal ends the program at once
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		srv.Shutdown(c)
	}()
	log.Printf("serving %s on %s", *data, *addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	<-finished
	s.Close()
}
