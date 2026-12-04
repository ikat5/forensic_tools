// Command webapp is the developer web server: it serves the user interface of
// the desktop app (cmd/files-recovery) to a browser, on its own virtual disk.
//
// On start it creates disk/web.img (512 MB, an Ubuntu-like home) if it is
// missing. It needs debugfs and mke2fs, but no root and no mount.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"recovery-lab/internal/app"
	"recovery-lab/internal/httpapi"
)

type config struct {
	app.Config
	addr      string
	maxUpload int64 // MB per request
}

func main() {
	var c config
	flag.StringVar(&c.Image, "image", "disk/web.img", "image path")
	flag.IntVar(&c.SizeMB, "size", 512, "image size in MB, used only when creating")
	flag.StringVar(&c.addr, "addr", "127.0.0.1:8080", "listen address")
	flag.BoolVar(&c.Reset, "reset", false, "delete the image and its state, and create them fresh")
	flag.StringVar(&c.Seed, "seed", "", "host folder whose files are copied into the home folders when the disk is created")
	flag.Int64Var(&c.maxUpload, "max-upload", 200, "upload limit in MB per request")
	flag.Parse()
	c.State = app.StatePath(c.Image)
	if err := run(c); err != nil {
		log.Fatal(err)
	}
}

func run(c config) error {
	if err := app.Prepare(c.Config); err != nil {
		return err
	}
	a, err := app.Open(c.Config)
	if err != nil {
		return err
	}
	defer a.Close() // removes the scan folders

	ln, err := net.Listen("tcp", c.addr)
	if err != nil {
		return err
	}
	d, err := a.Disk.Info()
	if err != nil {
		return err
	}
	fmt.Printf("Files is running at http://%s (disk: %s, %d MB, %d MB free)\n",
		ln.Addr(), c.Image, d.Total>>20, d.Free>>20)

	srv := &http.Server{
		Handler:           httpapi.New(a, c.maxUpload<<20, isLoopback(ln.Addr())),
		ReadHeaderTimeout: 10 * time.Second,
	}
	srv.RegisterOnShutdown(a.Close) // ends running scans, and with them their event streams
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return srv.Shutdown(shutdown)
}

func isLoopback(a net.Addr) bool {
	t, ok := a.(*net.TCPAddr)
	return ok && t.IP.IsLoopback()
}
