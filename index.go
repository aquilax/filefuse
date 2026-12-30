package main

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/gzip"
	"encoding/json"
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

func loadIndex(filename, format string) ([]indexEntry, error) {
	switch format {
	case "paths", "find", "ls", "lftp", "opendirindexer", "oi", "ncdu":
	default:
		return nil, fmt.Errorf("unsupported input format %q", format)
	}
	switch {
	case strings.HasSuffix(strings.ToLower(filename), ".zip"):
		return loadZip(filename, format)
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
		return loadTar(zr, format)
	case strings.HasSuffix(strings.ToLower(filename), ".tar"):
		f, err := os.Open(filename)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return loadTar(f, format)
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
		return parseDump(zr, format, "")
	default:
		f, err := os.Open(filename)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return parseDump(f, format, "")
	}
}

func loadZip(filename, format string) ([]indexEntry, error) {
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
		part, parseErr := parseDump(rc, format, file.Name)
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

func loadTar(reader io.Reader, format string) ([]indexEntry, error) {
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
		part, err := parseDump(tr, format, header.Name)
		if err != nil {
			return nil, fmt.Errorf("parse archive member %q: %w", header.Name, err)
		}
		entries = append(entries, part...)
	}
}

func parseDump(reader io.Reader, format, prefix string) ([]indexEntry, error) {
	var entries []indexEntry
	if prefix != "" {
		clean, ok := cleanPath(prefix)
		if !ok {
			return nil, fmt.Errorf("invalid archive member path %q", prefix)
		}
		entries = append(entries, indexEntry{Path: clean, IsDir: true})
		prefix = clean
	}
	if format == "ncdu" {
		ncduEntries, err := parseNCDU(reader)
		if err != nil {
			return nil, err
		}
		for _, entry := range ncduEntries {
			if prefix != "" {
				entry.Path = path.Join(prefix, entry.Path)
			}
			entries = append(entries, entry)
		}
		return entries, nil
	}

	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 4096), 4*1024*1024)
	currentDir := ""
	lineNo := 0
	var err error
	for scanner.Scan() {
		lineNo++
		raw := strings.TrimSpace(scanner.Text())
		if raw == "" {
			continue
		}
		var entry indexEntry
		switch format {
		case "paths":
			entry.Path = strings.TrimSuffix(raw, "/")
			entry.IsDir = strings.HasSuffix(raw, "/")
		case "lftp":
			entry, err = parseLFTPLine(raw)
		case "find":
			entry, err = parseFindLine(raw)
		case "ls":
			entry, currentDir, err = parseLSLine(raw, currentDir)
			if entry.Path == "" && err == nil {
				continue
			}
		case "opendirindexer", "oi":
			entry, err = parseIndexerURL(raw)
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

func parseLFTPLine(line string) (indexEntry, error) {
	fields := strings.Fields(line)
	if len(fields) >= 6 && strings.ContainsRune("-dcbpls", rune(fields[0][0])) {
		for dateIndex := 2; dateIndex+2 < len(fields); dateIndex++ {
			modTime, err := parseLFTPTime(fields[dateIndex], fields[dateIndex+1])
			if err != nil {
				continue
			}
			size, err := strconv.ParseUint(fields[dateIndex-1], 10, 64)
			if err != nil {
				return indexEntry{}, fmt.Errorf("invalid size %q", fields[dateIndex-1])
			}
			name := strings.Join(fields[dateIndex+2:], " ")
			return indexEntry{
				Path:       strings.TrimSuffix(name, "/"),
				IsDir:      fields[0][0] == 'd' || strings.HasSuffix(name, "/"),
				Size:       size,
				HasSize:    true,
				ModTime:    modTime,
				HasModTime: true,
			}, nil
		}
	}

	return indexEntry{
		Path:  strings.TrimSuffix(line, "/"),
		IsDir: strings.HasSuffix(line, "/"),
	}, nil
}

func parseLFTPTime(date, clock string) (time.Time, error) {
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02 15:04"} {
		if modTime, err := time.ParseInLocation(layout, date+" "+clock, time.Local); err == nil {
			return modTime, nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid lftp timestamp %q %q", date, clock)
}

type ncduInfo struct {
	name       string
	size       uint64
	hasSize    bool
	modTime    time.Time
	hasModTime bool
}

func parseNCDU(reader io.Reader) ([]indexEntry, error) {
	decoder := json.NewDecoder(reader)
	decoder.UseNumber()

	token, err := decoder.Token()
	if err != nil {
		return nil, fmt.Errorf("read ncdu export: %w", err)
	}
	if token != json.Delim('[') {
		return nil, fmt.Errorf("ncdu export must be a top-level array")
	}
	var major, minor int
	if err := decoder.Decode(&major); err != nil {
		return nil, fmt.Errorf("read ncdu major version: %w", err)
	}
	if err := decoder.Decode(&minor); err != nil {
		return nil, fmt.Errorf("read ncdu minor version: %w", err)
	}
	if major != 1 || minor < 0 || minor > 10000 {
		return nil, fmt.Errorf("unsupported ncdu format version %d.%d", major, minor)
	}
	var metadata json.RawMessage
	if err := decoder.Decode(&metadata); err != nil {
		return nil, fmt.Errorf("read ncdu metadata: %w", err)
	}
	token, err = decoder.Token()
	if err != nil {
		return nil, fmt.Errorf("read ncdu root directory: %w", err)
	}
	if token != json.Delim('[') {
		return nil, fmt.Errorf("ncdu root directory must be an array")
	}
	var entries []indexEntry
	if err := parseNCDUDirectory(decoder, "", true, &entries); err != nil {
		return nil, err
	}
	if decoder.More() {
		return nil, fmt.Errorf("unexpected extra values in ncdu export")
	}
	if _, err := decoder.Token(); err != nil {
		return nil, fmt.Errorf("close ncdu export: %w", err)
	}
	if _, err := decoder.Token(); err != io.EOF {
		if err == nil {
			return nil, fmt.Errorf("unexpected data after ncdu export")
		}
		return nil, fmt.Errorf("read after ncdu export: %w", err)
	}
	return entries, nil
}

func parseNCDUDirectory(decoder *json.Decoder, parent string, root bool, entries *[]indexEntry) error {
	if !decoder.More() {
		return fmt.Errorf("ncdu directory is missing its info object")
	}
	token, err := decoder.Token()
	if err != nil {
		return fmt.Errorf("read ncdu directory info: %w", err)
	}
	if token != json.Delim('{') {
		return fmt.Errorf("ncdu directory must start with an info object")
	}
	info, err := parseNCDUInfo(decoder)
	if err != nil {
		return err
	}
	var current string
	if root {
		current, _ = cleanPath(info.name)
		if info.name != "/" && current == "" {
			return fmt.Errorf("invalid ncdu root path %q", info.name)
		}
	} else {
		if strings.Contains(info.name, "/") {
			return fmt.Errorf("invalid ncdu directory name %q", info.name)
		}
		name, ok := cleanPath(info.name)
		if !ok {
			return fmt.Errorf("invalid ncdu directory name %q", info.name)
		}
		current = path.Join(parent, name)
	}
	if current != "" {
		*entries = append(*entries, info.entry(current, true))
	}

	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return fmt.Errorf("read ncdu directory item: %w", err)
		}
		switch token {
		case json.Delim('{'):
			child, err := parseNCDUInfo(decoder)
			if err != nil {
				return err
			}
			childPath, err := ncduChildPath(current, child.name)
			if err != nil {
				return err
			}
			*entries = append(*entries, child.entry(childPath, false))
		case json.Delim('['):
			if err := parseNCDUDirectory(decoder, current, false, entries); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unexpected value in ncdu directory")
		}
	}
	if _, err := decoder.Token(); err != nil {
		return fmt.Errorf("close ncdu directory: %w", err)
	}
	return nil
}

func parseNCDUInfo(decoder *json.Decoder) (ncduInfo, error) {
	var info ncduInfo
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return info, fmt.Errorf("read ncdu info field: %w", err)
		}
		key, ok := token.(string)
		if !ok {
			return info, fmt.Errorf("ncdu info field name must be a string")
		}
		switch key {
		case "name":
			if err := decoder.Decode(&info.name); err != nil {
				return info, fmt.Errorf("read ncdu name: %w", err)
			}
		case "asize":
			var number json.Number
			if err := decoder.Decode(&number); err != nil {
				return info, fmt.Errorf("read ncdu apparent size: %w", err)
			}
			size, err := strconv.ParseUint(number.String(), 10, 63)
			if err != nil {
				return info, fmt.Errorf("invalid ncdu apparent size %q", number)
			}
			info.size, info.hasSize = size, true
		case "mtime":
			var number json.Number
			if err := decoder.Decode(&number); err != nil {
				return info, fmt.Errorf("read ncdu modification time: %w", err)
			}
			seconds, err := strconv.ParseFloat(number.String(), 64)
			if err != nil || math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds < 0 {
				return info, fmt.Errorf("invalid ncdu modification time %q", number)
			}
			whole, fraction := math.Modf(seconds)
			info.modTime = time.Unix(int64(whole), int64(fraction*1e9))
			info.hasModTime = true
		default:
			var ignored json.RawMessage
			if err := decoder.Decode(&ignored); err != nil {
				return info, fmt.Errorf("read ncdu field %q: %w", key, err)
			}
		}
	}
	if _, err := decoder.Token(); err != nil {
		return info, fmt.Errorf("close ncdu info object: %w", err)
	}
	if info.name == "" {
		return info, fmt.Errorf("ncdu info object is missing a name")
	}
	return info, nil
}

func ncduChildPath(parent, name string) (string, error) {
	if strings.Contains(name, "/") {
		return "", fmt.Errorf("invalid ncdu file name %q", name)
	}
	clean, ok := cleanPath(name)
	if !ok {
		return "", fmt.Errorf("invalid ncdu file name %q", name)
	}
	return path.Join(parent, clean), nil
}

func (info ncduInfo) entry(name string, isDir bool) indexEntry {
	return indexEntry{
		Path:       name,
		IsDir:      isDir,
		Size:       info.size,
		HasSize:    info.hasSize,
		ModTime:    info.modTime,
		HasModTime: info.hasModTime,
	}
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

func parseIndexerURL(raw string) (indexEntry, error) {
	item, err := url.Parse(raw)
	if err != nil || item.Scheme == "" || item.Hostname() == "" {
		return indexEntry{}, fmt.Errorf("invalid absolute URL %q", raw)
	}
	host := strings.ToLower(item.Hostname())
	urlPath := strings.Trim(item.Path, "/")
	if urlPath == "" {
		return indexEntry{Path: host, IsDir: true}, nil
	}
	cleanURLPath, ok := cleanPath(urlPath)
	if !ok {
		return indexEntry{}, fmt.Errorf("invalid URL path %q", item.Path)
	}
	return indexEntry{
		Path:  path.Join(host, cleanURLPath),
		IsDir: strings.HasSuffix(item.Path, "/"),
	}, nil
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
