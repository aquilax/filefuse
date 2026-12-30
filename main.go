package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/hanwen/go-fuse/v3/fs"
	"github.com/hanwen/go-fuse/v3/fuse"
)

type indexRoot struct {
	fs.Inode
	entries []indexEntry
}

type virtualNode struct {
	fs.Inode
	attr fuse.Attr
}

func (n *virtualNode) Getattr(_ context.Context, _ fs.FileHandle, out *fuse.AttrOut) syscall.Errno {
	out.Attr = n.attr
	return 0
}

func (n *virtualNode) Read(_ context.Context, _ fs.FileHandle, _ []byte, _ int64) (fuse.ReadResult, syscall.Errno) {
	return fuse.ReadResultData(nil), 0
}

func (r *indexRoot) OnAdd(ctx context.Context) {
	directories := make(map[string]bool)
	for _, entry := range r.entries {
		if entry.IsDir {
			directories[entry.Path] = true
		}
		for parent := path.Dir(entry.Path); parent != "." && parent != "/"; parent = path.Dir(parent) {
			directories[parent] = true
		}
	}
	sort.SliceStable(r.entries, func(i, j int) bool {
		return strings.Count(r.entries[i].Path, "/") < strings.Count(r.entries[j].Path, "/")
	})
	for _, entry := range r.entries {
		entry.IsDir = directories[entry.Path]
		addEntry(ctx, &r.Inode, entry)
	}
}

func addEntry(ctx context.Context, root *fs.Inode, entry indexEntry) {
	clean, ok := cleanPath(entry.Path)
	if !ok {
		return
	}
	parts := strings.Split(clean, "/")
	parent := root
	for _, part := range parts[:len(parts)-1] {
		parent = getOrAddNode(ctx, parent, part, true, indexEntry{Path: part, IsDir: true})
	}
	getOrAddNode(ctx, parent, parts[len(parts)-1], entry.IsDir, entry)
}

func getOrAddNode(ctx context.Context, parent *fs.Inode, name string, isDir bool, entry indexEntry) *fs.Inode {
	if child := parent.GetChild(name); child != nil {
		if node, ok := child.Operations().(*virtualNode); ok {
			applyMetadata(&node.attr, entry)
		}
		return child
	}
	mode := uint32(fuse.S_IFREG | 0444)
	if isDir {
		mode = uint32(fuse.S_IFDIR | 0555)
	}
	node := &virtualNode{attr: fuse.Attr{Mode: mode}}
	applyMetadata(&node.attr, entry)
	child := parent.NewPersistentInode(ctx, node, fs.StableAttr{Mode: mode})
	parent.AddChild(name, child, false)
	return child
}

func applyMetadata(attr *fuse.Attr, entry indexEntry) {
	if entry.HasSize {
		attr.Size = entry.Size
	}
	if entry.HasModTime {
		attr.SetTimes(nil, &entry.ModTime, nil)
	}
}

func main() {
	format := flag.String("format", "", "input format: paths, find, ls, lftp, ncdu, or opendirindexer (oi)")
	debug := flag.Bool("debug", false, "enable verbose FUSE request logging")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "Usage: %s --format FORMAT <index-or-archive> <mountpoint>\n", os.Args[0])
		flag.PrintDefaults()
	}
	flag.Parse()
	if *format == "" || flag.NArg() != 2 {
		flag.Usage()
		os.Exit(2)
	}
	entries, err := loadIndex(flag.Arg(0), *format)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to read index: %v\n", err)
		os.Exit(1)
	}
	if err := os.MkdirAll(flag.Arg(1), 0755); err != nil {
		fmt.Fprintf(os.Stderr, "failed to create mountpoint: %v\n", err)
		os.Exit(1)
	}
	root := &indexRoot{entries: entries}
	noCache := time.Duration(0)
	server, err := fs.Mount(flag.Arg(1), root, &fs.Options{
		MountOptions: fuse.MountOptions{DisableReadDirPlus: true, Debug: *debug},
		EntryTimeout: &noCache,
		AttrTimeout:  &noCache,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "Mount failed: %v\n", err)
		os.Exit(1)
	}
	log.Printf("mount available at %s", flag.Arg(1))

	c := make(chan os.Signal, 1)
	signal.Notify(c, os.Interrupt, syscall.SIGTERM)
	sig := <-c
	signal.Stop(c)
	log.Printf("received %s; unmounting %s", sig, flag.Arg(1))
	if err := server.Unmount(); err != nil {
		log.Printf("failed to unmount filesystem at %s: %v", flag.Arg(1), err)
		os.Exit(1)
	}
	log.Printf("unmounted filesystem at %s", flag.Arg(1))
}
