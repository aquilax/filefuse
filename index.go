package main

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/gzip"
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"time"
)

type indexEntry struct {
	Path       string
	IsDir      bool
	Size       uint64
	HasSize    bool
	ModTime    time.Time
	HasModTime bool
}

func loadIndex(filename, format, baseURL string) ([]indexEntry, error) {
	switch format {
	case "paths", "find", "ls", "lftp", "opendirindexer":
	default:
		return nil, fmt.Errorf("unsupported input format %q", format)
	}
	if format == "opendirindexer" && baseURL == "" {
		return nil, fmt.Errorf("--base-url is required for opendirindexer input")
	}
	switch {
	case strings.HasSuffix(strings.ToLower(filename), ".zip"):
		return loadZip(filename, format, baseURL)
	case strings.HasSuffix(strings.ToLower(filename), ".tar.gz"):
		f, err := os.Open(filename)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		zr, err := gzip.NewReader(f)
		if err != nil {
			return nil, err
		}
		defer zr.Close()
		return loadTar(zr, format, baseURL)
	case strings.HasSuffix(strings.ToLower(filename), ".tar"):
		f, err := os.Open(filename)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return loadTar(f, format, baseURL)
	case strings.HasSuffix(strings.ToLower(filename), ".gz"):
		f, err := os.Open(filename)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		zr, err := gzip.NewReader(f)
		if err != nil {
			return nil, err
		}
		defer zr.Close()
		return parseDump(zr, format, baseURL, "")
	default:
		f, err := os.Open(filename)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return parseDump(f, format, baseURL, "")
	}
}

func loadZip(filename, format, baseURL string) ([]indexEntry, error) {
	zr, err := zip.OpenReader(filename)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	var entries []indexEntry
	for _, file := range zr.File {
		if !file.Mode().IsRegular() {
			continue
		}
		rc, err := file.Open()
		if err != nil {
			return nil, fmt.Errorf("open archive member %q: %w", file.Name, err)
		}
		part, parseErr := parseDump(rc, format, baseURL, file.Name)
		closeErr := rc.Close()
		if parseErr != nil {
			return nil, fmt.Errorf("parse archive member %q: %w", file.Name, parseErr)
		}
		if closeErr != nil {
			return nil, fmt.Errorf("close archive member %q: %w", file.Name, closeErr)
		}
		entries = append(entries, part...)
	}
	return entries, nil
}

func loadTar(reader io.Reader, format, baseURL string) ([]indexEntry, error) {
	tr := tar.NewReader(reader)
	var entries []indexEntry
	for {
		header, err := tr.Next()
		if err == io.EOF {
			return entries, nil
		}
		if err != nil {
			return nil, err
		}
		if header.Typeflag != tar.TypeReg && header.Typeflag != tar.TypeRegA {
			continue
		}
		part, err := parseDump(tr, format, baseURL, header.Name)
		if err != nil {
			return nil, fmt.Errorf("parse archive member %q: %w", header.Name, err)
		}
		entries = append(entries, part...)
	}
}

func parseDump(reader io.Reader, format, baseURL, prefix string) ([]indexEntry, error) {
	var entries []indexEntry
	if prefix != "" {
		clean, ok := cleanPath(prefix)
		if !ok {
			return nil, fmt.Errorf("invalid archive member path %q", prefix)
		}
		entries = append(entries, indexEntry{Path: clean, IsDir: true})
		prefix = clean
	}

	base, err := parseBaseURL(baseURL)
	if err != nil {
		return nil, err
	}
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 4096), 4*1024*1024)
	currentDir := ""
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		raw := strings.TrimSpace(scanner.Text())
		if raw == "" {
			continue
		}
		var entry indexEntry
		switch format {
		case "paths", "lftp":
			entry.Path = strings.TrimSuffix(raw, "/")
			entry.IsDir = strings.HasSuffix(raw, "/")
		case "find":
			entry, err = parseFindLine(raw)
		case "ls":
			entry, currentDir, err = parseLSLine(raw, currentDir)
			if entry.Path == "" && err == nil {
				continue
			}
		case "opendirindexer":
			entry.Path, err = relativeIndexerPath(raw, base)
		default:
			return nil, fmt.Errorf("unsupported input format %q", format)
		}
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", lineNo, err)
		}
		if entry.Path == "" || entry.Path == "." || entry.Path == "./" {
			continue
		}
		clean, ok := cleanPath(entry.Path)
		if !ok {
			return nil, fmt.Errorf("line %d: invalid path %q", lineNo, entry.Path)
		}
		entry.Path = path.Join(prefix, clean)
		entries = append(entries, entry)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return entries, nil
}

func parseFindLine(line string) (indexEntry, error) {
	fields := strings.Split(line, "\t")
	if len(fields) != 4 {
		return indexEntry{}, fmt.Errorf("expected path, size, mtime, and type separated by tabs")
	}
	size, err := strconv.ParseUint(fields[1], 10, 64)
	if err != nil {
		return indexEntry{}, fmt.Errorf("invalid size %q", fields[1])
	}
	seconds, err := strconv.ParseFloat(fields[2], 64)
	if err != nil || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		return indexEntry{}, fmt.Errorf("invalid mtime %q", fields[2])
	}
	whole, fraction := math.Modf(seconds)
	entry := indexEntry{
		Path:       fields[0],
		IsDir:      fields[3] == "d",
		Size:       size,
		HasSize:    true,
		ModTime:    time.Unix(int64(whole), int64(fraction*1e9)),
		HasModTime: true,
	}
	if fields[3] != "d" && fields[3] != "f" {
		return indexEntry{}, fmt.Errorf("unsupported file type %q", fields[3])
	}
	return entry, nil
}

func parseLSLine(line, currentDir string) (indexEntry, string, error) {
	if strings.HasSuffix(line, ":") && !strings.HasPrefix(line, "total ") {
		dir := strings.TrimSuffix(line, ":")
		if dir == "." {
			dir = ""
		}
		clean, ok := cleanPath(dir)
		if dir == "" {
			clean, ok = "", true
		}
		if !ok {
			return indexEntry{}, currentDir, fmt.Errorf("invalid directory heading %q", dir)
		}
		return indexEntry{Path: clean, IsDir: true}, clean, nil
	}
	if strings.HasPrefix(line, "total ") {
		return indexEntry{}, currentDir, nil
	}
	fields := strings.Fields(line)
	if len(fields) < 7 {
		return indexEntry{}, currentDir, fmt.Errorf("expected a long-format ls entry")
	}
	size, err := strconv.ParseUint(fields[4], 10, 64)
	if err != nil {
		return indexEntry{}, currentDir, fmt.Errorf("invalid size %q", fields[4])
	}
	epoch, err := strconv.ParseInt(fields[5], 10, 64)
	if err != nil {
		return indexEntry{}, currentDir, fmt.Errorf("invalid mtime %q", fields[5])
	}
	name := strings.Join(fields[6:], " ")
	if strings.HasPrefix(fields[0], "l") {
		name = strings.SplitN(name, " -> ", 2)[0]
	}
	isDir := strings.HasPrefix(fields[0], "d")
	if name == "." || name == ".." {
		return indexEntry{}, currentDir, nil
	}
	return indexEntry{
		Path:       path.Join(currentDir, name),
		IsDir:      isDir,
		Size:       size,
		HasSize:    true,
		ModTime:    time.Unix(epoch, 0),
		HasModTime: true,
	}, currentDir, nil
}

func parseBaseURL(raw string) (*url.URL, error) {
	if raw == "" {
		return nil, nil
	}
	base, err := url.Parse(raw)
	if err != nil || base.Scheme == "" || base.Host == "" {
		return nil, fmt.Errorf("invalid --base-url %q", raw)
	}
	return base, nil
}

func relativeIndexerPath(raw string, base *url.URL) (string, error) {
	if base == nil {
		return "", fmt.Errorf("--base-url is required for opendirindexer input")
	}
	item, err := url.Parse(raw)
	if err != nil || item.Scheme != base.Scheme || !strings.EqualFold(item.Host, base.Host) {
		return "", fmt.Errorf("URL %q does not match --base-url", raw)
	}
	prefix := strings.TrimSuffix(base.Path, "/")
	if item.Path == prefix || (prefix == "" && item.Path == "/") {
		return "", nil
	}
	if prefix != "" && item.Path != prefix && !strings.HasPrefix(item.Path, prefix+"/") {
		return "", fmt.Errorf("URL %q is outside --base-url", raw)
	}
	return strings.TrimPrefix(item.Path, prefix+"/"), nil
}

func cleanPath(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimLeft(raw, "/")
	raw = strings.TrimPrefix(raw, "./")
	for _, part := range strings.Split(raw, "/") {
		if part == ".." {
			return "", false
		}
	}
	clean := path.Clean(raw)
	if clean == "." || clean == "" || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", false
	}
	return clean, true
}
