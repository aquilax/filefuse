package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/signal"
	"path"
	"strings"
	"syscall"

	"github.com/hanwen/go-fuse/v3/fs"
	"github.com/hanwen/go-fuse/v3/fuse"
)

type indexRoot struct {
	fs.Inode
	indexFile string
}

func (r *indexRoot) OnAdd(ctx context.Context) {
	f, err := os.Open(r.indexFile)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to open index: %v\n", err)
		return
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		raw := strings.TrimSpace(scanner.Text())
		if raw == "" || raw == "." || raw == "./" {
			continue
		}

		isDir := strings.HasSuffix(raw, "/")
		clean := strings.TrimPrefix(raw, "./")
		clean = strings.Trim(clean, "/")
		if clean == "" {
			continue
		}

		dirPath, base := path.Split(clean)
		parent := &r.Inode

		// Create intermediate directories
		if dirPath != "" {
			for _, part := range strings.Split(strings.Trim(dirPath, "/"), "/") {
				ch := parent.GetChild(part)
				if ch == nil {
					ch = parent.NewPersistentInode(ctx, &fs.Inode{}, fs.StableAttr{Mode: fuse.S_IFDIR})
					parent.AddChild(part, ch, false)
				}
				parent = ch
			}
		}

		// Create leaf node (directory or empty 0-byte file)
		if parent.GetChild(base) == nil {
			if isDir {
				ch := parent.NewPersistentInode(ctx, &fs.Inode{}, fs.StableAttr{Mode: fuse.S_IFDIR})
				parent.AddChild(base, ch, false)
			} else {
				ch := parent.NewPersistentInode(ctx, &fs.MemRegularFile{Data: nil}, fs.StableAttr{Mode: fuse.S_IFREG})
				parent.AddChild(base, ch, false)
			}
		}
	}
}

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintf(os.Stderr, "Usage: %s <index.txt> <mountpoint>\n", os.Args[0])
		os.Exit(1)
	}

	os.MkdirAll(os.Args[2], 0755)
	root := &indexRoot{indexFile: os.Args[1]}
	server, err := fs.Mount(os.Args[2], root, &fs.Options{})
	if err != nil {
		fmt.Fprintf(os.Stderr, "Mount failed: %v\n", err)
		os.Exit(1)
	}

	// Unmount cleanly on Ctrl+C / SIGTERM
	c := make(chan os.Signal, 1)
	signal.Notify(c, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-c
		server.Unmount()
	}()

	server.Wait()
}
