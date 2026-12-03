// Command webapp serves "Files": a copy of Ubuntu's Files app in the
// browser, on a real ext4 virtual disk, with a Trash and a Recover page.
//
// On start it creates disk/web.img (512 MB, an Ubuntu-like home) if it is
// missing. It needs debugfs and mke2fs, but no root and no mount.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"recovery-lab/internal/disk"
	"recovery-lab/internal/recovery"
	"recovery-lab/internal/vfs"
)

// homeFolders are created in a new image, as in a fresh Ubuntu home.
var homeFolders = []string{"Desktop", "Documents", "Downloads", "Music", "Pictures", "Public", "Templates", "Videos"}

type config struct {
	image     string
	sizeMB    int
	addr      string
	reset     bool
	seed      string
	maxUpload int64 // MB per request
}

func main() {
	var c config
	flag.StringVar(&c.image, "image", "disk/web.img", "image path")
	flag.IntVar(&c.sizeMB, "size", 512, "image size in MB, used only when creating")
	flag.StringVar(&c.addr, "addr", "127.0.0.1:8080", "listen address")
	flag.BoolVar(&c.reset, "reset", false, "delete the image and its state, and create them fresh")
	flag.StringVar(&c.seed, "seed", "", "host folder whose files are copied into the home folders when the disk is created")
	flag.Int64Var(&c.maxUpload, "max-upload", 200, "upload limit in MB per request")
	flag.Parse()
	if err := run(c); err != nil {
		log.Fatal(err)
	}
}

func run(c config) error {
	if err := prepareDisk(c); err != nil {
		return err
	}
	fsys, err := vfs.Open(c.image, statePath(c.image))
	if err != nil {
		return err
	}
	rec := recovery.New(fsys)
	defer rec.Close() // removes the scan folders

	ln, err := net.Listen("tcp", c.addr)
	if err != nil {
		return err
	}
	d, err := fsys.Disk()
	if err != nil {
		return err
	}
	fmt.Printf("Files is running at http://%s (disk: %s, %d MB, %d MB free)\n",
		ln.Addr(), c.image, d.Total>>20, d.Free>>20)

	srv := &http.Server{
		Handler:           newServer(fsys, rec, c.maxUpload<<20, isLoopback(ln.Addr())).handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	srv.RegisterOnShutdown(rec.Close) // ends running scans, and with them their event streams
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

// statePath is the state file next to the image: disk/web.img → disk/web-state.json.
func statePath(img string) string {
	return strings.TrimSuffix(img, filepath.Ext(img)) + "-state.json"
}

func isLoopback(a net.Addr) bool {
	t, ok := a.(*net.TCPAddr)
	return ok && t.IP.IsLoopback()
}

// prepareDisk creates the image if it is missing (or on --reset): a skeleton
// home in a temp folder, seed files sorted into it by type, then mke2fs -d.
func prepareDisk(c config) error {
	if filepath.Base(c.image) == "lab.img" {
		return errors.New("refusing to use lab.img: the CLI lab image must stay untouched")
	}
	if !disk.Available() {
		return errors.New("debugfs and mke2fs are needed: install e2fsprogs")
	}
	if c.reset {
		for _, p := range []string{c.image, statePath(c.image)} {
			if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	if _, err := os.Stat(c.image); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(c.image), 0o755); err != nil {
		return err
	}
	skel, err := os.MkdirTemp("", "recovery-lab-skel-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(skel)
	for _, d := range homeFolders {
		if err := os.Mkdir(filepath.Join(skel, d), 0o755); err != nil {
			return err
		}
	}
	if c.seed != "" {
		if err := seedFiles(c.seed, skel); err != nil {
			return fmt.Errorf("seed %s: %w", c.seed, err)
		}
	}
	return disk.Create(c.image, c.sizeMB, skel)
}

// seedFolder is the home folder a seed file goes to.
func seedFolder(name string) string {
	switch vfs.TypeOf(name, false) {
	case "image":
		return "Pictures"
	case "audio":
		return "Music"
	case "video":
		return "Videos"
	case "pdf", "document", "sheet", "slides":
		return "Documents"
	}
	return "Downloads"
}

// seedFiles copies the regular files at the top of dir into the skeleton.
// shortcut: subfolders of the seed folder are skipped; copy them too if seeds ever need structure.
func seedFiles(dir, skel string) error {
	es, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range es {
		if !e.Type().IsRegular() {
			continue
		}
		name := vfs.Sanitize(e.Name())
		if err := copyFile(filepath.Join(dir, e.Name()), filepath.Join(skel, seedFolder(name), name)); err != nil {
			return err
		}
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}
